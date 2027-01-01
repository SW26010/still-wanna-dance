import {test,expect,type Page,type WebSocketRoute} from '@playwright/test';
import {mockAPI} from './api';

const badge=(page:Page)=>page.getByRole('status',{name:'后台程序',exact:true});
async function installPausedClock(page:Page) {
  const start=new Date('2026-01-01T00:00:00Z');
  await page.clock.install({time:start});
  await page.clock.pauseAt(new Date(start.getTime()+60000));
}

async function lifecycle(page:Page) {
  const sockets:WebSocketRoute[]=[];
  await page.routeWebSocket('**/api/lifecycle',socket=>{sockets.push(socket);socket.send(JSON.stringify({action:'running'}));});
  return sockets;
}

test('terms dialog shows an external restart and the reconnect timeout before consent',async({page})=>{
  const api=await mockAPI(page),sockets=await lifecycle(page);
  api.terms.accepted=false;
  await page.clock.install();
  await page.goto('/?gate=1');
  const dialog=page.getByRole('alertdialog'),accept=dialog.getByRole('button',{name:'同意完整条款'});
  await page.route('**/api/terms/accept',route=>route.fulfill({status:500,body:'凭据无法保存'}));
  await accept.click();
  await expect(dialog).toContainText('凭据无法保存');
  await page.route('http://127.0.0.1:18473/',route=>route.abort('connectionrefused'));
  await expect.poll(()=>sockets.length).toBe(1);
  sockets[0].send(JSON.stringify({action:'restart'}));
  await expect(dialog.getByText('正在重启 SWD，连接恢复后网页会自动刷新。',{exact:true})).toBeInViewport();
  await expect(accept).toBeDisabled();
  await expect(dialog).not.toContainText('正在退出');
  await page.clock.fastForward(61000);
  await expect(dialog.getByText(/60 秒内未连接到新进程/)).toBeInViewport();
  expect(sockets).toHaveLength(1);
  expect(api.calls.some(call=>['status','exit','restart'].includes(call.path))).toBe(false);
});

test('external exit reaches every page, including a hidden page, and survives failed polling',async({context})=>{
  const pages=[await context.newPage(),await context.newPage()];
  const connections=[];
  for(const page of pages){
    await mockAPI(page);connections.push(await lifecycle(page));
    await page.clock.install();await page.goto('/#/home');await expect(badge(page)).toHaveText('后台程序：已连接');
  }
  await pages[1].evaluate(()=>{Object.defineProperty(document,'hidden',{configurable:true,get:()=>true});document.dispatchEvent(new Event('visibilitychange'));});
  for(const [index,page] of pages.entries()){
    for(const socket of connections[index])socket.send(JSON.stringify({action:'exit'}));
    await page.route('**/api/status*',route=>route.abort('connectionrefused'));
    await page.clock.fastForward(5100);
    await expect(badge(page)).toHaveText('后台程序：未连接');
    await expect(page.getByRole('button',{name:'退出程序',exact:true})).toBeDisabled();
  }
});

