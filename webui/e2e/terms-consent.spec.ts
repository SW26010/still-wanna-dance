import {test,expect} from '@playwright/test';
import {readFileSync} from 'node:fs';
import {mockAPI} from './api';
import {expectWithClock} from './clock';

const notice=readFileSync(new URL('../../internal/legal/TERMS.txt',import.meta.url),'utf8');

test('the notice emphasizes key sentences in place without changing the text or accepting it',async({page})=>{
  const api=await mockAPI(page);
  Object.assign(api.terms,{accepted:false,text:notice});
  await page.goto('/?gate=1');
  const dialog=page.getByRole('alertdialog'), article=dialog.getByRole('article');
  await expect(article).toBeVisible();
  await expect(dialog.getByRole('list',{name:'使用条款要点'})).toHaveCount(0);
  expect(await article.textContent()).toBe(notice);
  await expect(article.getByRole('heading')).toHaveCount(8);
  const emphasis=article.locator('strong:not([role="heading"])');
  for(const phrase of ['作品的使用权','hosts 文件','恢复失败','清理本地视频','另行确认','回收站','不会自动上传','永久保留','按现状提供','不承担赔偿责任']){
    const sentence=emphasis.filter({hasText:phrase});
    await expect(sentence).toHaveText(/^[^。\n]+。$/);
  }
  await expect(emphasis.filter({hasText:'不承担赔偿责任'})).toContainText('在法律和软件许可证允许的范围内');
  await expect(emphasis.filter({hasText:'您可以通过 GitHub'})).toHaveCount(0);
  expect(api.calls.some(c=>c.path==='terms/accept'||c.path==='status')).toBe(false);
});

test('an empty notice cannot be accepted and can be reloaded',async({page})=>{
  const api=await mockAPI(page);
  Object.assign(api.terms,{accepted:false,text:'  '});
  await page.goto('/?gate=1');
  const dialog=page.getByRole('alertdialog');
  await expect(dialog).toContainText('条款正文为空');
  await expect(dialog.getByRole('button',{name:'同意完整条款'})).toBeDisabled();
  await expect(dialog.getByRole('article')).toHaveCount(0);
  api.terms.text=notice;
  await dialog.getByRole('button',{name:'重新读取条款'}).click();
  await expect(dialog.getByRole('button',{name:'同意完整条款'})).toBeEnabled();
  expect(await dialog.getByRole('article').textContent()).toBe(notice);
});

for(const path of ['/?gate=1','/terms?gate=1'])test(`unaccepted terms open automatically and gate business reads (${path})`,async({page})=>{
  const api=await mockAPI(page);api.terms.accepted=false;
  await page.goto(path);
  const dialog=page.getByRole('alertdialog');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('article')).toContainText(api.terms.text);
  await expect(dialog.getByRole('button',{name:'恢复游戏直连'})).toHaveCount(0);
  await page.keyboard.press('Escape');await expect(dialog).toBeVisible();
  expect(api.calls.some(c=>c.path==='status'||c.path==='terms/accept')).toBe(false);
  await dialog.getByRole('button',{name:'同意完整条款'}).click();
  await expect(dialog).toHaveCount(0);
  await expect.poll(()=>api.calls.filter(c=>c.path==='status').length).toBeGreaterThan(0);
  expect(api.calls.filter(c=>c.path==='terms/accept').map(c=>c.body)).toEqual([{version:'fixture',sha256:'fixture-hash',agree:true,contentRights:true}]);
  expect(api.calls.some(c=>c.path.startsWith('setup'))).toBe(false);
  await page.reload();await expect(dialog).toHaveCount(0);
});

for(const managed of [true,false])test(`unreadable hosts disable restoration until the mapping is known (managed=${managed})`,async({page})=>{
  const api=await mockAPI(page);
  api.terms.accepted=false;
  api.state.hosts={ready:false,readFailed:true,message:'读取失败'};
  await page.clock.install();
  await page.goto('/?gate=1');
  const dialog=page.getByRole('alertdialog'),restore=dialog.getByRole('button',{name:'恢复游戏直连'});
  const tooltip=page.getByRole('tooltip'),reason='暂时无法确认游戏接入状态';
  await expect(restore).toBeVisible();
  await expect(restore).toBeDisabled();
  await expect(dialog.getByRole('button',{name:'同意完整条款'})).toBeEnabled();
  await expect(dialog.getByRole('button',{name:'不同意并退出'})).toBeEnabled();
  await restore.hover();
  await expect(tooltip).toHaveText(reason);
  await page.keyboard.press('Escape');
  await expect(tooltip).toBeHidden();
  await page.mouse.move(0,0);
  await dialog.getByRole('button',{name:'不同意并退出'}).focus();
  await page.keyboard.press('Shift+Tab');
  await expect(restore).toBeFocused();
  await expect(tooltip).toHaveText(reason);
  await page.keyboard.press('Enter');
  await page.keyboard.press('Space');
  api.state.hosts={ready:managed,managed,message:''};
  if(managed)await expectWithClock(page,()=>restore.isEnabled()).toBe(true);
  else await expectWithClock(page,()=>restore.count()).toBe(0);
  await expect(tooltip).toBeHidden();
  expect(await dialog.evaluate(el=>el.contains(document.activeElement))).toBe(true);
  const reads=()=>api.calls.filter(c=>c.path==='terms/current').length;
  const settled=reads();
  await page.clock.fastForward(10000);
  expect(reads()).toBe(settled);
  expect(api.calls.some(c=>['activation/restore','terms/accept','status'].includes(c.path))).toBe(false);
});

