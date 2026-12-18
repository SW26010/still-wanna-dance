import {test,expect} from '@playwright/test';
import {mockAPI} from './api';
import {navigate} from './navigation';
import {expectWithClock} from './clock';

test('catalog errors clear after a later successful refresh',async({page},info)=>{
  await page.clock.install();
  const api=await mockAPI(page);
  const warning='在线曲库更新失败：主来源 Udon：清单接口返回 503';
  api.state.catalogSync={initializing:false,checking:false,error:warning};
  api.state.batch={scanOnly:true,total:2,checked:2,hits:1,missing:1,catalog:{revision:'20261101000000'},catalogWarning:warning,phase:'本地检查完成'};
  await page.route('**/api/inventory',r=>r.fulfill({json:{coverageKnown:true,totalSongs:2,coveredSongs:1,updated:'2026-11-01T00:00:00Z',catalogRevision:'20261101000000',catalog:{revision:'20261101000000'}}}));
  await page.setViewportSize({width:390,height:844});await page.goto('/#/library');
  await expect(page.getByRole('group',{name:'曲库覆盖率',exact:true})).toContainText('50.0%');
  await expect(page.locator('.fui-Toast').getByText(warning,{exact:true})).toBeVisible();
  const panel=page.locator('#batch');
  await expect(panel.getByText('在线曲库更新失败，本次使用已有清单。',{exact:true})).toBeVisible();
  await panel.getByRole('button',{name:'在线更新错误详情',exact:true}).click();
  await expect(page.locator('.fui-PopoverSurface:visible')).toContainText(warning);
  await page.keyboard.press('Escape');
  api.state.catalogSync.error=undefined;
  api.state.batch.catalogWarning=undefined;
  await expectWithClock(page,()=>page.locator('.fui-Toast').count()).toBe(0);
  await expect(panel.getByRole('button',{name:'重试更新',exact:true})).toHaveCount(0);
  await expect(panel.getByText(warning,{exact:true})).toHaveCount(0);
  await expect(panel.getByText('本地检查完成',{exact:true})).toBeVisible();
  await expect(page.getByRole('group',{name:'曲库覆盖率',exact:true})).toContainText('50.0%');
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await panel.screenshot({path:info.outputPath('catalog-backup-silent.png')});
});

test('offline video import reports file failures without a catalog refresh',async({page},info)=>{
  const api=await mockAPI(page);
  api.state.import={id:1,phase:'导入完成',total:2,checked:2,imported:1,failed:1,error:'unreadable.mp4：源视频无法读取'};
  await page.setViewportSize({width:390,height:844});
  await page.goto('/#/library');
  const panel=page.locator('#video-import');
  await expect(panel.getByRole('status')).toContainText('已导入 1 · 跳过 0 · 失败 1');
  await expect(panel.getByText('unreadable.mp4：源视频无法读取',{exact:true})).toBeVisible();
  await expect(panel.getByRole('button',{name:'扫描并导入',exact:true})).toBeVisible();
  await expect(panel.getByText(/在线曲库更新失败/)).toHaveCount(0);
  expect(api.calls.some(c=>c.path==='inventory/scan')).toBe(false);
  await panel.screenshot({path:info.outputPath('offline-import-failure.png')});
  api.state.import={id:2,phase:'导入完成',total:2,checked:2,imported:1,skipped:1};
  await page.reload();
  await expect(panel.getByRole('status')).toContainText('失败 0');
});

test('manual library download leaves the running queue alone',async({page})=>{
  const api=await mockAPI(page);
  api.state.queue={desired:true,running:true,songs:[{songId:42}]};
  await page.goto('/#/library');
  await page.locator('#batch').getByRole('button',{name:'下载缺失视频',exact:true}).click();
  expect(api.calls.filter(c=>/^(batch\/|queue\/)/.test(c.path)).map(c=>c.path)).toEqual(['batch/start']);
  await navigate(page,'加速');
  await expect(page.getByRole('status',{name:'播放队列',exact:true})).toHaveText('播放队列：监控中');
});

