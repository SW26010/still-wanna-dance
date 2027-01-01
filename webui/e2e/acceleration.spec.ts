import {test,expect} from '@playwright/test';
import {mockAPI} from './api';
import {expectWithClock} from './clock';
import {navigate} from './navigation';

test('system resolution changes only the game connection badge while acceleration continues',async({page})=>{
  const api=await mockAPI(page);
  await page.clock.install();
  await page.goto('/');
  await page.getByRole('button',{name:'开始加速',exact:true}).click();
  const connection=page.getByRole('status',{name:'游戏连接',exact:true});
  const stop=page.getByRole('button',{name:'停止加速',exact:true});
  await expect(stop).toBeEnabled();
  await expect(connection).toHaveText('游戏连接：已接入');
  api.state.hosts.message='播放 API 已接入本地；资源域名由 API 返回。';
  for(const [issue,phase,reason] of [
    ['mismatch','接入失败','未解析到本地视频服务'],
    ['mixed','需检查','和其他地址'],
    ['unavailable','需检查','暂时无法确认'],
  ] as const){
    api.state.gameResolution={issue};
    await page.clock.fastForward(5100);
    await expect(connection).toHaveText('游戏连接：'+phase);
    await connection.hover();await page.clock.runFor(500);
    await expect(page.getByRole('tooltip')).toContainText(reason);
    await expect(page.getByRole('tooltip')).toContainText('正在自动复查');
    await expect(page.getByRole('tooltip')).not.toContainText('播放 API 已接入本地');
    await page.keyboard.press('Escape');await page.mouse.move(0,0);
    await expect(page.getByRole('heading',{name:'加速运行中'})).toBeVisible();
    await expect(stop).toBeEnabled();
    await expect(page.getByText('视频服务：运行中',{exact:true})).toBeVisible();
    await expect(page.getByText('播放队列：监控中',{exact:true})).toBeVisible();
  }
  api.state.gameResolution={};
  await page.clock.fastForward(5100);
  await expect(connection).toHaveText('游戏连接：已接入');
  await connection.hover();await page.clock.runFor(500);
  await expect(page.getByRole('tooltip')).toContainText(api.state.hosts.message);
  expect(api.calls.filter(c=>/^(activation|hosts|queue)\//.test(c.path)).map(c=>c.path)).toEqual(['activation/enable']);
});

test('missing game requests warn until the first request and preserve other connection issues',async({page})=>{
  const api=await mockAPI(page);
  api.state.running=true;
  api.state.activation={phase:'waiting'};
  api.state.hosts={ready:true,message:'播放 API 已接入本地。'};
  await page.clock.install();
  await page.goto('/');
  const connection=page.getByRole('status',{name:'游戏连接',exact:true});
  const tip=page.getByRole('tooltip');
  await expect(connection).toHaveText('游戏连接：已接入');
  api.state.missingGameRequest=true;
  await expectWithClock(page,()=>connection.textContent()).toBe('游戏连接：需检查');
  await connection.focus();await page.clock.runFor(500);
  await expect(tip).toContainText('尚未收到游戏请求');
  await expect(tip).toContainText('请检查游戏加速器或代理程序');
  await expect(tip).not.toContainText(api.state.hosts.message);
  await expect(page.getByRole('heading',{name:'加速运行中'})).toBeVisible();
  api.state.gameResolution={issue:'mismatch'};
  await expectWithClock(page,()=>connection.textContent()).toBe('游戏连接：接入失败');
  await expect(tip).toContainText('未解析到本地视频服务');
  await expect(tip).toContainText('尚未收到游戏请求');
  delete api.state.missingGameRequest;
  await expectWithClock(page,()=>tip.textContent()).not.toContain('尚未收到游戏请求');
  await expect(connection).toHaveText('游戏连接：接入失败');
  api.state.gameResolution={};
  await expectWithClock(page,()=>connection.textContent()).toBe('游戏连接：已接入');
  await expect(tip).toContainText(api.state.hosts.message);
});

test('the heading follows the gateway and an unmapped game connection stays neutral',async({page})=>{
  const api=await mockAPI(page);
  await page.clock.install();
  await page.goto('/');
  const title=page.locator('#activation').getByRole('heading',{level:2});
  const connection=page.getByRole('status',{name:'游戏连接',exact:true});
  const service=page.getByRole('status',{name:'视频服务',exact:true});
  await expect(title).toHaveText('加速未运行');
  await expect(service).toHaveText('视频服务：未运行');
  const neutral=await service.evaluate(el=>getComputedStyle(el).backgroundColor);
  await expect(connection).toHaveText('游戏连接：未接入');
  await expect(connection).toHaveCSS('background-color',neutral);
  api.state.running=true;
  api.state.activation={phase:'hosts'};
  await expectWithClock(page,()=>title.textContent()).toBe('正在开启加速');
  api.state.activation={phase:'waiting'};
  await expectWithClock(page,()=>title.textContent()).toBe('加速运行中');
  await expect(connection).toHaveText('游戏连接：未接入');
  await expect(connection).toHaveCSS('background-color',neutral);
  await expect(page.getByRole('button',{name:'停止加速',exact:true})).toBeEnabled();
  api.state.activation={phase:'stopping'};
  await expectWithClock(page,()=>title.textContent()).toBe('正在停止加速');
  api.state.running=false;
  api.state.activation={phase:'stopped'};
  await expectWithClock(page,()=>title.textContent()).toBe('加速未运行');
});

test('hosts read failure is distinct from a missing mapping and clears on the next successful read',async({page})=>{
  const api=await mockAPI(page);
  api.state.running=true;
  api.state.hosts={ready:false,readFailed:true,message:'读取 hosts 失败，文件正由其他进程使用。'};
  await page.clock.install();
  await page.goto('/');
  const title=page.getByRole('heading',{name:'加速运行中',exact:true});
  const connection=page.getByRole('status',{name:'游戏连接',exact:true});
  const tip=page.getByRole('tooltip');
  await expect(connection).toHaveText('游戏连接：需检查');
  await expect(title).toBeVisible();
  await connection.focus();await page.clock.runFor(500);
  await expect(tip).toHaveText(`hosts：${api.state.hosts.message}`);
  api.state.hosts={ready:false,message:'尚未接入游戏。'};
  await expectWithClock(page,()=>connection.textContent()).toBe('游戏连接：未接入');
  await expect(title).toBeVisible();
  await expect(tip).toContainText('可能请求 Windows 管理员授权');
  api.state.hosts={ready:true,message:'播放 API 已接入本地。'};
  await expectWithClock(page,()=>connection.textContent()).toBe('游戏连接：已接入');
  await expect(tip).toHaveText(`hosts：${api.state.hosts.message}`);
  expect(api.calls.filter(c=>/^(activation|hosts)\//.test(c.path))).toHaveLength(0);
});

test('confirmed resolution issues survive hosts read failures and explicit conflicts take precedence',async({page})=>{
  const api=await mockAPI(page);
  api.state.running=true;
  api.state.hosts={ready:false,readFailed:true,message:'读取 hosts 失败，文件正由其他进程使用。'};
  api.state.gameResolution={issue:'mismatch'};
  await page.clock.install();
  await page.goto('/');
  const connection=page.getByRole('status',{name:'游戏连接',exact:true});
  const tip=page.getByRole('tooltip');
  await expect(connection).toHaveText('游戏连接：接入失败');
  await connection.focus();await page.clock.runFor(500);
  await expect(tip).toContainText('未解析到本地视频服务');
  await expect(tip).toContainText(api.state.hosts.message);
  await expect(tip).not.toContainText('UAC');
  await page.keyboard.press('Escape');await connection.blur();
  api.state.gameResolution={issue:'unavailable'};
  await expectWithClock(page,()=>connection.textContent()).toBe('游戏连接：需检查');
  api.state.hosts={ready:false,conflict:true,message:'发现已有冲突映射。'};
  api.state.gameResolution={issue:'mismatch'};
  await expectWithClock(page,()=>connection.textContent()).toBe('游戏连接：接入冲突');
  await expect(page.getByRole('heading',{name:'加速运行中',exact:true})).toBeVisible();
  await connection.hover();await page.clock.runFor(500);
  await expect(tip).toContainText('未解析到本地视频服务');
  await expect(tip).toContainText(api.state.hosts.message);
  await expect(page.getByRole('button',{name:'停止加速',exact:true})).toBeEnabled();
});

test('failed acceleration reports rollback failure and the resulting real state',async({page})=>{
  const api=await mockAPI(page);
  await page.route('**/api/activation/enable',async route=>{
    const error='视频网关启动失败；未能撤销本次游戏接入：hosts 在接入后被修改';
    api.state.hosts.ready=true;api.state.running=false;api.state.cdnError='视频网关启动失败';api.state.activation={phase:'failed',error,connectionError:'未能撤销本次游戏接入：hosts 在接入后被修改'};
    await route.fulfill({status:400,json:{error}});
  });
  await page.goto('/');
  await page.getByRole('button',{name:'开始加速',exact:true}).click();
  await expect(page.getByRole('listitem',{name:/未能撤销本次游戏接入/})).toBeVisible();
  await expect(page.getByText('游戏连接：需检查',{exact:true})).toBeVisible();
  await expect(page.getByText('视频服务：异常',{exact:true})).toBeVisible();
  await page.getByRole('status',{name:'游戏连接',exact:true}).hover();
  await expect(page.getByRole('tooltip')).toContainText('未能撤销本次游戏接入');
  await page.getByRole('status',{name:'视频服务',exact:true}).hover();
  await expect(page.getByRole('tooltip')).toContainText('视频网关启动失败');
  await expect(page.getByRole('listitem',{name:'视频加速已开启。',exact:true})).toHaveCount(0);
  await expect(page.getByRole('button',{name:'开始加速',exact:true})).toBeEnabled();
});

test('starting the video service also starts the playback queue',async({page})=>{
  const api=await mockAPI(page);api.state.hosts.ready=true;api.state.queue={desired:false,running:false};
  await page.goto('/');
  await expect(page.getByText('加速未运行',{exact:true})).toBeVisible();
  await expect(page.getByText('游戏连接：已接入',{exact:true})).toBeVisible();
  await expect(page.getByText('视频服务：未运行',{exact:true})).toBeVisible();
  await page.getByRole('button',{name:'开始加速',exact:true}).click();
  await expect(page.getByRole('button',{name:'停止加速',exact:true})).toBeEnabled();
  await expect(page.locator('#activation').getByRole('button',{name:'停止加速',exact:true})).toHaveCount(1);
  await expect(page.getByText('播放队列：监控中',{exact:true})).toBeVisible();
  expect(api.calls.filter(c=>/^(activation\/|hosts\/|queue\/|start$|stop$|exit$)/.test(c.path)).map(c=>c.path)).toEqual(['activation/enable']);
});

for(const restore of [true,false])test(`exit uses the active restore policy (${restore}) without a separate hosts request`,async({page},info)=>{
  const api=await mockAPI(page);api.state.running=true;api.state.hosts.ready=true;api.state.queue={running:true,desired:true};api.state.activeSettings.restoreHostsOnStopOrExit=restore;api.state.settings.restoreHostsOnStopOrExit=!restore;
  await page.setViewportSize({width:restore?1280:320,height:900});await page.goto('/');
  const exit=page.getByRole('button',{name:'退出程序',exact:true}),tip=page.getByRole('tooltip');
  await exit.hover();await expect(tip).toContainText('所有服务和后台任务将停止。');
  await expect(tip).toContainText(restore?'退出时会恢复游戏直连':'退出时会保留已有的游戏接入设置');
  await expect(exit).toHaveAccessibleDescription(/所有服务和后台任务将停止/);
  const box=await tip.boundingBox();expect(box!.x).toBeGreaterThanOrEqual(0);expect(box!.x+box!.width).toBeLessThanOrEqual(restore?1280:320);
  await page.screenshot({path:info.outputPath('exit-tooltip.png'),animations:'disabled'});
  expect(api.calls.some(c=>c.path==='exit')).toBe(false);
  await exit.click();await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page.getByRole('listitem',{name:'正在退出应用并处理游戏连接。',exact:true})).toBeVisible();
  expect(api.calls.filter(c=>/^(activation\/|hosts\/|queue\/|start$|stop$|exit$)/.test(c.path)).map(c=>c.path)).toEqual(['exit']);
});

test('recent requests only shows an empty state after the first response',async({page})=>{
  await mockAPI(page);
  let release!:()=>void;
  const pending=new Promise<void>(resolve=>{release=resolve;});
  await page.route('**/api/requests?limit=1',async route=>{
    await pending;
    await route.fulfill({json:{requests:[]}});
  });
  await page.goto('/');
  try {
    await expect(page.getByText('最近请求：正在读取…',{exact:true})).toBeVisible();
  } finally {release();}
  await expect(page.getByText('最近请求：暂无记录',{exact:true})).toBeVisible();
});

test('opening the network page does not restart acceleration or request detection',async({page})=>{
  const api=await mockAPI(page);api.state.running=true;api.state.hosts.ready=true;
  await page.route('**/api/requests?*',route=>route.fulfill({json:{requests:[{at:new Date().toISOString(),status:200,outcome:'completed'}]}}));
  await page.goto('/');
  await expect(page.getByRole('heading',{name:'加速运行中',exact:true})).toBeVisible();
  await expect(page.getByText('尚未检测游戏请求',{exact:true})).toHaveCount(0);
  await expect(page.getByText(/最近请求：.*HTTP 200/)).toBeVisible();
  await expect(page.getByText(/尚未收到游戏请求/)).toHaveCount(0);
  expect(api.calls.some(c=>c.path==='activation/enable')).toBe(false);
  await navigate(page,'网络');
  await expect(page.getByRole('heading',{name:'连通性检测',exact:true})).toBeVisible();
  await expect(page.getByRole('button',{name:'重新检测视频请求',exact:true})).toHaveCount(0);
  await expect(page.getByText('等待游戏请求，请在游戏中点歌',{exact:true})).toHaveCount(0);
  expect(api.calls.filter(c=>/^(activation\/|hosts\/|queue\/|start$|stop$|exit$)/.test(c.path))).toEqual([]);
});

for(const width of [320,1440])test(`existing connection accelerates without permission and repairs from its status (${width})`,async({page},info)=>{
  const api=await mockAPI(page);api.state.hosts={ready:true,managed:true,exitRestorePrepared:false,message:'已配置'};
  await page.setViewportSize({width,height:850});
  await page.emulateMedia({colorScheme:width===320?'dark':'light'});
  await page.goto('/');
  const browserHint=page.getByText('可关闭浏览器，减少资源占用',{exact:true});
  await expect(browserHint).toHaveCount(0);
  const connection=page.getByRole('status',{name:'游戏连接',exact:true});
  await expect(connection).toHaveText('游戏连接：需检查');await connection.hover();
  const popup=page.getByRole('group',{name:'游戏连接说明',exact:true});
  await expect(popup).toContainText('hosts：已配置');
  await expect(popup).toContainText('尚未取得恢复权限，停止或退出时无法恢复直连。');
  await expect(popup.getByRole('button',{name:'修复',exact:true})).toBeVisible();
  await page.screenshot({path:info.outputPath('restore-permission.png'),animations:'disabled'});
  expect(api.calls.some(c=>c.path==='hosts/prepare')).toBe(false);
  await page.keyboard.press('Escape');
  await page.getByRole('button',{name:'开始加速',exact:true}).click();
  await expect(page.getByRole('button',{name:'停止加速',exact:true})).toBeEnabled();
  await expect(connection).toHaveText('游戏连接：需检查');
  if(width===1440)await expect(browserHint).toBeVisible();else await expect(browserHint).toBeHidden();
  expect(api.calls.some(c=>c.path==='hosts/prepare')).toBe(false);
  await page.locator('#activation').screenshot({path:info.outputPath('running-without-restore-permission.png'),animations:'disabled'});
  await page.mouse.move(0,0);await page.getByRole('button',{name:'停止加速',exact:true}).hover();
  await expect(page.getByRole('tooltip')).toHaveText('停止加速');
  await page.getByRole('button',{name:'退出程序',exact:true}).hover();
  await expect(page.getByRole('tooltip')).toContainText('直接退出会保留接入');
  await page.route('**/api/hosts/prepare',route=>route.fulfill({status:400,json:{error:'管理员授权已取消',code:'uac_canceled'}}));
  await connection.hover();
  await popup.getByRole('button',{name:'修复',exact:true}).click();
  await expect(popup.getByRole('button',{name:'修复',exact:true})).toBeEnabled();
  await expect(connection).toHaveText('游戏连接：需检查');
  if(width===1440)await expect(browserHint).toBeVisible();else await expect(browserHint).toBeHidden();
  await expect(page.getByRole('listitem',{name:'管理员授权已取消',exact:true})).toHaveCount(0);
  await page.unroute('**/api/hosts/prepare');
  await page.keyboard.press('Escape');await expect(popup).toBeHidden();
  await connection.focus();
  await page.keyboard.press('Enter');await expect(popup).toBeVisible();
  await expect(popup.getByRole('button',{name:'修复',exact:true})).toBeFocused();
  await page.keyboard.press('Escape');await expect(popup).toBeHidden();
  await expect(connection).toBeFocused();
  await page.keyboard.press('Enter');await expect(popup.getByRole('button',{name:'修复',exact:true})).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(connection).toHaveText('游戏连接：已接入');
  await expect(page.getByRole('button',{name:'停止加速',exact:true})).toBeEnabled();
  if(width===1440)await expect(browserHint).toBeVisible();else await expect(browserHint).toBeHidden();
  expect(api.calls.filter(c=>c.path==='hosts/prepare')).toHaveLength(1);
  await navigate(page,'网络');
  await expect(page.getByRole('button',{name:'开始连通性检测',exact:true})).toBeEnabled();
  expect(api.calls.filter(c=>c.path==='activation/enable')).toHaveLength(1);
});

for(const error of ['hosts 助手连接已中断，请重新启动 SWD 后修复游戏连接','hosts 授权未完成（可能取消了 UAC）：无法连接助手'])test(`restore repair retains failure instructions: ${error}`,async({page})=>{
  const api=await mockAPI(page);api.state.running=true;api.state.hosts={ready:true,managed:true,exitRestorePrepared:false,message:'已配置'};
  await page.route('**/api/hosts/prepare',route=>route.fulfill({status:400,json:{error}}));
  await page.goto('/');
  await page.getByRole('status',{name:'游戏连接',exact:true}).hover();
  const repair=page.getByRole('group',{name:'游戏连接说明',exact:true}).getByRole('button',{name:'修复',exact:true});
  await repair.click();
  await expect(page.getByRole('listitem',{name:error,exact:true})).toBeVisible();
  await expect(page.getByRole('status',{name:'游戏连接',exact:true})).toHaveText('游戏连接：需检查');
  await expect(repair).toBeEnabled();
  await expect(page.getByRole('button',{name:'停止加速',exact:true})).toBeEnabled();
});

for(const restore of [true,false])test(`stop and resume follow the active restore policy (${restore})`,async({page},info)=>{
  const api=await mockAPI(page);
  api.state.activeSettings.restoreHostsOnStopOrExit=restore;
  api.state.settings.restoreHostsOnStopOrExit=!restore;
  // The hint follows its card's 30rem container threshold, not viewport width.
  await page.setViewportSize({width:restore?1440:320,height:900});await page.goto('/');
  const browserHint=page.getByText('可关闭浏览器，减少资源占用',{exact:true});
  const cdnHint=page.getByRole('button',{name:'游戏提示',exact:true});
  await expect(browserHint).toHaveCount(0);
  await expect(cdnHint).toHaveCount(0);
  const card=page.locator('#activation'),before=await card.boundingBox();
  const buttonBefore=await page.getByRole('button',{name:'开始加速',exact:true}).boundingBox();
  await expect(card.getByRole('link',{name:/检查连接|查看接入诊断/})).toHaveCount(0);
  await expect(card.getByRole('button',{name:'游戏接入说明',exact:true})).toHaveCount(0);
  await page.getByRole('button',{name:'开始加速',exact:true}).click();
  const stop=page.getByRole('button',{name:'停止加速',exact:true});
  await expect(stop).toBeEnabled();
  expect(await card.boundingBox()).toEqual(before);
  expect(await stop.boundingBox()).toEqual(buttonBefore);
  if(restore){
    await expect(browserHint).toBeVisible();
    await expect(cdnHint).toBeVisible();
    const titleBox=(await card.getByRole('heading',{name:'加速运行中',exact:true}).boundingBox())!,hintBox=(await card.locator('.acceleration-hints').boundingBox())!;
    expect(hintBox.x).toBeGreaterThan(titleBox.x+titleBox.width);
    expect(hintBox.y).toBeGreaterThanOrEqual(titleBox.y);
    expect(hintBox.y+hintBox.height).toBeLessThanOrEqual(titleBox.y+titleBox.height);
    const cdnBox=(await cdnHint.boundingBox())!,browserBox=(await browserHint.boundingBox())!;
    expect(cdnBox.x).toBe(browserBox.x);
    expect(cdnBox.y+cdnBox.height).toBeLessThanOrEqual(browserBox.y);
    const textStyle=(element:HTMLElement)=>{const style=getComputedStyle(element);return [style.color,style.font,style.textDecorationLine];};
    expect(await cdnHint.evaluate(textStyle)).toEqual(await browserHint.evaluate(textStyle));
    const infoIcon=cdnHint.locator('svg[aria-hidden="true"]');
    await expect(infoIcon).toBeVisible();
    const details=page.getByRole('tooltip').filter({hasText:'请在房间内将 CDN'});
    await expect(details).toBeHidden();
    await cdnHint.hover();
    await expect(details).toHaveText('请在房间内将 CDN 设为 Auto、CF 或 HKG，并将播放器设为 Unity。');
    await page.keyboard.press('Escape');await expect(details).toBeHidden();
    await infoIcon.click();await expect(details).toBeVisible();
    await card.getByRole('heading',{name:'加速运行中'}).click();await expect(details).toBeHidden();
    await cdnHint.focus();await expect(details).toBeVisible();
    await page.keyboard.press('Escape');await expect(details).toBeHidden();
    await expect(cdnHint).toBeFocused();
    await page.keyboard.press('Enter');await expect(details).toBeVisible();
    await page.keyboard.press('Escape');await expect(details).toBeHidden();
    await cdnHint.blur();
    expect(await card.boundingBox()).toEqual(before);
    expect(await stop.boundingBox()).toEqual(buttonBefore);
    await page.setViewportSize({width:1280,height:900});await expect(cdnHint).toBeVisible();
    const compactHints=(await card.locator('.acceleration-hints').boundingBox())!,compactButton=(await stop.boundingBox())!;
    expect(compactHints.x+compactHints.width).toBeLessThan(compactButton.x);
    expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
    await page.setViewportSize({width:390,height:900});await expect(browserHint).toBeHidden();await expect(cdnHint).toBeHidden();
    await page.setViewportSize({width:1440,height:900});await expect(browserHint).toBeVisible();await expect(cdnHint).toBeVisible();
  }else {await expect(browserHint).toBeHidden();await expect(cdnHint).toBeHidden();}
  await card.screenshot({path:info.outputPath('running-card.png'),animations:'disabled'});
  await page.mouse.move(0,0);await stop.hover();
  await expect(page.getByRole('tooltip')).toHaveText('停止加速');
  await stop.click();
  await expect(page.getByRole('button',{name:'开始加速',exact:true})).toBeEnabled();
  await expect(browserHint).toHaveCount(0);
  await expect(cdnHint).toHaveCount(0);
  await expect(page.getByText('视频服务：未运行',{exact:true})).toBeVisible();
  await expect(page.getByText('播放队列：已关闭',{exact:true})).toBeVisible();
  await expect(page.getByText(`游戏连接：${restore?'未接入':'已接入'}`,{exact:true})).toBeVisible();
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('stopped.png'),animations:'disabled'});
  await page.getByRole('button',{name:'开始加速',exact:true}).click();
  await expect(stop).toBeEnabled();
  await expect(page.getByText('播放队列：监控中',{exact:true})).toBeVisible();
  expect(api.calls.filter(c=>c.path.startsWith('activation/')).map(c=>c.path)).toEqual(['activation/enable','activation/disable','activation/enable']);
  expect(api.calls.some(c=>c.path==='exit')).toBe(false);
});

test('stop failure reports the stopped gateway and preserved connection',async({page})=>{
  const api=await mockAPI(page);api.state.running=true;api.state.hosts.ready=true;
  await page.route('**/api/activation/disable',async route=>{
    const error='加速已停止，但未能恢复游戏直连：标记条目已被修改';
    api.state.running=false;api.state.activation={phase:'stopped',error,connectionError:error};
    await route.fulfill({status:400,json:{error}});
  });
  await page.goto('/');await page.getByRole('button',{name:'停止加速',exact:true}).click();
  await expect(page.getByRole('listitem',{name:/加速已停止，但未能恢复游戏直连/})).toBeVisible();
  await expect(page.getByText('视频服务：未运行',{exact:true})).toBeVisible();
  await expect(page.getByText('游戏连接：需检查',{exact:true})).toBeVisible();
  await expect(page.getByRole('button',{name:'开始加速',exact:true})).toBeEnabled();
  await expect(page.getByRole('listitem',{name:'视频加速已停止。',exact:true})).toHaveCount(0);
});
