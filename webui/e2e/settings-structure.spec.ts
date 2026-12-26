import {test,expect} from '@playwright/test';
import {mockAPI} from './api';

for(const width of [320,1280])for(const section of ['settings','about'] as const)test(`route tabs retain keyboard focus in ${section} at ${width}px`,async({page})=>{
  await mockAPI(page);
  await page.setViewportSize({width,height:800});await page.goto('/#/'+section);
  const list=page.getByRole('tablist',{name:section==='settings'?'设置分类':'关于内容'});
  const names=section==='settings'?['常规','存储','下载与缓存','网络']:['介绍','使用帮助','使用条款','许可证与声明'];
  await list.getByRole('tab',{name:names[0],exact:true}).focus();
  for(let i=1;i<=names.length;i++){
    await page.keyboard.press('ArrowRight');
    const tab=list.getByRole('tab',{name:names[i%names.length],exact:true});
    await expect(tab).toBeFocused();
    await page.keyboard.press(i%2?'Enter':'Space');
    await expect(tab).toHaveAttribute('aria-selected','true');
    // Include deferred anchor focus after the selected panel has rendered.
    await page.evaluate(()=>new Promise<void>(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve()))));
    await expect(tab).toBeFocused();
  }
  await page.goBack();await expect(list.getByRole('tab',{name:names.at(-1),exact:true})).toHaveAttribute('aria-selected','true');
  await page.goForward();await expect(list.getByRole('tab',{name:names[0],exact:true})).toHaveAttribute('aria-selected','true');
  await page.reload();await expect(list.getByRole('tab',{name:names[0],exact:true})).toHaveAttribute('aria-selected','true');
});

test('six primary pages and section links reach their current owners',async({page})=>{
  await mockAPI(page);await page.goto('/#/settings');
  await expect(page.getByRole('navigation',{name:'页面导航'}).getByRole('link')).toHaveText(['加速','历史','曲库','网络','设置','关于']);
  for(const name of ['常规','存储','下载与缓存','网络'])await expect(page.getByRole('tablist',{name:'设置分类'}).getByRole('tab',{name,exact:true})).toBeVisible();
  await page.getByRole('tab',{name:'存储',exact:true}).click();
  for(const label of ['数据库文件','本地视频目录'])await expect(page.getByRole('textbox',{name:label,exact:true})).toBeVisible();
  for(const text of ['当前数据库：','当前完整视频目录：','当前临时视频缓存目录：'])await expect(page.getByText(text,{exact:false})).toHaveCount(0);
  await expect(page.getByRole('textbox',{name:'临时视频缓存目录',exact:true})).toHaveCount(0);
  await expect(page.getByRole('radiogroup',{name:'激进的缓存回收策略',exact:true})).toHaveCount(0);
  await expect(page.getByRole('spinbutton',{name:'延续保护时间（秒）',exact:true})).toHaveCount(0);
  await page.getByRole('tab',{name:'下载与缓存',exact:true}).click();
  await expect(page.getByRole('textbox',{name:'临时视频缓存目录',exact:true})).toBeVisible();
  await expect(page.getByRole('radiogroup',{name:'激进的缓存回收策略',exact:true})).toHaveCount(0);
  await expect(page.getByRole('spinbutton',{name:'延续保护时间（秒）',exact:true})).toBeVisible();
  for(const [hash,title,field] of [['#storage-settings','设置','优先保留收藏视频'],['#prepareAheadSeconds','设置','提前准备时间（秒）'],['#service','加速',''],['#/library?view=resources','曲库',''],['#queue','加速',''],['#recent','历史','']]){
    await page.evaluate(hash=>{location.hash=hash;},hash);
    await expect(page.getByRole('heading',{level:1,name:title,exact:true})).toBeVisible();
    if(field)await expect(page.getByLabel(field)).toBeVisible();
  }
  await page.evaluate(()=>{location.hash='#network-proxy';});
  await expect(page.getByLabel('上游连接',{exact:true})).toBeVisible();
  await expect(page.getByLabel('上游连接',{exact:true})).toHaveCount(1);
  await page.getByRole('tab',{name:'网络',exact:true}).click();
  await expect(page.getByRole('combobox',{name:'播放地址接口选择',exact:true})).toHaveCount(0);
  await expect(page.getByRole('spinbutton',{name:'自动测速间隔（分钟）',exact:true})).toHaveCount(0);
  await page.evaluate(()=>{location.hash='#help-paths';});
  await expect(page.getByRole('tab',{name:'使用帮助',exact:true})).toHaveAttribute('aria-selected','true');
  await expect(page.getByRole('heading',{name:'反馈问题',exact:true})).toBeVisible();
  await expect(page.locator('#help-paths')).toBeFocused();
  await expect(page.locator('#help-paths')).toBeInViewport();
});

