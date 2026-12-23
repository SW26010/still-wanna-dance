import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import {annualEntries,checkWebUI,webuiManifest,webuiOutputs} from './check-webui.mjs';

test('freshness rejects changed, added, removed source and modified output; accepts Git CRLF checkout',()=>{
  const temp=fs.mkdtempSync(path.join(os.tmpdir(),'swd-webui-'));
  try {
    const files=['LICENSE','THIRD-PARTY-NOTICES.txt','docs/licenses/ZASHBOARD-NOTICES.txt','docs/research/cache-priority/study-data.json','docs/research/category-cover-assets-20261112.json','webui/src/main.tsx','webui/build.mjs','webui/package-inputs.mjs','docs/licenses/zashboard-packages.json','webui/package.json','webui/pnpm-lock.yaml','webui/pnpm-workspace.yaml','webui/tsconfig.json','docs/licenses/fluentui-system-icons-LICENSE','scripts/check-webui.mjs','scripts/prepare-category-covers.py',...webuiOutputs];
    for(const name of files){fs.mkdirSync(path.dirname(path.join(temp,name)),{recursive:true});fs.writeFileSync(path.join(temp,name),'original\n');}
    const image=path.join(temp,'internal/console/assets/webui/category-covers/default.webp'),imageBytes=Buffer.from([82,73,70,70,0,255,13,10]);
    fs.mkdirSync(path.dirname(image),{recursive:true});fs.writeFileSync(image,imageBytes);
    fs.writeFileSync(path.join(temp,'webui/build-manifest.json'),JSON.stringify(webuiManifest(temp)));
    checkWebUI(temp);
    assert.deepEqual(annualEntries(temp),{});
    const year = path.join(temp,'webui/src/annual/2099');
    fs.mkdirSync(year,{recursive:true});
    fs.writeFileSync(path.join(year,'main.tsx'),'example');
    assert.deepEqual(annualEntries(temp),{'annual-2099':'src/annual/2099/main.tsx'});
    const outputs = ['js','css'].map(ext=>'internal/console/assets/webui/annual-2099.'+ext);
    for (const output of outputs) fs.writeFileSync(path.join(temp,output),'bundle');
    const withReport = webuiManifest(temp);
    for (const output of outputs) assert.ok(withReport.outputs[output]);
    fs.unlinkSync(path.join(year,'main.tsx'));
    fs.rmdirSync(year);
    assert.throws(()=>webuiManifest(temp),/obsolete annual report asset/);
    for (const output of outputs) fs.unlinkSync(path.join(temp,output));
    checkWebUI(temp);
    const oversized=path.join(path.dirname(image),'oversized.webp');
    fs.writeFileSync(oversized,Buffer.alloc(1024*1024));assert.throws(()=>webuiManifest(temp),/1 MiB runtime budget/);fs.unlinkSync(oversized);
    fs.writeFileSync(image,Buffer.from([82,73,70,70,0,254,13,10]));assert.throws(()=>checkWebUI(temp),/Stale/);fs.writeFileSync(image,imageBytes);
    const pipeline=path.join(temp,'scripts/prepare-category-covers.py');
    fs.writeFileSync(pipeline,'changed');assert.throws(()=>checkWebUI(temp),/Stale/);fs.writeFileSync(pipeline,'original\n');
    const source=path.join(temp,'webui/src/main.tsx');
    fs.writeFileSync(source,'original\r\n');checkWebUI(temp);
    const study=path.join(temp,'docs/research/cache-priority/study-data.json');
    fs.writeFileSync(study,'changed');assert.throws(()=>checkWebUI(temp),/Stale/);fs.writeFileSync(study,'original\n');
    for(const file of ['webui/package-inputs.mjs','docs/licenses/webui-packages.json','docs/licenses/zashboard-packages.json']){
      const input=path.join(temp,file);
      fs.writeFileSync(input,'changed');assert.throws(()=>checkWebUI(temp),/Stale/);fs.writeFileSync(input,'original\n');
    }
    fs.writeFileSync(source,'changed');assert.throws(()=>checkWebUI(temp),/Stale/);fs.writeFileSync(source,'original\n');
    const added=path.join(temp,'webui/src/new.tsx');fs.writeFileSync(added,'new');assert.throws(()=>checkWebUI(temp),/Stale/);fs.unlinkSync(added);
    fs.unlinkSync(source);assert.throws(()=>checkWebUI(temp),/Stale/);fs.writeFileSync(source,'original\n');
    fs.writeFileSync(path.join(temp,webuiOutputs[0]),'modified');assert.throws(()=>checkWebUI(temp),/Stale/);
  } finally {
    const target=path.resolve(temp);
    if(path.dirname(target)!==path.resolve(os.tmpdir())||!path.basename(target).startsWith('swd-webui-'))throw Error('Unsafe cleanup path');
    fs.rmSync(target,{recursive:true,force:true});
  }
});