test('authorization follows live snapshots even without a local operation or status poll',async({page})=>{
  const api=await mockAPI(page),sockets=await lifecycle(page);
  await page.clock.install();await page.goto('/');
  const dialog=page.getByRole('dialog',{name:'等待管理员授权'});
  const connection=page.getByRole('status',{name:'游戏连接',exact:true});
  await expect(connection).toBeVisible();
  await expect.poll(()=>sockets.length).toBe(1);
  const pending=JSON.stringify({action:'running',authorizationPending:'auto'});
  sockets[0].send(pending);
  await expect(dialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(connection).toHaveText('游戏连接：等待管理员授权');
  await sockets[0].close();
  await expect(connection).toHaveText('游戏连接：未接入');
  await page.clock.fastForward(5100);
  await expect.poll(()=>sockets.length).toBe(2);
  sockets[1].send(pending);
  await expect(connection).toHaveText('游戏连接：等待管理员授权');
  await expect(dialog).toBeHidden();
  sockets[1].send(JSON.stringify({action:'running',authorizationPending:'next'}));
  await expect(dialog).toBeVisible();
  sockets[1].send(JSON.stringify({action:'exit'}));
  await expect(dialog).toBeHidden();
  expect(api.calls.some(call=>call.path==='activation/enable')).toBe(false);
});

for(const width of [320,1280])test('an already pending authorization clears on the next idle snapshot at '+width,async({page},info)=>{
  const api=await mockAPI(page);
  api.setAuthorizationPending('tray');
  await page.setViewportSize({width,height:720});
  await page.goto('/');
  const dialog=page.getByRole('dialog',{name:'等待管理员授权'});
  await expect(dialog.getByRole('button',{name:'收起授权提示'})).toBeInViewport();
  await expect(dialog.getByRole('progressbar')).toBeInViewport();
  await page.screenshot({path:info.outputPath('authorization.png'),animations:'disabled'});
  api.setAuthorizationPending();
  await expect(dialog).toBeHidden();
});

test('lifecycle reconnects independently of failed and successful status reads',async({page})=>{
  const api=await mockAPI(page),sockets=await lifecycle(page);
  await page.clock.install();await page.goto('/#/home');await expect(badge(page)).toHaveText('后台程序：已连接');
  await expect.poll(()=>sockets.length).toBe(1);
  await sockets[0].close();
  await expect(badge(page)).toHaveText('后台程序：已连接');
  await page.route('**/api/status*',route=>route.abort('connectionrefused'));await page.clock.fastForward(5100);
  await expect(badge(page)).toHaveText('后台程序：更新失败');await expect.poll(()=>sockets.length).toBe(2);
  await page.unroute('**/api/status*');await page.clock.fastForward(5100);
  await expect(badge(page)).toHaveText('后台程序：已连接');await expect.poll(()=>sockets.length).toBe(2);
  expect(api.calls.some(call=>call.path==='exit'||call.path==='restart')).toBe(false);
});

for(const recovery of [false,true])test(`lifecycle restores authorization and exit without status polling (recovery: ${recovery})`,async({page})=>{
  const api=await mockAPI(page);
  if(recovery)await page.route('**/api/recovery/settings',route=>route.fulfill({json:api.state}));
  else api.terms.accepted=false;
  const sockets:WebSocketRoute[]=[];
  await page.routeWebSocket('**/api/lifecycle',socket=>{
    sockets.push(socket);
    socket.send(JSON.stringify({action:'running',authorizationPending:sockets.length===2?'restored':undefined}));
  });
  await page.clock.install();await page.goto(recovery?'/?recovery#/settings':'/?gate=1');
  await expect.poll(()=>sockets.length).toBe(1);
  await sockets[0].close();
  await page.clock.fastForward(1100);
  const progress=page.getByRole('progressbar',{name:'正在等待 Windows 授权结果'});
  await expect(progress).toBeVisible();
  expect(sockets).toHaveLength(2);
  sockets[1].send(JSON.stringify({action:'exit'}));
  await expect(progress).toBeHidden();
  const notice='正在退出应用并处理游戏连接。';
  await expect(recovery?page.getByRole('listitem',{name:notice,exact:true}):page.getByRole('alertdialog').getByText(notice,{exact:true})).toBeVisible();
  await page.clock.fastForward(61000);
  expect(sockets).toHaveLength(2);
  expect(api.calls.some(call=>call.path==='status')).toBe(false);
});

test('lifecycle caps retry delays, resets on a valid snapshot and pauses on pagehide',async({page})=>{
  await mockAPI(page);
  const sockets:WebSocketRoute[]=[];
  await page.routeWebSocket('**/api/lifecycle',socket=>{sockets.push(socket);});
  await installPausedClock(page);
  await page.goto('/?gate=1');
  await expect.poll(()=>sockets.length).toBe(1);
  const retry=async(delay:number)=>{
    const count=sockets.length;
    await sockets[count-1].close();
    await page.clock.fastForward(delay-1);
    expect(sockets).toHaveLength(count);
    await page.clock.fastForward(1);
    await expect.poll(()=>sockets.length).toBe(count+1);
  };
  for(const delay of [1000,2000,4000,8000,10000,10000])await retry(delay);
  sockets.at(-1)!.send(JSON.stringify({action:'running',authorizationPending:'ok'}));
  await expect(page.getByRole('progressbar',{name:'正在等待 Windows 授权结果'})).toBeVisible();
  await retry(1000);
  const count=sockets.length;
  await sockets[count-1].close();
  await page.evaluate(()=>dispatchEvent(new PageTransitionEvent('pagehide',{persisted:true})));
  await page.clock.fastForward(20000);
  expect(sockets).toHaveLength(count);
  await page.evaluate(()=>dispatchEvent(new PageTransitionEvent('pageshow',{persisted:true})));
  await expect.poll(()=>sockets.length).toBe(count+1);
});

test('HTTP exit acknowledgement cancels a scheduled lifecycle retry',async({page})=>{
  await mockAPI(page);
  const sockets=await lifecycle(page);
  await installPausedClock(page);await page.goto('/');
  await expect(badge(page)).toHaveText('后台程序：已连接');
  await expect.poll(()=>sockets.length).toBe(1);
  await sockets[0].close();
  await page.getByRole('button',{name:'退出程序',exact:true}).click();
  await expect(badge(page)).toHaveText('后台程序：未连接');
  await page.clock.fastForward(11000);
  expect(sockets).toHaveLength(1);
});

test('accepted exit closes the shared diagnostic socket',async({page})=>{
  const api=await mockAPI(page),sockets=await lifecycle(page);
  await page.goto('/#/network');await expect(badge(page)).toHaveText('后台程序：已连接');
  await expect.poll(()=>api.diagnosticSockets.size).toBe(1);
  await expect.poll(()=>sockets.length).toBe(1);sockets[0].send(JSON.stringify({action:'exit'}));
  await expect(badge(page)).toHaveText('后台程序：未连接');
  await expect.poll(()=>api.diagnosticSockets.size).toBe(0);
});

test('late status and action responses cannot overwrite an accepted external exit',async({page})=>{
  const api=await mockAPI(page),sockets=await lifecycle(page);
  let release!:()=>void;
  const held=new Promise<void>(resolve=>{release=resolve;});
  await page.clock.install();await page.goto('/#/home');await expect(badge(page)).toHaveText('后台程序：已连接');
  await expect.poll(()=>sockets.length).toBe(1);
  await page.route('**/api/status*',async route=>{await held;await route.fulfill({json:api.state}).catch(()=>{});});
  await page.route('**/api/exit',async route=>{await held;await route.abort('connectionreset').catch(()=>{});});
  await page.clock.fastForward(5100);await page.getByRole('button',{name:'退出程序',exact:true}).click();
  sockets[0].send(JSON.stringify({action:'exit'}));
  await expect(badge(page)).toHaveText('后台程序：未连接');release();
  await expect(page.getByRole('listitem',{name:/操作结果尚未确认/})).toHaveCount(0);
  await page.clock.fastForward(5100);await expect(badge(page)).toHaveText('后台程序：未连接');
});

for(const recovery of [false,true])test(`unconfirmed restart keeps the lifecycle connection until a tray decision (recovery: ${recovery})`,async({page})=>{
  const api=await mockAPI(page),sockets=await lifecycle(page);
  api.state.restartRequired=true;
  if(recovery)await page.route('**/api/recovery/settings',route=>route.fulfill({json:api.state}));
  await page.route('**/api/restart',route=>route.abort('connectionreset'));
  await page.clock.install();
  await page.goto(recovery?'/?recovery#preferences':'/#preferences');
  await expect.poll(()=>sockets.length).toBe(1);
  let closed=false;
  sockets[0].onClose(()=>{closed=true;});
  await page.getByRole('button',{name:'重启并应用',exact:true}).click();
  await expect(page.getByRole('listitem',{name:/重启响应未确认/})).toBeVisible();
  sockets[0].send(JSON.stringify({action:'running',authorizationPending:'late'}));
  await page.clock.fastForward(1000);
  await expect(page.getByRole('dialog',{name:'等待管理员授权'})).toHaveCount(0);
  expect(closed).toBe(false);
  await sockets[0].close();
  await page.clock.fastForward(1100);
  await expect.poll(()=>sockets.length).toBe(2);
  closed=false;
  sockets[1].onClose(()=>{closed=true;});
  sockets[1].send(JSON.stringify({action:'exit'}));
  await expect(page.getByRole('listitem',{name:'正在退出应用并处理游戏连接。',exact:true})).toBeVisible();
  await expect.poll(()=>closed).toBe(true);
  await page.clock.fastForward(61000);
  expect(sockets).toHaveLength(2);
  await expect(page.getByText(/60 秒内未连接到新进程/)).toHaveCount(0);
});

test('exit acknowledgement follows the winning restart and starts only one reconnect loop',async({page})=>{
  await mockAPI(page);const sockets=await lifecycle(page);let reloads=0;
  await page.route('**/api/exit',route=>route.fulfill({json:{ok:true,action:'restart'}}));
  await page.clock.install();await page.goto('/#/home');await expect(badge(page)).toHaveText('后台程序：已连接');
  await expect.poll(()=>sockets.length).toBe(1);
  await page.route('http://127.0.0.1:18473/',route=>{reloads++;return route.fulfill({contentType:'text/html',body:'<meta name="swd-token" content="browser-fixture-token">'});});
  await page.getByRole('button',{name:'退出程序',exact:true}).click();
  sockets[0].send(JSON.stringify({action:'restart'}));
  await expect(badge(page)).toHaveText('后台程序：未连接');
  await expect(page.getByRole('listitem',{name:'正在重启 SWD，连接恢复后网页会自动刷新。',exact:true})).toBeVisible();
  await expect.poll(()=>reloads).toBe(1);
  await page.clock.fastForward(510);await expect.poll(()=>reloads).toBe(2);
});

test('a pending restart confirmation cannot submit after an external exit',async({page})=>{
  const api=await mockAPI(page),sockets=await lifecycle(page);
  api.state.import={running:true};api.state.restartRequired=true;
  await page.goto('/#preferences');await expect(badge(page)).toHaveText('后台程序：已连接');
  await page.getByRole('button',{name:'重启并应用',exact:true}).click();
  const dialog=page.getByRole('dialog',{name:'导入仍在运行',exact:true});
  await expect(dialog).toBeVisible();await expect.poll(()=>sockets.length).toBe(1);
  sockets[0].send(JSON.stringify({action:'exit'}));
  // The modal removes background content from the accessibility tree.
  await expect(page.getByRole('status',{name:'后台程序',exact:true,includeHidden:true})).toHaveText('后台程序：未连接');
  await dialog.getByRole('button',{name:'确认',exact:true}).click();
  await expect(dialog).toHaveCount(0);
  await expect(badge(page)).toHaveText('后台程序：未连接');
  expect(api.calls.filter(call=>call.path==='restart')).toHaveLength(0);
  await expect(page.getByRole('listitem',{name:'正在退出应用并处理游戏连接。',exact:true})).toBeVisible();
});
