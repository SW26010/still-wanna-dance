import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import crypto from 'node:crypto';
import {pnpm,collectFrontend,installDashboardDependencies} from './webui-source.mjs';
import {npmInputs,verifyNpmSources} from './npm-source.mjs';
import {downloadSource} from './fetch-source-input.mjs';
import {webuiPackages} from '../webui/package-inputs.mjs';
import {withTemp} from './release-source.mjs';

test('linked WebUI inputs retain notices and sources for each version, excluding unused code',t=>{
  const root=fs.mkdtempSync(path.join(os.tmpdir(),'swd-linked-'));
  t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
  const outputs={};
  for(const [version,license] of [['3.1.0','ISC'],['2.1.1','BSD-3-Clause']]){
    const dir=`node_modules/parent-${version}/node_modules/d3-time`;
    fs.mkdirSync(path.join(root,dir),{recursive:true});
    fs.writeFileSync(path.join(root,dir,'package.json'),JSON.stringify({name:'d3-time',version,license}));
    fs.writeFileSync(path.join(root,dir,'LICENSE'),license+' body\n');
    outputs[version]={inputs:{[dir+'/main.js']:{bytesInOutput:20},[dir+'/other.js']:{bytesInOutput:1},
      'node_modules/unused/index.js':{bytesInOutput:0},'src/main.tsx':{bytesInOutput:42}}};
  }
  const {packages,notices}=webuiPackages(root,{outputs});
  assert.deepEqual(packages,[{name:'d3-time',version:'2.1.1'},{name:'d3-time',version:'3.1.0'}]);
  assert.equal(notices.match(/Package: d3-time/g).length,2);
  assert.match(notices,/2\.1\.1\nLicense: BSD-3-Clause\n\nBSD-3-Clause body/);
  assert.match(notices,/3\.1\.0\nLicense: ISC\n\nISC body/);
  fs.unlinkSync(path.join(root,'node_modules/parent-2.1.1/node_modules/d3-time/LICENSE'));
  assert.throws(()=>webuiPackages(root,{outputs}),/d3-time@2\.1\.1/);
});

test('npm download retries transient errors but rejects missing or mismatched sources',t=>withTemp(async work=>{
  const output=path.join(work,'pkg.tgz');
  const input={url:'https://registry.npmjs.org/example/-/example-1.0.0.tgz',output,
    integrity:'sha512-'+crypto.createHash('sha512').update('source').digest('base64')};
  const responses=[new Response('',{status:503}),new Response('source'),new Response('',{status:404}),new Response('bad')];
  const fetch=t.mock.method(globalThis,'fetch',async (_url,options)=>{
    assert.equal(options.redirect,'error');
    return responses.shift();
  });
  await downloadSource(input);
  assert.equal(fs.readFileSync(output,'utf8'),'source');
  fs.unlinkSync(output);
  await assert.rejects(downloadSource(input),/HTTP 404/);
  await assert.rejects(downloadSource(input),/checksum mismatch/);
  assert.equal(fetch.mock.callCount(),4);
  assert.equal(fs.existsSync(output),false);
}));

test('an embedded application cannot silently lose its source inventory',()=>withTemp(bundle=>{
  for(const [asset,marker] of [
    ['internal/console/assets/webui/app.js','webui/package.json'],
    ['internal/dashboard/assets/zashboard.zip','internal/dashboard/release.json'],
  ]){
    const file=path.join(bundle,'source',asset);
    fs.mkdirSync(path.dirname(file),{recursive:true});
    fs.writeFileSync(file,'embedded');
    assert.throws(()=>npmInputs(bundle),error=>error.message.includes(marker));
    fs.unlinkSync(file);
  }
}));

test('npm source inputs are exact, shared across frontends and bound to both locks',()=>withTemp(bundle=>{
  const put=(file,data)=>{
    fs.mkdirSync(path.dirname(path.join(bundle,file)),{recursive:true});
    fs.writeFileSync(path.join(bundle,file),data);
  };
  const sri=data=>'sha512-'+crypto.createHash('sha512').update(data).digest('base64');
  const first={name:'@example/pkg',version:'1.0.0',integrity:sri('one')};
  const second={...first,version:'2.0.0',integrity:sri('two')};
  const inventory=(name,packages)=>put('source/docs/licenses/'+name+'-packages.json',JSON.stringify({
    lockfileSHA256:crypto.createHash('sha256').update(name+'\n').digest('hex'),packages,
  }));
  put('source/webui/package.json','{}');
  put('source/webui/pnpm-lock.yaml','webui\r\n');
  put('source/internal/dashboard/release.json','{}');
  put('dashboard/source/pnpm-lock.yaml','zashboard\n');
  inventory('webui',[first,second]);
  inventory('zashboard',[second]);
  const inputs=npmInputs(bundle);
  assert.deepEqual([...inputs.keys()],['@example/pkg@1.0.0','@example/pkg@2.0.0']);
  const a='npm/@example/pkg/-/pkg-1.0.0.tgz',b='npm/@example/pkg/-/pkg-2.0.0.tgz';
  put(a,'one');put(b,'two');
  verifyNpmSources(bundle,inputs,new Set([a,b]));
  assert.throws(()=>verifyNpmSources(bundle,inputs,new Set([a])),/pkg@2\.0\.0/);
  assert.throws(()=>verifyNpmSources(bundle,inputs,new Set([a,b,'npm/other.tgz'])),/Unexpected/);
  put(b,'altered');
  assert.throws(()=>verifyNpmSources(bundle,inputs,new Set([a,b])),/pkg@2\.0\.0/);
  inventory('zashboard',[{...second,integrity:sri('conflict')}]);
  assert.throws(()=>npmInputs(bundle),/conflict.*pkg@2\.0\.0/i);
  for(const packages of [[],[second,second],[{...first,name:'../bad'}],[{...first,version:'x/../bad'}],[{...first,integrity:'sha512-xyz'}]]){
    inventory('zashboard',packages);
    assert.throws(()=>npmInputs(bundle),/npm/);
  }
  inventory('zashboard',[second]);
  put('dashboard/source/pnpm-lock.yaml','changed');
  assert.throws(()=>npmInputs(bundle),/zashboard.*lock/i);
}));