test('sample preparation points to library and connectivity without fetching a catalog',async({page},info)=>{
  const api=await mockAPI(page);
  Object.assign(api.diagnostics.calibration,{run:1,phase:'failed',reason:'preparation_insufficient'});
  await api.emit('calibration');
  await page.setViewportSize({width:390,height:844});
  await page.goto('/#/network');
  const error=page.getByText(/可用测速样本不足/);
  await expect(error).toBeVisible();
  await expect(error).toContainText('检查曲库与连通性后重试');
  await expect(page.getByRole('button',{name:'开始连通性检测',exact:true})).toBeEnabled();
  await expect(page.getByRole('button',{name:'测速技术详情',exact:true})).toHaveCount(0);
  await page.getByRole('heading',{name:'下载速度测试',exact:true}).locator('..').getByRole('status').focus();
  await expect(page.getByRole('tooltip')).toContainText('并发连接数');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('tooltip')).toBeHidden();
  await expect(page.getByRole('navigation',{name:'页面导航',exact:true})).toBeHidden();
  await page.screenshot({path:info.outputPath('sample-error.png'),fullPage:true,animations:'disabled'});
  await expect(page.getByText('检测上游：直连',{exact:true})).toBeVisible();
  await expect(page.getByRole('combobox',{name:'检测上游',exact:true})).toHaveCount(0);
  await page.getByRole('button',{name:'开始下载速度测试',exact:true}).click();
  await expect(error).toBeHidden();
  expect(api.calls.filter(c=>c.path==='network/calibration/start')).toHaveLength(1);
  expect(api.calls.some(c=>c.path==='batch/scan')).toBe(false);
});

for(const cached of [true,false])test(`local scan distinguishes online catalog failure and retries (${cached})`,async({page},info)=>{
  const api=await mockAPI(page);
  const warning='在线曲库更新失败：主来源 Udon：清单接口返回 503';
  api.state.batch={scanOnly:true,running:false,catalogWarning:warning,
    phase:cached?'本地检查完成；可通过下载缺失视频获取缺失视频':'暂无可用的歌曲清单，未开始本地检查。请重试在线更新。',
    catalog:{revision:cached?'fixture-v1':''},total:cached?2:0,checked:cached?2:0,hits:1,missing:1,failed:0};
  if(cached)api.state.lastBatch={...api.state.batch,updated:'2026-10-21T00:00:00Z'};
  await page.route('**/api/batch/scan',async r=>{
    api.calls.push({path:'batch/scan',body:r.request().postDataJSON()});
    api.state.batch={scanOnly:true,running:true,phase:'正在更新歌曲清单'};
    await r.fulfill({json:{ok:true}});
  });
  await page.setViewportSize({width:390,height:844});await page.goto('/#/library');
  const panel=page.locator('#batch');
  await expect(panel.getByText(cached?'在线曲库更新失败，本次使用已有清单。':'没有可用清单，请重试更新。',{exact:true})).toBeVisible();
  await panel.getByRole('button',{name:'在线更新错误详情',exact:true}).click();
  await expect(page.locator('.fui-PopoverSurface:visible')).toContainText(warning);
  await page.keyboard.press('Escape');
  await expect(panel.getByText(api.state.batch.phase!,{exact:true})).toBeVisible();
  if(cached){await panel.getByRole('button',{name:'上次完成的批量任务',exact:true}).click();await expect(page.locator('.fui-PopoverSurface:visible')).toContainText('共 2 · 已有 1 · 缺失 1');await page.keyboard.press('Escape');}
  else await expect(panel.getByRole('button',{name:'上次完成的批量任务',exact:true})).toHaveCount(0);
  await panel.screenshot({path:info.outputPath('catalog-error.png')});
  await panel.getByRole('button',{name:'重试更新',exact:true}).click();
  await expect(panel.getByText('正在更新歌曲清单',{exact:true})).toBeVisible();
  await expect(panel.getByRole('button',{name:'重试更新',exact:true})).toHaveCount(0);
  expect(api.calls.filter(c=>c.path==='batch/scan')).toHaveLength(1);
  expect(api.calls.some(c=>c.path==='batch/start')).toBe(false);
});
