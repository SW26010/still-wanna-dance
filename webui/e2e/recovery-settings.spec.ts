import {test,expect} from '@playwright/test';
import {mockAPI} from './api';

test('default build requires an explicit upstream when repairing active Mihomo settings',async({page})=>{
  const api=await mockAPI(page);
  Object.assign(api.state.settings,{upstreamMode:'proxy',proxyBackend:'mihomo'});
  const fields={upstreamMode:'当前配置使用内置 Mihomo。'};
  await page.route('**/api/recovery/settings',route=>route.fulfill({json:{...api.state,fields}}));
  await page.goto('/?standard&recovery#network-proxy');
  const group=page.getByRole('radiogroup',{name:'上游连接',exact:true});
  await expect(group.getByRole('radio')).toHaveCount(2);
  await expect(group.getByRole('radio',{checked:true})).toHaveCount(0);
  await expect(page.getByRole('button',{name:'上游连接：错误',exact:true})).toBeVisible();
  await expect(page.getByRole('textbox',{name:'导入配置文件',exact:true})).toHaveCount(0);
  const save=page.getByRole('button',{name:'保存设置',exact:true});
  await expect(save).toBeDisabled();
  await group.getByRole('radio',{name:'直连',exact:true}).check();
  await expect(page.getByRole('button',{name:'上游连接：错误',exact:true})).toHaveCount(0);
  await save.click();
  await expect.poll(()=>api.calls.find(c=>c.path==='settings')?.body).toEqual({upstreamMode:'direct'});
  expect(api.calls.some(c=>c.path.startsWith('proxy/'))).toBe(false);
});

for(const initialFailure of [false,true])test(`recovery retains a rejected draft through read failure (initial failure: ${initialFailure})`,async({page})=>{
  const api=await mockAPI(page);
  let failRead=initialFailure,failSave=true;
  const saves:unknown[]=[];
  await page.route('**/api/recovery/settings',route=>failRead
    ?route.fulfill({status:503,json:{error:'测试配置读取失败'}})
    :route.fulfill({json:api.state}));
  await page.route('**/api/settings',async route=>{
    const patch=route.request().postDataJSON();saves.push(patch);
    if(failSave){failRead=true;await route.fulfill({status:500,json:{error:'测试保存失败'}});}
    else{Object.assign(api.state.settings,patch);await route.fulfill({json:{ok:true}});}
  });
  await page.goto('/?recovery#/settings');
  const field=page.getByRole('combobox',{name:'程序日志级别',exact:true});
  const save=page.getByRole('button',{name:'保存设置',exact:true});
  const error=page.getByText('Error: 测试配置读取失败',{exact:true});
  if(initialFailure){
    await expect(error).toBeVisible();await expect(field).toHaveCount(0);
    failRead=false;
    await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
  }
  await expect(field).toHaveValue('info');await field.selectOption('debug');
  await save.click();
  await expect(error).toBeVisible();
  await expect(field).toBeVisible();await expect(field).toHaveValue('debug');
  await expect(field).toBeDisabled();await expect(save).toBeDisabled();
  expect(saves).toEqual([{logLevel:'debug'}]);
  expect(api.state.settings.logLevel).toBe('info');
  failRead=false;
  await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
  await expect(error).toBeHidden();await expect(field).toBeEnabled();
  await expect(field).toHaveValue('debug');await expect(save).toBeEnabled();
  failSave=false;await save.click();
  await expect(save).toBeDisabled();await expect(field).toBeEnabled();
  await expect(field).toHaveValue('debug');
  expect(saves).toEqual([{logLevel:'debug'},{logLevel:'debug'}]);
  expect(api.state.settings.logLevel).toBe('debug');
});