test('tab drafts survive and saves merge only the submitted section',async({page})=>{
  const {calls,state}=await mockAPI(page);await page.goto('/#prepareAheadSeconds');
  await page.getByRole('spinbutton',{name:'提前准备时间（秒）',exact:true}).fill('900');
  await page.getByRole('tab',{name:'常规',exact:true}).click();
  await page.getByLabel('启动程序时自动打开 WebUI',{exact:true}).uncheck();
  await page.getByRole('button',{name:'保存设置',exact:true}).click();
  await expect.poll(()=>calls.filter(c=>c.path==='settings').length).toBe(1);
  expect(calls.filter(c=>c.path==='settings')[0].body).toEqual({autoOpenWebUI:false});
  expect(state.settings.autoOpenWebUI).toBe(false);expect(state.settings.prepareAheadSeconds).toBe(500);
  await page.getByRole('tab',{name:'下载与缓存',exact:true}).click();
  await expect(page.getByRole('spinbutton',{name:'提前准备时间（秒）',exact:true})).toHaveValue('900');
  await page.getByRole('button',{name:'保存设置',exact:true}).click();
  await expect.poll(()=>calls.filter(c=>c.path==='settings').length).toBe(2);
  expect(calls.filter(c=>c.path==='settings')[1].body).toEqual({prepareAheadSeconds:900});
  expect(state.settings.autoOpenWebUI).toBe(false);expect(state.settings.prepareAheadSeconds).toBe(900);
});

test('theme autosaves independently of drafts and survives reload',async({page})=>{
  const {calls,state}=await mockAPI(page);await page.emulateMedia({colorScheme:'light'});await page.goto('/#/settings');
  await page.getByLabel('启动程序时自动打开 WebUI',{exact:true}).uncheck();
  await page.getByLabel('主题',{exact:true}).selectOption('dark');
  await expect(page.locator('#root > .app-provider')).toHaveAttribute('data-theme','dark');
  await expect(page.locator('link[rel="icon"]')).toHaveAttribute('href','/favicon.ico');
  await expect.poll(()=>state.settings.theme).toBe('dark');
  expect(state.activeSettings.theme).toBe('dark');expect(state.restartRequired).toBe(false);
  expect(state.settings.autoOpenWebUI).toBe(true);
  await expect(page.getByLabel('启动程序时自动打开 WebUI',{exact:true})).not.toBeChecked();
  await page.getByRole('button',{name:'放弃更改',exact:true}).click();
  await expect(page.getByLabel('主题',{exact:true})).toHaveValue('dark');
  await page.reload();await expect(page.getByLabel('主题',{exact:true})).toHaveValue('dark');
  await page.getByLabel('主题',{exact:true}).selectOption('light');
  await expect(page.locator('#root > .app-provider')).toHaveAttribute('data-theme','light');
  await expect(page.locator('link[rel="icon"]')).toHaveAttribute('href','/favicon-light.ico');
  await expect(page.getByRole('button',{name:'保存设置',exact:true})).toBeDisabled();
  await page.getByLabel('主题',{exact:true}).selectOption('system');
  await expect(page.locator('#root > .app-provider')).toHaveAttribute('data-theme','light');
  await page.emulateMedia({colorScheme:'dark'});await expect(page.locator('#root > .app-provider')).toHaveAttribute('data-theme','dark');
  expect(calls.some(c=>c.path==='settings')).toBe(false);
  expect(calls.filter(c=>c.path==='settings/theme').map(c=>c.body)).toEqual([{theme:'dark'},{theme:'light'},{theme:'system'}]);
});

