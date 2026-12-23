import { test, expect } from '@playwright/test';
import { mockAPI } from './api';

test('resource file actions are reachable by standard keyboard navigation',async({page})=>{
  const api=await mockAPI(page);await page.goto('/#/library?view=resources');
  const rows=page.getByRole('table',{name:'曲库资源'}).locator('tbody tr');await expect(rows).toHaveCount(2);
  const remove=rows.first().getByRole('button',{name:'删除本地视频',exact:true});
  await remove.focus();await page.keyboard.press('Space');await expect(page.getByRole('dialog')).toBeVisible();
  await page.getByRole('dialog').getByRole('button',{name:'取消',exact:true}).focus();await page.keyboard.press('Enter');await expect(remove).toBeFocused();
  await expect(rows.nth(1).getByRole('button',{name:'删除本地视频',exact:true})).toBeDisabled();
  const open=rows.first().getByRole('button',{name:'定位文件'});await open.focus();await page.keyboard.press('Enter');
  await expect.poll(()=>api.calls.find(c=>c.path==='cache/open')?.body).toEqual({storageID:'fixture',entries:[{key:'key1',stamp:'stamp1'}]});
  const details=rows.first().getByRole('button',{name:'资源 key1 的详情',exact:true});
  await details.focus();await page.keyboard.press('Enter');
  const popup=page.getByRole('group',{name:'资源 key1 的详情',exact:true});
  await expect(popup.getByRole('link',{name:'测试歌曲 1（ID 1）',exact:true})).toBeFocused();
  await page.keyboard.press('Escape');await expect(popup).toBeHidden();
  await expect(details).toBeFocused();expect(api.calls.some(c=>c.path==='cache/delete')).toBe(false);
});

test('native node file picker rejects oversize files and can reread the same file', async ({page}) => {
  const api = await mockAPI(page);
  await page.goto('/#network-proxy');
  await page.getByRole('radio',{name:'内置 Mihomo',exact:true}).check();
  const picker = page.getByLabel('选择配置文件',{exact:true}), draft = page.getByRole('textbox', {name:'导入配置文件',exact:true});
  await picker.setInputFiles({name:'too-large.yaml',mimeType:'text/yaml',buffer:Buffer.alloc(2*1024*1024+1)});
  await page.getByRole('button',{name:'导入配置文件：错误',exact:true}).hover();
  await expect(page.getByRole('tooltip')).toContainText('配置文件超过 2 MiB');
  await expect(draft).toHaveValue('');
  const file = {name:'nodes.yaml',mimeType:'text/yaml',buffer:Buffer.from('proxies: []')};
  await picker.setInputFiles(file); await expect(draft).toHaveValue('nodes.yaml');
  await page.getByRole('combobox',{name:'配置来源',exact:true}).selectOption('url');
  await page.getByRole('combobox',{name:'配置来源',exact:true}).selectOption('config');
  await expect(draft).toHaveValue('');
  await picker.setInputFiles(file); await expect(draft).toHaveValue('nodes.yaml');
  expect(api.calls.some(c=>c.path==='proxy/import'||c.path==='settings')).toBe(false);
});

