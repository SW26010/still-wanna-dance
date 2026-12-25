const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('../../webui/node_modules/@playwright/test');

async function run() {
  const browser = await chromium.launch({channel:'msedge'});
  try {
    const page = await browser.newPage();
    await page.setContent('<textarea maxlength="2000"></textarea><input type="password"><input maxlength="0">');
    await page.evaluate(() => {
      window.requests = [];
      chrome.webview = {
        postMessage: message => requests.push(message),
        addEventListener: (_, callback) => { window.finish = text => callback({data:text}); }
      };
    });
    await page.addScriptTag({path:path.join(__dirname,'panel.js')});
    const field = page.locator('textarea');
    const prefix = '中'.repeat(1999);
    await field.evaluate((el,value) => { el.value=value; }, prefix+'😀');
    await field.focus();
    assert.equal(await page.evaluate(()=>requests.at(-1)), 'm:2000:'+prefix);
    await page.evaluate(()=>finish('甲'.repeat(2002)));
    assert.equal(await field.inputValue(),'甲'.repeat(2000));
    await field.evaluate(el=>el.maxLength=3);
    await page.evaluate(()=>finish('甲乙😀'));
    assert.equal(await field.inputValue(),'甲乙');
    await page.evaluate(()=>finish('甲😀'));
    assert.equal(await field.inputValue(),'甲😀');
    const password=page.locator('[type=password]');
    await password.fill('a:b');
    await password.blur();
    await password.focus();
    assert.equal(await page.evaluate(()=>requests.at(-1)),'p:65536:a:b');
    const previous=await page.evaluate(()=>requests.length);
    await page.locator('input[maxlength]').focus();
    assert.equal(await page.evaluate(()=>requests.length),previous);
    console.log('PASS: keyboard open limits, current field limit on return, UTF-16 boundaries, unrestricted and zero-length fields');
  } finally { await browser.close(); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});