test('theme failures preserve appearance and status polling follows program changes',async({page})=>{
  const {state}=await mockAPI(page);await page.emulateMedia({colorScheme:'light'});
  await page.addInitScript(()=>localStorage.setItem('swd-theme','dark'));
  await page.goto('/#/settings');
  await expect(page.locator('#root > .app-provider')).toHaveAttribute('data-theme','light');
  await page.route('**/api/settings/theme',route=>route.fulfill({status:400,body:'配置文件无法写入'}));
  await page.getByLabel('主题',{exact:true}).selectOption('dark');
  await expect(page.getByText('配置文件无法写入',{exact:true})).toBeVisible();
  await expect(page.getByLabel('主题',{exact:true})).toHaveValue('system');
  await expect(page.locator('#root > .app-provider')).toHaveAttribute('data-theme','light');
  expect(state.settings.theme).toBe('system');
  state.settings.theme=state.activeSettings.theme='dark';
  await expect(page.locator('#root > .app-provider')).toHaveAttribute('data-theme','dark',{timeout:10000});
  await expect(page.getByLabel('主题',{exact:true})).toHaveValue('dark');
});

test('fresh status corrects a delayed theme save after another client restores the previous preference',async({page})=>{
  const {state,calls}=await mockAPI(page);await page.emulateMedia({colorScheme:'light'});
  let saved=false,release!:()=>void;
  const held=new Promise<void>(resolve=>{release=resolve;});
  await page.route('**/api/settings/theme',async route=>{
    expect(route.request().postDataJSON()).toEqual({theme:'dark'});
    state.settings.theme=state.activeSettings.theme='dark';saved=true;
    await held;await route.fulfill({json:{ok:true}});
  });
  // Keep the intermediate dark value out of this page's status snapshots.
  await page.route('**/api/status*',async route=>{if(saved)await held;await route.fallback();});
  await page.goto('/#/settings');
  const theme=page.getByLabel('主题',{exact:true});
  await expect(theme).toHaveValue('system');
  await theme.selectOption('dark');await expect.poll(()=>saved).toBe(true);
  // Another client saves system while this page still awaits its success response.
  state.settings.theme=state.activeSettings.theme='system';
  const reads=calls.filter(c=>c.path==='status').length;
  release();
  await expect.poll(()=>calls.filter(c=>c.path==='status').length).toBeGreaterThan(reads);
  await expect(theme).toBeEnabled();
  await expect(theme).toHaveValue('system');
  await expect(page.locator('#root > .app-provider')).toHaveAttribute('data-theme','light');
  await expect(page.locator('link[rel="icon"]')).toHaveAttribute('href','/favicon-light.ico');
});

test('about groups help, agreement and offline license links',async({page})=>{
  await mockAPI(page);await page.goto('/#/about');
  await page.getByRole('tab',{name:'许可证与声明'}).click();
  for(const [name,path] of [['软件许可证原文','software-license.txt'],['程序第三方声明原文','third-party-notices.txt'],['WebUI 第三方声明原文','webui-notices.txt']])await expect(page.getByRole('link',{name,exact:true})).toHaveAttribute('href','/assets/webui/'+path);
  await page.getByRole('tab',{name:'使用条款'}).click();await expect(page.getByRole('article',{name:'完整使用条款'})).toBeVisible();
  await page.getByRole('tab',{name:'使用帮助'}).click();await expect(page.getByRole('heading',{name:'启动与退出',exact:true})).toBeVisible();
  await page.getByRole('tab',{name:'介绍',exact:true}).click();
  await expect(page.getByRole('heading',{name:'文件位置',exact:true})).toBeVisible();
  await expect(page.getByRole('tabpanel').getByText('程序日志',{exact:true})).toBeVisible();
  await expect(page.getByRole('button',{name:'打开日志文件夹',exact:true})).toHaveCount(0);
});
