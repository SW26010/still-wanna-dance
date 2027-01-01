import {test,expect} from '@playwright/test';
import {mockAPI} from './api';
import {navigate} from './navigation';

for(const width of [320,1280])test(`unsaved changes explain blocked restart without moving toolbar (${width})`,async({page},info)=>{
  const api=await mockAPI(page);
  Object.assign(api.state.settings,{logLevel:'debug',autoAccelerate:true});
  api.state.restartRequired=true;
  await page.setViewportSize({width,height:800});
  await page.goto('/#/settings');
  const actions=page.getByRole('region',{name:'设置操作',exact:true});
  const restart=actions.getByRole('button',{name:'重启并应用',exact:true});
  const before=await actions.boundingBox(),buttonBefore=await restart.boundingBox();
  await page.getByRole('tab',{name:'下载与缓存',exact:true}).click();
  await page.getByRole('spinbutton',{name:'同时下载数量',exact:true}).fill('17');
  await page.getByRole('tab',{name:'常规',exact:true}).click();
  await expect(restart).toBeDisabled();
  // Tab focus can scroll a narrow page; compare both states at the same offset.
  await page.evaluate(()=>scrollTo({top:0,behavior:'instant'}));
  expect(await actions.boundingBox()).toEqual(before);
  expect(await restart.boundingBox()).toEqual(buttonBefore);
  await restart.hover();
  await expect(page.getByRole('tooltip')).toHaveText('其他页面仍有未保存配置，请保存或放弃后再重启。');
  await page.keyboard.press('Escape');await page.mouse.move(0,0);
  await restart.focus();await expect(page.getByRole('tooltip')).toContainText('未保存配置');
  await page.keyboard.press('Enter');
  expect(api.calls.some(call=>call.path==='restart')).toBe(false);
  await page.screenshot({path:info.outputPath('blocked-restart.png')});
  await page.getByRole('tab',{name:'下载与缓存',exact:true}).click();
  await page.getByRole('button',{name:'放弃更改',exact:true}).click();
  await page.getByRole('tab',{name:'常规',exact:true}).click();
  await expect(restart).toBeEnabled();await restart.hover();
  await expect(page.getByRole('tooltip')).toContainText('管理员授权');
});

for(const width of [320,390,1280])test(`settings actions stay visible while editing and saving (${width})`,async({page},info)=>{
  const api=await mockAPI(page);
  await page.setViewportSize({width,height:800});
  await page.emulateMedia({colorScheme:width===390?'dark':'light'});
  await page.goto('/#prepareAheadSeconds');
  const actions=page.getByRole('region',{name:'设置操作',exact:true});
  await page.getByRole('spinbutton',{name:'提前准备时间（秒）',exact:true}).fill('777');
  await expect(actions).toBeInViewport();
  const bar=await actions.boundingBox(),field=await page.getByRole('spinbutton',{name:'提前准备时间（秒）',exact:true}).boundingBox();
  expect(bar!.y).toBeGreaterThanOrEqual(0);
  expect(field!.y).toBeGreaterThanOrEqual(bar!.y+bar!.height);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('settings-actions.png')});
  await actions.getByRole('button',{name:'保存设置',exact:true}).click();
  await expect(actions.getByRole('button',{name:'重启并应用',exact:true})).toBeEnabled();
  expect(api.state.settings.prepareAheadSeconds).toBe(777);
  await page.getByRole('spinbutton',{name:'提前准备时间（秒）',exact:true}).fill('888');
  await actions.getByRole('button',{name:'放弃更改',exact:true}).click();
  await expect(page.getByRole('spinbutton',{name:'提前准备时间（秒）',exact:true})).toHaveValue('777');
});

test('invalid fields stay visible and receive validation focus without a native bubble',async({page})=>{
  const api=await mockAPI(page);await page.goto('/#prepareAheadSeconds');


  const input=page.getByRole('spinbutton',{name:'同时下载数量',exact:true});
  await input.fill('0');
  await page.getByRole('button',{name:'保存设置',exact:true}).click();

  await expect(input).toBeFocused();
  expect(api.calls.some(call=>call.path==='settings')).toBe(false);
  await input.fill('16');
  await expect(page.getByRole('button',{name:'保存设置',exact:true})).toBeDisabled();
});

