import { test, expect } from '@playwright/test';
import {mockAPI, choosePath} from './api';
import { navigate } from './navigation';
import {saveSettings} from './settings-actions';


test('video budget shows the historical estimate as the draft changes', async ({page}, info) => {
  // Compare static geometry across the sidebar breakpoint.
  await page.emulateMedia({reducedMotion:'reduce'});
  const api = await mockAPI(page);
  await page.goto('/#storage-settings');
  const input = page.getByRole('spinbutton', {name:'视频存储预算（GiB）', exact:true});
  const estimate = page.locator('#videoBudgetGiB > .fui-Field > .fui-Label .secondary');
  await expect(estimate).toHaveCount(0);
  await page.getByRole('radio', {name:'限制为', exact:true}).check();
  for (const [budget, expected] of [
    ['0.01','0%'], ['0.25','5%'], ['1','11%'], ['12.34','41%'], ['20','51%'], ['40','65%'],
    ['50','68%'], ['100','75%'], ['130.31','78%'], ['146.69','78%'], ['146.70','78%+'], ['8388607','78%+']
  ]) {
    await input.fill(budget);
    await expect(estimate).toHaveText(`预计请求命中率：约 ${expected}`);
    await expect(input).toHaveAccessibleDescription(`预计请求命中率：约 ${expected}`);
  }
  for (const invalid of ['', '0', '-1', '0.001', '8388608']) {
    await input.fill(invalid);
    await expect(estimate).toHaveCount(0);
  }
  await input.fill('12.5');
  await page.getByRole('button',{name:'增加视频预算',exact:true}).click();await expect(input).toHaveValue('13.5');
  await page.getByRole('button',{name:'减少视频预算',exact:true}).click();await expect(input).toHaveValue('12.5');
  await input.press('ArrowUp');await expect(input).toHaveValue('13.5');
  await input.press('ArrowDown');await expect(input).toHaveValue('12.5');
  await input.fill('40');
  for (const width of [320,1280]) {
    await page.setViewportSize({width,height:900});
    await page.emulateMedia({colorScheme:width === 320 ? 'dark' : 'light',reducedMotion:'reduce'});
    await expect(estimate).toBeVisible();
    const group = page.getByRole('radiogroup',{name:'保留下载的视频',exact:true});
    const title = page.getByText('保留下载的视频',{exact:true});
    const estimateBox = (await estimate.boundingBox())!;
    expect(estimateBox.y + estimateBox.height).toBeLessThanOrEqual((await group.boundingBox())!.y);
    expect(estimateBox.x).toBeGreaterThan((await title.boundingBox())!.x + (await title.boundingBox())!.width);
    const favorites = page.getByRole('checkbox',{name:'优先保留收藏视频',exact:true});
    const top = (await favorites.boundingBox())!.y;
    for (const mode of ['不保留','不限制','限制为']) {
      await page.getByRole('radio',{name:mode,exact:true}).check();
      expect((await favorites.boundingBox())!.y).toBe(top);
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect((await input.locator('..').boundingBox())!.width).toBeLessThanOrEqual(100);
    await page.locator('#videoBudgetGiB').screenshot({path:info.outputPath(`estimate-${width}.png`),animations:'disabled'});
  }
  await page.getByRole('radio', {name:'不保留', exact:true}).check();
  await expect(estimate).toHaveCount(0);
  await page.getByRole('radio', {name:'不限制', exact:true}).check();
  await expect(estimate).toHaveCount(0);
  expect(api.calls.some(call => call.path === 'settings')).toBe(false);
});

test('the smallest saved byte budget still shows an estimate', async ({page}) => {
  const api = await mockAPI(page);
  api.state.settings.videoStorageMode = 'limited';
  api.state.settings.videoBudgetBytes = Math.round(0.01 * 1073741824);
  await page.goto('/#storage-settings');
  await expect(page.locator('#videoBudgetGiB > .fui-Field > .fui-Label .secondary')).toHaveText('预计请求命中率：约 0%');
});

test('settings keep the video directory editable without losing its saved or draft path', async ({page}, info) => {
  const api = await mockAPI(page);
  const savedPath = 'D:\\SWD\\storage';
  api.state.settings.videoDir = savedPath;
  api.state.settings.videoStorageMode = 'none';
  await page.emulateMedia({colorScheme:'dark'});
  await page.goto('/#storage-settings');
  const path = page.getByRole('textbox', {name:'本地视频目录', exact:true});
  await expect(path).toBeVisible();
  await expect(path).toBeEnabled();
  await expect(path).toHaveValue(savedPath);
  await page.locator('#storage-settings').screenshot({path:info.outputPath('settings-independent-directory.png'),animations:'disabled'});
  await page.getByRole('radio', {name:'限制为', exact:true}).check();
  await expect(path).toBeEnabled();
  const draftPath = 'D:\\SWD\\new-storage';
  await choosePath(page, '本地视频目录', draftPath);
  await page.getByRole('radio', {name:'不保留', exact:true}).check();
  await page.getByRole('radio', {name:'不限制', exact:true}).check();
  await expect(path).toBeEnabled();
  await expect(path).toHaveValue(draftPath);
  await page.getByRole('radio', {name:'不保留', exact:true}).check();
  await saveSettings(page,'待重启');
  expect(api.calls.find(c=>c.path==='settings')?.body).toEqual({videoDir:draftPath});
  expect(api.state.settings.videoStorageMode).toBe('none');
  await page.reload();
  await expect(path).toBeEnabled();
  await expect(path).toHaveValue(draftPath);
});


test('settings preserve all three storage choices and the entered budget across saves', async ({page}, info) => {
  const api = await mockAPI(page);
  await page.goto('/#storage-settings');
  const input = page.getByRole('spinbutton', {name:'视频存储预算（GiB）', exact:true});
  const none = page.getByRole('radio', {name:'不保留', exact:true});
  const limited = page.getByRole('radio', {name:'限制为', exact:true});
  const unlimited = page.getByRole('radio', {name:'不限制', exact:true});
  await expect(page.getByRole('radiogroup', {name:'保留下载的视频',exact:true}).getByRole('radio')).toHaveCount(3);
  await expect(unlimited).toBeChecked();
  await expect(input).toBeDisabled();
  await none.check();
  await expect(input).toBeDisabled();
  await expect(input).toHaveValue('0');
  await page.getByRole('button', {name:'保存设置', exact:true}).click();
  await expect(page.getByRole('button', {name:'重启并应用'})).toBeEnabled();
  expect(api.state.settings).toMatchObject({videoStorageMode:'none',videoBudgetBytes:40*1073741824});
  expect(api.state.activeSettings.videoStorageMode).toBe('unlimited');
  expect(api.calls.find(c=>c.path==='settings')?.body).not.toHaveProperty('cacheUnlimited');
  await page.reload();
  await expect(none).toBeChecked();
  await expect(input).toHaveValue('0');
  await page.locator('#videoBudgetGiB').screenshot({path:info.outputPath('settings-none.png'),animations:'disabled'});
  await limited.check();
  await expect(input).toHaveValue('40');
  await input.fill('');
  await input.pressSequentially('0.25');
  await expect(limited).toBeChecked();
  await expect(input).toHaveValue('0.25');
  await input.fill('12.5');
  await none.check();
  await limited.check();
  await expect(input).toHaveValue('12.5');
  await unlimited.check();
  await limited.check();
  await expect(input).toHaveValue('12.5');
  await navigate(page,'曲库');
  await expect(page.locator('#video-import, #batch').getByText('本地视频：已用 2.000 GiB / 不限制',{exact:true})).toHaveCount(2);
  await expect(page.locator('#video-import, #batch').locator('.fui-MessageBar')).toHaveCount(0);
  await navigate(page,'曲库');await page.getByRole('link',{name:'视频存储预算',exact:true}).click();
  await expect(limited).toBeChecked();
  await expect(input).toHaveValue('12.5');
  await saveSettings(page,'待重启');
  expect(api.state.settings).toMatchObject({videoStorageMode:'limited',videoBudgetBytes:12.5*1073741824});
  await page.reload();
  await expect(limited).toBeChecked();
  await expect(input).toHaveValue('12.5');
  await none.check();
  await page.getByRole('button', {name:'放弃更改', exact:true}).click();
  await expect(limited).toBeChecked();
  await expect(input).toHaveValue('12.5');
  await unlimited.check();
  await saveSettings(page,'待重启');
  expect(api.state.settings).toMatchObject({videoStorageMode:'unlimited',videoBudgetBytes:12.5*1073741824});
  await page.reload();
  await expect(unlimited).toBeChecked();
});


test('no retention overrides the remembered budget and keeps manual actions available', async ({page}) => {
  const api = await mockAPI(page);
  api.state.activeSettings.videoStorageMode = 'none';
  await page.goto('/#/library?view=resources');
  await expect(page.getByRole('region',{name:'曲库概览'}).getByText('不保留',{exact:true})).toBeVisible();
  await navigate(page,'曲库');
  await expect(page.getByRole('button',{name:'下载缺失视频',exact:true})).toBeEnabled();
  await expect(page.getByRole('button',{name:'检查缺失视频',exact:true})).toBeEnabled();
  for(const id of ['video-import','batch']){
    const panel=page.locator('#'+id),notice=panel.locator('.fui-MessageBar');
    await expect(panel).toContainText('本地视频：已用 2.000 GiB / 不保留普通视频');
    await expect(notice).toHaveCount(0);
    await expect(panel.getByRole('link',{name:'前往设置',exact:true})).toHaveAttribute('href','#videoBudgetGiB');
  }
  await navigate(page,'加速');await expect(page.getByRole('heading',{name:'视频需求',exact:true})).toBeVisible();
});

for(const width of [320,390,1280])test(`empty storage keeps actions and settings links available (${width})`,async({page},info)=>{
  const api=await mockAPI(page);api.files.splice(0);api.state.activeSettings.videoStorageMode='none';api.state.settings.videoStorageMode='none';
  api.state.activeSettings.retainFavorites=false;
  await page.setViewportSize({width,height:900});await page.emulateMedia({colorScheme:width===390?'dark':'light',forcedColors:width===320?'active':'none'});
  await page.goto('/#/library');await expect(page.getByRole('button',{name:'下载缺失视频',exact:true})).toBeEnabled();
  for(const id of ['video-import','batch']){
    const panel=page.locator('#'+id),notice=panel.locator('.fui-MessageBar');
    await expect(panel).toContainText('本地视频：已用 0.000 GiB / 不保留普通视频');
    await expect(notice).toHaveCount(0);
    await panel.scrollIntoViewIfNeeded();await panel.screenshot({path:info.outputPath(`${id}-${width}.png`),animations:'disabled'});
    expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
    await panel.getByRole('link',{name:'前往设置',exact:true}).click();await expect(page.locator('#videoBudgetGiB')).toBeFocused();
    await expect(page.getByRole('radio',{name:'不保留',exact:true})).toBeChecked();
    await expect(page.getByRole('radio',{name:'不保留',exact:true})).toBeInViewport();
    await navigate(page,'曲库');
  }
  expect(api.calls.some(c=>['settings','import/start','batch/start'].includes(c.path))).toBe(false);
});

test('storage summaries use the active budget, allow over-budget actions and explain their shared snapshot',async({page},info)=>{
  const api=await mockAPI(page);
  api.state.activeSettings.videoStorageMode='limited';api.state.activeSettings.videoBudgetBytes=1073741824;
  api.state.settings.videoStorageMode='limited';api.state.settings.videoBudgetBytes=40*1073741824;
  await page.goto('/#/library');
  await expect.poll(()=>api.calls.filter(c=>c.path==='library').length).toBe(2);
  for(const id of ['video-import','batch']){
    const panel=page.locator('#'+id),summary=panel.getByText('本地视频：已用 2.000 GiB / 预算 1.000 GiB',{exact:true});
    await expect(summary).toBeVisible();await expect(panel.locator('.fui-MessageBar')).toHaveCount(0);
    await summary.focus();await expect(page.getByRole('tooltip')).toHaveText(/^最后检查时间：.+/);
    await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
    for(const width of [1280,390]){
      await page.setViewportSize({width,height:900});await page.emulateMedia({colorScheme:width===390?'dark':'light'});
      await panel.screenshot({path:info.outputPath(`${id}-limited-${width}.png`),animations:'disabled'});
      expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
    }
  }
  await expect(page.getByRole('button',{name:'下载缺失视频',exact:true})).toBeEnabled();
  await choosePath(page,'外部目录','C:\\Fixture-Videos');
  await expect(page.getByRole('button',{name:'扫描并导入',exact:true})).toBeEnabled();
  expect(api.calls.filter(c=>c.path==='library')).toHaveLength(2);
  expect(api.calls.some(c=>['settings','import/start','batch/start'].includes(c.path))).toBe(false);
});

test('settings reject invalid budgets and inactive choices recover from an invalid draft', async ({page}) => {
  const api = await mockAPI(page);
  await page.goto('/#storage-settings');
  const limited = page.getByRole('radio',{name:'限制为',exact:true});
  await limited.check();
  const input = page.getByRole('spinbutton',{name:'视频存储预算（GiB）',exact:true});
  for (const invalid of ['0', '-1', '0.001', '12.345', 'abc', '8388608', '']) {
    await input.fill(invalid);
    await page.getByRole('button',{name:'保存设置',exact:true}).click();
    expect(api.calls.filter(c=>c.path==='settings')).toHaveLength(0);
  }
  await page.getByRole('radio',{name:'不限制',exact:true}).check();
  await expect(input).toBeDisabled();
  await expect(input).toHaveValue('40');
  await expect(page.getByRole('button',{name:'保存设置',exact:true})).toBeDisabled();
  await limited.check();
  await input.fill('-1');
  await page.getByRole('radio',{name:'不保留',exact:true}).check();
  await saveSettings(page,'待重启');
  expect(api.state.settings).toMatchObject({videoStorageMode:'none',videoBudgetBytes:0});
});