test('hosts recheck stops when another tab has accepted the terms',async({page})=>{
  const api=await mockAPI(page);
  api.terms.accepted=false;
  api.state.hosts={ready:false,readFailed:true,message:'读取失败'};
  await page.clock.install();
  await page.goto('/?gate=1');
  const dialog=page.getByRole('alertdialog');
  await expect(dialog.getByRole('button',{name:'恢复游戏直连'})).toBeDisabled();
  api.terms.accepted=true;
  await expectWithClock(page,()=>dialog.count()).toBe(0);
  await expect(page.getByRole('button',{name:'开始加速',exact:true})).toBeVisible();
  const reads=()=>api.calls.filter(c=>c.path==='terms/current').length;
  const settled=reads();
  await page.clock.fastForward(10000);
  expect(reads()).toBe(settled);
  expect(api.calls.some(c=>['activation/restore','terms/accept'].includes(c.path))).toBe(false);
});

test('terms allow retrying restoration without accepting or accessing business data',async({page})=>{
  const api=await mockAPI(page);
  api.terms.accepted=false;api.terms.needsConfirmation=true;
  api.state.hosts={ready:true,managed:true,message:'已接入'};
  let release=()=>{};
  const gate=new Promise<void>(resolve=>release=resolve);
  await page.route('**/api/activation/restore',async route=>{
    await gate;
    await route.fulfill({status:400,json:{error:'管理员授权已取消',code:'uac_canceled'}});
  },{times:1});
  await page.goto('/?gate=1');
  const dialog=page.getByRole('alertdialog'),restore=dialog.getByRole('button',{name:'恢复游戏直连'});
  const exit=dialog.getByRole('button',{name:'不同意并退出'});
  await restore.focus();await page.keyboard.press('Enter');
  await expect(restore).toBeDisabled();await expect(exit).toBeDisabled();
  await expect(dialog.getByRole('button',{name:'同意完整条款'})).toBeDisabled();
  await expect(dialog).toContainText('正在恢复游戏直连');
  api.setAuthorizationPending('terms');
  const authorization=dialog.getByRole('progressbar',{name:'正在等待 Windows 授权结果'});
  await expect(authorization).toBeInViewport();
  await page.keyboard.press('Escape');
  await expect(dialog).toBeVisible();
  api.setAuthorizationPending();
  await expect(authorization).toBeHidden();
  release();
  await expect(dialog).toContainText('管理员授权已取消');
  await expect(restore).toBeEnabled();
  await restore.click();
  await expect(dialog.getByText('已移除 SWD 托管的游戏映射。',{exact:true})).toBeVisible();
  await expect(restore).toHaveCount(0);
  expect(await dialog.evaluate(el=>el.contains(document.activeElement))).toBe(true);
  expect(api.calls.filter(c=>c.path==='activation/restore')).toHaveLength(1);
  await exit.click();
  await expect(dialog).toContainText('正在退出应用并处理游戏连接。');
  await expect.poll(()=>api.calls.filter(c=>c.path==='exit').length).toBe(1);
  expect(api.calls.some(c=>['terms/accept','status','activation/enable','settings'].includes(c.path))).toBe(false);
});

test('a terms update asks for confirmation without reporting a broken receipt',async({page})=>{
  const api=await mockAPI(page);
  Object.assign(api.terms,{accepted:false,needsConfirmation:true,versionChanged:true});
  await page.goto('/?gate=1');
  const dialog=page.getByRole('alertdialog');
  await expect(dialog.getByText('使用条款已更新，请重新阅读并确认。',{exact:true})).toBeVisible();
  await expect(dialog).not.toContainText('之前的同意记录无法验证');
  expect(api.calls.some(c=>c.path==='terms/accept'||c.path==='status')).toBe(false);
  await dialog.getByRole('button',{name:'同意完整条款'}).click();
  await expect(dialog).toHaveCount(0);
});

test('failed consent remains modal and retries without enabling business reads',async({page})=>{
  const api=await mockAPI(page);api.terms.accepted=false;api.terms.needsConfirmation=true;let fail=true;
  await page.route('**/api/terms/accept',async r=>{
    if(fail)return r.fulfill({status:500,json:{error:'凭据无法保存'}});
    api.terms.accepted=true;await r.fulfill({json:{ok:true}});
  });
  await page.goto('/?gate=1');const dialog=page.getByRole('alertdialog');
  await expect(dialog).toContainText('之前的同意记录无法验证');
  await dialog.getByRole('button',{name:'同意完整条款'}).click();
  await expect(dialog).toContainText('凭据无法保存');
  expect(api.calls.some(c=>c.path==='status')).toBe(false);
  fail=false;await dialog.getByRole('button',{name:'同意完整条款'}).click();
  await expect(dialog).toHaveCount(0);await expect(page.getByRole('button',{name:'开始加速',exact:true})).toBeVisible();
});