test('help sections and direct anchors work without requiring a status connection',async({page})=>{
  await mockAPI(page);
  await page.route('**/api/status*',r=>r.fulfill({status:503,body:'offline'}));
  await page.goto('/help');
  for(const name of ['启动与退出','视频加载不出来，先做什么？','留多少空间，哪些视频会保存？','备份与升级','反馈问题']){
    await expect(page.getByRole('heading',{name,exact:true})).toBeVisible();
  }
  await expect(page.getByRole('button',{name:'恢复游戏直连',exact:true})).toBeDisabled();
  await page.goto('/#help-paths');
  await expect(page.locator('#help-paths')).toBeFocused();
  await expect(page.locator('#help-paths')).toBeInViewport();
  await page.reload();
  await expect(page.locator('#help-paths')).toBeFocused();
  await navigate(page,'关于');
  await expect.poll(()=>page.evaluate(()=>scrollY)).toBe(0);
});

for(const width of [320,1280])test(`uninstall restores the game connection and reports the outcome in a toast (${width})`,async({page},info)=>{
  const api=await mockAPI(page);
  api.state.running=true;api.state.hosts={ready:true,managed:true,message:'已接入'};
  api.state.settings.restoreHostsOnStopOrExit=false;api.state.activeSettings.restoreHostsOnStopOrExit=false;
  const settings=structuredClone(api.state.settings);
  await page.setViewportSize({width,height:850});await page.goto('/#/help');
  const restore=page.getByRole('button',{name:'恢复游戏直连',exact:true});
  await restore.focus();await page.keyboard.press('Enter');
  const notice=page.getByRole('listitem',{name:'已移除 SWD 托管的游戏映射。可以退出程序后卸载。',exact:true});
  await expect(notice).toBeVisible();await expect(restore).toBeFocused();await expect(restore).toBeEnabled();
  const bounds=await notice.boundingBox();
  expect(bounds!.x+bounds!.width).toBeGreaterThan(width-40);
  expect(bounds!.y+bounds!.height).toBeGreaterThan(800);
  expect(api.state.running).toBe(false);expect(api.state.hosts.managed).toBe(false);
  expect(api.state.settings).toEqual(settings);expect(api.state.activeSettings.restoreHostsOnStopOrExit).toBe(false);
  expect(api.calls.filter(c=>c.path==='activation/restore')).toHaveLength(1);
  expect(api.calls.some(c=>c.path==='settings'||c.path==='exit')).toBe(false);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('restore-toast.png')});
  await restore.click();
  await expect(page.getByRole('listitem',{name:'未发现 SWD 接入，无需恢复。可以退出程序后卸载。',exact:true})).toBeVisible();
});

test('uninstall recovery disables repeat submissions and reports canceled or failed authorization',async({page})=>{
  const api=await mockAPI(page);
  api.state.running=true;api.state.hosts={ready:true,managed:true,message:'已接入'};
  let release=()=>{},attempts=0;
  const gate=new Promise<void>(resolve=>release=resolve);
  await page.route('**/api/activation/restore',async route=>{
    attempts++;
    if(attempts===1){await gate;await route.fulfill({status:400,json:{error:'管理员授权已取消',code:'uac_canceled'}});}
    else await route.fulfill({status:400,json:{error:'恢复失败，请检查 hosts 文件权限。'}});
  });
  await page.goto('/#/help');
  const restore=page.getByRole('button',{name:'恢复游戏直连',exact:true});
  await restore.click();await expect(restore).toBeDisabled();
  api.setAuthorizationPending('restore');
  const dialog=page.getByRole('dialog',{name:'等待管理员授权'});
  await expect(dialog).toBeVisible();
  await page.keyboard.press('Enter');expect(attempts).toBe(1);
  api.setAuthorizationPending();
  await expect(dialog).toBeHidden();
  release();
  await expect(page.getByRole('listitem',{name:'管理员授权已取消',exact:true})).toBeVisible();
  await expect(restore).toBeEnabled();expect(api.state.running).toBe(true);expect(api.state.hosts.managed).toBe(true);
  await restore.click();
  await expect(page.getByRole('listitem',{name:'恢复失败，请检查 hosts 文件权限。',exact:true})).toBeVisible();
  await expect(restore).toBeEnabled();
  expect(attempts).toBe(2);expect(api.calls.some(c=>c.path==='settings'||c.path==='exit')).toBe(false);
});

