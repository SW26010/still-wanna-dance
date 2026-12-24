const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('../../webui/node_modules/@playwright/test');

async function run() {
  const browser = await chromium.launch({ channel: 'msedge' });
  try {
    for (const vr of [false, true]) {
      const page = await browser.newPage();
      await page.addInitScript(() => {
        window.events = [];
        chrome.webview = {postMessage() {}, addEventListener() {}};
        document.addEventListener('dragstart', e => events.push([e.target.id, e.defaultPrevented]));
      });
      if (vr) await page.addInitScript({path: path.join(__dirname, 'panel.js')});
      await page.route('http://127.0.0.1/test', route => route.fulfill({contentType:'text/html', body:`
        <aside class="navigation-items"><a href="#/timeline" style="display:block;width:160px;height:40px">历史</a></aside>
        <p id="text">Selectable paragraph of ordinary body text</p><input type="range" value="0">
        <img id="image" width="60" height="60" alt="cover" src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='60' height='60'%3E%3C/svg%3E">
        <div id="opt" draggable="true" data-swd-vr-drag>Move</div><div id="zone">Drop here</div>`}));
      await page.goto('http://127.0.0.1/test');
      await page.mouse.move(77,21); await page.mouse.down(); await page.mouse.move(69,23,{steps:4}); await page.mouse.up();
      assert.equal(await page.evaluate(()=>location.hash), vr ? '#/timeline' : '');
      await page.locator('#image').dragTo(page.locator('#zone'));
      assert.equal(await page.evaluate(()=>events.some(([id])=>id==='image')), !vr);
      await page.locator('#zone').evaluate(el=>{
        el.ondragover=e=>e.preventDefault();
        el.ondrop=e=>{e.preventDefault();el.dataset.dropped='yes';};
      });
      await page.locator('#opt').dragTo(page.locator('#zone'));
      assert.equal(await page.locator('#zone').getAttribute('data-dropped'),'yes');
      const box = await page.locator('#text').boundingBox();
      await page.mouse.move(box.x+2,box.y+8); await page.mouse.down(); await page.mouse.move(box.x+100,box.y+8,{steps:8}); await page.mouse.up();
      assert.ok(await page.evaluate(()=>getSelection().toString().length>0));
      if (vr) assert.ok(await page.locator('#text').evaluate(el=>!el.dispatchEvent(new DragEvent('dragstart',{bubbles:true,cancelable:true}))));
      const slider=await page.locator('input').boundingBox();
      await page.mouse.move(slider.x+7,slider.y+slider.height/2); await page.mouse.down();
      await page.mouse.move(slider.x+slider.width-8,slider.y+slider.height/2,{steps:8}); await page.mouse.up();
      assert.ok(Number(await page.locator('input').inputValue())>85);
      await page.close();
      console.log(vr?'VR drag checks passed':'Desktop control passed');
    }
  } finally { await browser.close(); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});