test('an unreadable receipt explains the problem and keeps the terms gate closed until retry succeeds',async({page})=>{
  const api=await mockAPI(page);let readable=false;
  const message='之前的同意记录暂时无法读取。请检查文件占用或权限后重试。';
  Object.assign(api.terms,{accepted:false,needsConfirmation:true,receiptReadError:message});
  await page.route('**/api/terms/accept',async route=>{
    if(!readable)return route.fulfill({status:500,body:message});
    api.terms.accepted=true;
    await route.fulfill({json:{ok:true}});
  });
  await page.goto('/?gate=1');
  const dialog=page.getByRole('alertdialog');
  const accept=dialog.getByRole('button',{name:'同意完整条款'});
  await expect(dialog.getByText(message,{exact:true})).toBeVisible();
  await expect(dialog.getByRole('article')).toContainText(api.terms.text);
  await accept.click();
  await expect(dialog).toContainText('条款确认未保存');
  await expect(dialog).toBeVisible();
  expect(api.calls.some(c=>c.path==='status')).toBe(false);
  readable=true;
  await accept.click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole('button',{name:'开始加速',exact:true})).toBeVisible();
});

test('saved consent reports startup failure and allows repair',async({page})=>{
  const api=await mockAPI(page);api.terms.accepted=false;
  await page.route('**/api/terms/accept',async route=>{
    api.terms.accepted=true;
    await route.fulfill({json:{ok:true,warning:'条款已保存，但代理或网络监测启动失败；请检查设置和日志，修复后重启程序。'}});
  });
  await page.goto('/?gate=1');const dialog=page.getByRole('alertdialog');
  await dialog.getByRole('button',{name:'同意完整条款'}).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator('.fui-ToastTitle').filter({hasText:'条款已保存，但代理或网络监测启动失败；请检查设置和日志，修复后重启程序。'})).toBeVisible();
  await expect.poll(()=>api.calls.filter(c=>c.path==='status').length).toBeGreaterThan(0);
});

test('unavailable terms can be retried and declining exits without accepting',async({page})=>{
  const api=await mockAPI(page);api.terms.accepted=false;let fail=true;
  await page.route('**/api/terms/current',r=>fail?r.fulfill({status:503,body:'暂不可读'}):r.fulfill({json:api.terms}));
  await page.goto('/?gate=1');const dialog=page.getByRole('alertdialog');
  await expect(dialog.getByRole('button',{name:'同意完整条款'})).toBeDisabled();
  await expect(dialog).toContainText('暂不可读');fail=false;
  await dialog.getByRole('button',{name:'重新读取条款'}).click();
  await expect(dialog.getByRole('button',{name:'同意完整条款'})).toBeEnabled();
  await dialog.getByRole('button',{name:'不同意并退出'}).click();
  await expect.poll(()=>api.calls.filter(c=>c.path==='exit').length).toBe(1);
  expect(api.calls.some(c=>c.path==='terms/accept'||c.path==='status')).toBe(false);
});

test('terms fit a narrow viewport and retain keyboard focus',async({page},info)=>{
  const api=await mockAPI(page);api.terms.accepted=false;api.terms.text=notice;
  api.state.hosts={ready:true,managed:true,message:'已接入'};
  await page.setViewportSize({width:320,height:800});await page.emulateMedia({colorScheme:'dark'});
  await page.goto('/?gate=1');const dialog=page.getByRole('alertdialog');
  await expect(dialog.getByRole('button',{name:'恢复游戏直连'})).toBeVisible();
  await expect(dialog.getByRole('heading',{name:'1. 软件许可'})).toBeInViewport();
  const liability=dialog.getByRole('heading',{name:'软件担保与责任限制'});
  await liability.scrollIntoViewIfNeeded();
  await expect(liability).toBeInViewport();
  for(let i=0;i<12;i++){await page.keyboard.press('Tab');expect(await dialog.evaluate(el=>el.contains(document.activeElement))).toBe(true);}
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('terms-mobile.png'),fullPage:true,animations:'disabled'});
});

test('old wizard links and receipts cannot restore removed work',async({page})=>{
  const api=await mockAPI(page);
  await page.addInitScript(()=>sessionStorage.setItem('swd-setup-application','old-receipt'));
  for(const path of ['/?setup=1','/#/setup']){
    await page.goto(path);await expect(page.getByRole('heading',{level:1,name:'加速',exact:true})).toBeVisible();
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
  }
  expect(api.calls.some(c=>c.path.startsWith('setup'))).toBe(false);
});