test('exit restoration changes only after saving and applies to this exit',async({page},info)=>{
  const api=await mockAPI(page);await page.setViewportSize({width:390,height:850});await page.goto('/#/settings');

  const restore=page.getByRole('checkbox',{name:'停止加速或退出时恢复游戏直连',exact:true});
  await expect(restore).toBeChecked();await restore.uncheck();
  expect(api.calls.some(c=>c.path==='settings'||c.path.startsWith('hosts/'))).toBe(false);
  await page.getByRole('button',{name:'保存设置',exact:true}).click();
  await expect(restore).toBeEnabled();
  await expect(page.getByRole('region',{name:'设置操作',exact:true}).getByRole('status')).toHaveText('已生效');
  expect(api.state.settings).toEqual(api.state.activeSettings);
  await expect(page.getByRole('button',{name:'保存设置',exact:true})).toBeDisabled();
  await expect(page.getByRole('button',{name:'重启并应用',exact:true})).toBeDisabled();
  expect(api.state.settings.restoreHostsOnStopOrExit).toBe(false);expect(api.state.activeSettings.restoreHostsOnStopOrExit).toBe(false);
  await page.screenshot({path:info.outputPath('exit-policy.png'),fullPage:true});
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.getByRole('button',{name:'退出程序',exact:true}).hover();
  expect(api.state.hosts.ready).toBe(false);
  await expect(page.getByRole('tooltip')).toContainText('退出时会保留已有的游戏接入设置。下次播放前，请启动 SWD 并确认加速已开启。');
});

test('failed exit permission preparation keeps the draft and original exit policy',async({page})=>{
  const api=await mockAPI(page);
  api.state.settings.restoreHostsOnStopOrExit=false;api.state.activeSettings.restoreHostsOnStopOrExit=false;
  await page.route('**/api/settings',route=>route.fulfill({status:400,json:{error:'未保存设置：退出恢复权限授权已取消'}}));
  await page.goto('/#/settings');

  const restore=page.getByRole('checkbox',{name:'停止加速或退出时恢复游戏直连',exact:true});
  await restore.check();
  await page.getByRole('button',{name:'保存设置',exact:true}).click();
  await expect(page.getByRole('listitem',{name:'未保存设置：退出恢复权限授权已取消',exact:true})).toBeVisible();
  await expect(restore).toBeChecked();
  await expect(page.getByRole('button',{name:'保存设置',exact:true})).toBeEnabled();
  await page.getByRole('button',{name:'退出程序',exact:true}).hover();
  await expect(page.getByRole('tooltip')).toContainText('退出时会保留已有的游戏接入设置');
});

for(const width of [320,1280])test(`help terms and task links work at ${width}px`,async({page},info)=>{
  await mockAPI(page);await page.setViewportSize({width,height:900});
  await page.emulateMedia({colorScheme:width===320?'dark':'light'});
  await page.goto('/#/help');
  const guide=page.locator('.help-guide');
  for(const term of ['上游连接','SOCKS5','内置 Mihomo','房间队列预加载','预计请求命中率','VRCX']){
    const trigger=guide.locator('.help-term').getByText(term,{exact:true});
    await trigger.hover();await expect(page.getByRole('tooltip')).toBeVisible();
    await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toBeHidden();
    await page.mouse.move(0,0);await trigger.focus();await expect(page.getByRole('tooltip')).toBeVisible();
    await expect(trigger).toHaveAccessibleDescription(/.+/);
    await page.keyboard.press('Escape');
  }
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('help.png'),fullPage:true});
  for(const [name,id] of [['设置 → 网络','network-proxy'],['设置 → 存储','storage-settings'],['导入历史','vrcx-import'],['导入视频','video-import'],['批量下载缺失视频','batch']]){
    await page.goto('/#/help');await guide.getByRole('link',{name,exact:true}).click();
    await expect(page.locator('#'+id)).toBeFocused();await expect(page.locator('#'+id)).toBeInViewport();
  }
});