test('diagnostic gauge preserves thresholds and stays readable in narrow theme variants', async ({page}, info) => {
  // Compare settled positions when resizing across the sidebar breakpoint.
  await page.emulateMedia({reducedMotion:'reduce'});
  const api = await mockAPI(page);
  await page.setViewportSize({width:320,height:800});
  await page.goto('/#/network');
  for (const [ratio,label] of [[0,'带宽不足'],[1,'带宽不足'],[2,'余量较小'],[2.01,'余量充足'],[256,'余量充足'],[512,'余量充足']] as const) {
    Object.assign(api.diagnostics.calibration, {revision:++api.diagnostics.calibration.revision,run:1,phase:'completed',singleSpeedBPS:500000,fullSpeedBPS:ratio*2000000/8,fullConcurrency:8});
    await api.emit('calibration');
    const gauge=page.getByRole('group', {name:`多连接 ${ratio.toFixed(2)} 倍，${label}`,exact:true});
    await expect(gauge).toBeVisible();
    await expect(gauge.locator('.fui-gc__root')).toBeVisible();
    await expect(gauge.getByRole('option',{name:'≤1 倍带宽不足',exact:true})).toBeVisible();
    await expect(gauge.getByRole('option',{name:'大于 1 倍至 2 倍余量较小',exact:true})).toBeVisible();
    await expect(gauge.getByRole('option',{name:'>2 倍余量充足',exact:true})).toBeVisible();
    await expect(page.getByText(`${(ratio*2).toFixed(2)} Mbps`, {exact:true}).last()).toBeVisible();
    expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  }
  const hint=page.getByRole('button',{name:'测速倍率说明'});
  const gauge=page.getByRole('group',{name:/多连接 .* 倍，余量充足/});
  for(const width of [1280,320]){
    await page.setViewportSize({width,height:800});
    // Read both positions in one layout after the responsive chart settles.
    await expect.poll(()=>hint.evaluate(button=>{
      const bounds=button.closest('[role="group"]')!.getBoundingClientRect();
      const icon=button.getBoundingClientRect();
      return Math.max(Math.abs(icon.y-bounds.y),Math.abs(icon.x-bounds.x));
    })).toBeLessThan(2);
    const layout=()=>gauge.evaluate(el=>Array.from(el.closest('.fui-Card')!.querySelectorAll('.fui-CardHeader,.metrics,.fui-gc__root,p')).map(node=>node.getBoundingClientRect().toJSON()));
    const withHint=await layout();
    const overlay=gauge.locator('.speed-gauge-hint');
    await overlay.evaluate(el=>el.hidden=true);
    expect(await layout()).toEqual(withHint);
    await overlay.evaluate(el=>el.hidden=false);
    await page.getByRole('heading',{name:'下载速度测试',exact:true}).locator('xpath=ancestor::*[contains(concat(" ",normalize-space(@class)," ")," fui-Card ")][1]').screenshot({path:info.outputPath('speed-test-'+width+'.png'),animations:'disabled'});
  }
  await hint.focus();
  await expect(page.getByRole('tooltip')).toContainText('参考视频码率');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('tooltip')).toHaveCount(0);
  for (const theme of ['light','dark','forced'] as const) {
    await page.emulateMedia({colorScheme:theme==='dark'?'dark':'light',forcedColors:theme==='forced'?'active':'none',reducedMotion:'reduce'});
    await expect(page.getByRole('button', {name:'开始下载速度测试'})).toBeEnabled();
    await page.screenshot({path:info.outputPath(`diagnostics-${theme}.png`),fullPage:true,animations:'disabled'});
  }
  expect(api.calls.some(c=>c.path.endsWith('/start'))).toBe(false);
});

test('standard gauge distinguishes live samples, missing samples and restored results', async ({page},info) => {
  const api=await mockAPI(page);
  await page.goto('/#/network');
  await expect(page.getByText('尚未测速',{exact:true})).toBeVisible();
  await expect(page.locator('.fui-gc__root')).toHaveCount(0);
  Object.assign(api.diagnostics.calibration,{revision:2,run:1,running:true,phase:'running',measurementStage:'single',liveSpeedBPS:375000,
    lastValid:{finished:'2026-10-30T12:00:00Z',singleSpeedBPS:500000,fullSpeedBPS:2000000,fullConcurrency:8,referenceBitrateBPS:2000000}});
  await api.emit('calibration');
  const live=page.getByRole('group',{name:'当前 1.50 倍，余量较小（测量中）',exact:true});
  await expect(live).toBeVisible();
  await live.getByRole('option',{name:'≤1 倍带宽不足',exact:true}).focus();
  await page.keyboard.press('ArrowRight');
  await expect(live.getByRole('option',{name:'大于 1 倍至 2 倍余量较小',exact:true})).toBeFocused();
  await page.getByRole('heading',{name:'网络',exact:true}).focus();
  await page.setViewportSize({width:320,height:800});
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('gauge-live.png'),fullPage:true,animations:'disabled'});
  Object.assign(api.diagnostics.calibration,{revision:3,running:false,phase:'canceled'});await api.emit('calibration');
  await expect(page.getByRole('group',{name:'多连接 8.00 倍，余量充足',exact:true})).toBeVisible();
  await expect(page.getByText('已恢复上次结果',{exact:true})).toBeVisible();
  expect(api.calls.some(c=>c.path.endsWith('/start'))).toBe(false);
});
