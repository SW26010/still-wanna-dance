import {launchBrowser} from './browser.mjs';
// Real Console and browser; the test Console supplies the Release response.
import {expect} from '@playwright/test';
import {mkdir} from 'node:fs/promises';
import {join} from 'node:path';

const [base,output]=process.argv.slice(2);
await mkdir(output,{recursive:true});
const browser=await launchBrowser();
try {
  const page=await browser.newPage({viewport:{width:1280,height:900}}),errors=[];
  page.on('pageerror',error=>errors.push(error.message));
  await page.goto(base);
  await expect(page.getByRole('listitem',{name:'发现新版本 v1.0.0',exact:true})).toBeVisible();
  await page.getByRole('link',{name:'查看更新',exact:true}).click();
  const version=page.getByRole('link',{name:'v1.0.0',exact:true});
  const project=page.getByRole('link',{name:/在 GitHub 查看项目/});
  await expect(project).toHaveAttribute('href','https://github.com/next-owner/dance.app');
  await expect(version).toHaveAttribute('href','https://github.com/next-owner/dance.app/releases/tag/v1.0.0');
  const second=await browser.newPage();
  await second.goto(base+'/#/about');
  await expect(second.getByRole('link',{name:'v1.0.0',exact:true})).toBeVisible();
  await expect(second.getByRole('listitem',{name:'发现新版本 v1.0.0',exact:true})).toHaveCount(0);
  await page.reload();
  await expect(version).toBeVisible();
  await expect(page.getByRole('listitem',{name:'发现新版本 v1.0.0',exact:true})).toHaveCount(0);
  const check=page.getByRole('button',{name:'检查更新',exact:true});
  async function checkManually(){
    const response=page.waitForResponse(r=>new URL(r.url()).pathname==='/api/update/check');
    await check.click();
    expect((await response).status()).toBe(200);
    await expect(check).toBeEnabled();
  }
  await checkManually();
  await expect(version).toBeVisible();
  await expect(page.getByRole('listitem',{name:'发现新版本 v1.0.0',exact:true})).toHaveCount(0);
  await page.screenshot({path:join(output,'about-update.png'),fullPage:true});
  const releases=page.getByRole('link',{name:'前往 GitHub 查看版本',exact:true});
  for(let attempt=0;attempt<2;attempt++){
    await checkManually();
    await expect(releases).toHaveAttribute('href','https://github.com/next-owner/dance.app/releases');
    await expect(releases).toBeVisible();
    await expect(version).toHaveCount(0);
  }
  await page.screenshot({path:join(output,'about-releases.png')});
  expect(errors).toEqual([]);
  console.log('Real Console: startup notice, About link, two pages, reload, manual checks and rate-limited releases link passed.');
} finally {await browser.close();}