test('only a product check for the exact revision can replace a local WebUI build',()=>withTemp(work=>{
  const source=path.resolve(import.meta.dirname,'..');
  const previous=process.env.SWD_VERIFIED_WEBUI_REVISION, previousPath=process.env.PATH;
  try {
    process.env.PATH=work; // No pnpm or launcher in the delivery job.
    process.env.SWD_VERIFIED_WEBUI_REVISION='a'.repeat(40);
    const pkg=JSON.parse(fs.readFileSync(path.join(source,'webui/package.json')));
    assert.deepEqual(collectFrontend(source,work,'a'.repeat(40)),{packageManager:pkg.packageManager});
    assert.throws(()=>collectFrontend(source,work,'b'.repeat(40)),/pnpm/);
    delete process.env.SWD_VERIFIED_WEBUI_REVISION;
    assert.throws(()=>collectFrontend(source,work),/pnpm/);
  } finally {
    process.env.PATH=previousPath;
    if(previous===undefined)delete process.env.SWD_VERIFIED_WEBUI_REVISION;
    else process.env.SWD_VERIFIED_WEBUI_REVISION=previous;
  }
}));

test('source pnpm commands explicitly avoid project-driven version switching',()=>{
  const temp=fs.mkdtempSync(path.join(os.tmpdir(),'swd-pnpm-policy-'));
  const previousPath=process.env.PATH;
  const previousPolicy=Object.fromEntries(Object.entries(process.env).filter(([key])=>key.toLowerCase()==='pnpm_config_pm_on_fail'));
  try {
    // Simulate a normal launcher that does not add any local policy override.
    fs.writeFileSync(path.join(temp,'package.json'),JSON.stringify({packageManager:'pnpm@11.20.0'}));
    fs.writeFileSync(path.join(temp,'probe.mjs'),`import fs from 'node:fs';
if(JSON.parse(fs.readFileSync('package.json')).packageManager!=='pnpm@11.20.0'||process.env.pnpm_config_pm_on_fail!=='ignore'||process.env.COREPACK_ENABLE_PROJECT_SPEC!=='0'||process.env.COREPACK_ENABLE_NETWORK!=='0'||process.env.COREPACK_DEFAULT_TO_LATEST!=='0'||process.env.COREPACK_ENV_FILE!=='0')process.exit(42);
const args=process.argv.slice(2);console.log(args[0]==='--version'?'11.25.0':args.join(' '));\n`);
    const launcher=process.platform==='win32'?'pnpm.cmd':'pnpm';
    fs.writeFileSync(path.join(temp,launcher),process.platform==='win32'
      ? '@echo off\r\nnode "%~dp0probe.mjs" %*\r\nexit /b %ERRORLEVEL%\r\n'
      : '#!/bin/sh\nexec node "$(dirname "$0")/probe.mjs" "$@"\n', {mode:0o755});
    process.env.PATH=temp+path.delimiter+previousPath;
    process.env.PNPM_CONFIG_PM_ON_FAIL='download';
    for(const args of [['--version'],['fetch'],['install','--offline'],['run','build']]) {
      assert.equal(pnpm(args,temp).trim(),args[0]==='--version'?'11.25.0':args.join(' '));
    }
    assert.throws(()=>installDashboardDependencies(temp,{rebuildPackageManager:'pnpm@11.24.0'}),/rebuildPackageManager/);
  } finally {
    process.env.PATH=previousPath;
    for(const key of Object.keys(process.env))if(key.toLowerCase()==='pnpm_config_pm_on_fail')delete process.env[key];
    Object.assign(process.env,previousPolicy);
    const target=path.resolve(temp);
    if(path.dirname(target)!==path.resolve(os.tmpdir())||!path.basename(target).startsWith('swd-pnpm-policy-'))throw Error('Unsafe cleanup path');
    fs.rmSync(target,{recursive:true,force:true});
  }
});
