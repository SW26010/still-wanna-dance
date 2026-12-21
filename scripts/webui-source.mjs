// Pin the build tool without letting the project switch pnpm binaries.
import fs from 'node:fs';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
import {checkWebUI} from './check-webui.mjs';

export function pnpm(args,cwd,env={}) {
  const childEnv={...process.env,...env};
  // The release explicitly checks its pnpm version. Do not let an upstream
  // packageManager field silently download or switch to a different binary.
  const overridden=new Set(['pnpm_config_pm_on_fail','corepack_enable_project_spec','corepack_enable_network','corepack_default_to_latest','corepack_env_file']);
  for(const key of Object.keys(childEnv))if(overridden.has(key.toLowerCase()))delete childEnv[key];
  Object.assign(childEnv,{pnpm_config_pm_on_fail:'ignore',COREPACK_ENABLE_PROJECT_SPEC:'0',COREPACK_ENABLE_NETWORK:'0',COREPACK_DEFAULT_TO_LATEST:'0',COREPACK_ENV_FILE:'0',CI:'true',SWD_PNPM_ARGS:JSON.stringify(args)});
  const options={cwd,encoding:'utf8',windowsHide:true,maxBuffer:32*1024*1024,env:childEnv};
  // Arguments are JSON data, never interpolated into shell source.
  try {
    return process.platform==='win32'
      ? execFileSync('pwsh',['-NoProfile','-Command','$items = @($env:SWD_PNPM_ARGS | ConvertFrom-Json); & pnpm @items; exit $LASTEXITCODE'],options)
      : execFileSync('pnpm',args,options);
  } catch(error) {
    throw new Error(`pnpm ${args[0]} failed:\n${error.stdout||''}${error.stderr||''}`,{cause:error});
  }
}
const frozenInstall = ['install', '--frozen-lockfile', '--ignore-scripts', '--trust-policy', 'no-downgrade'];
function frontendManager(source, checkInstalled = true) {
  const {packageManager} = JSON.parse(fs.readFileSync(path.join(source, 'webui/package.json')));
  if (checkInstalled && packageManager !== 'pnpm@' + pnpm(['--version'], source).trim())
    throw Error('Install the exact packageManager from webui/package.json before source packaging/rebuild.');
  return packageManager;
}
export function collectFrontend(source, work, revision) {
  if (!fs.existsSync(path.join(source, 'webui'))) return null; // Minimal Go tooling fixtures.
  checkWebUI(source);
  const verified = revision && process.env.SWD_VERIFIED_WEBUI_REVISION === revision;
  const packageManager = frontendManager(source, !verified);
  if (!verified) {
    // Standalone and fast releases have no product check to reuse. Install in
    // a disposable checkout so no node_modules can enter the source archive.
    const checkout = path.join(work, 'ui');
    fs.cpSync(source, checkout, {recursive: true});
    const webui = path.join(checkout, 'webui');
    pnpm(frozenInstall, webui);
    pnpm(['check'], webui);
  }
  return {packageManager};
}

export function installDashboardDependencies(checkout, release) {
  if ('pnpm@' + pnpm(['--version'], checkout).trim() !== release.rebuildPackageManager)
    throw Error('Install dashboard release.json rebuildPackageManager');
  const exceptions = (release.trustPolicyExclude ?? []).map(id => '--trust-policy-exclude=' + id);
  pnpm([...frozenInstall, ...exceptions], checkout);
}

// Only historical bundles contain pnpm stores. Their own build.mjs checks
// their asset manifest using the matching historical check-webui.mjs.
export function rebuildLegacyFrontend(source,bundle,work) {
  if(!fs.existsSync(path.join(source,'webui')))return;
  frontendManager(source);
  const checkout=path.join(work,'webui-rebuild');
  fs.cpSync(source,checkout,{recursive:true});
  const store=path.join(work,'frontend-store');
  fs.cpSync(path.join(bundle,'frontend-store'),store,{recursive:true,filter:p=>path.relative(path.join(bundle,'frontend-store'),p).split(path.sep).join('/')!=='v11/projects'});
  pnpm(['install','--offline','--frozen-lockfile','--ignore-scripts','--store-dir',store],path.join(checkout,'webui'),{pnpm_config_cache_dir:path.join(store,'registry-cache')});
  // Regenerate in isolation and byte-compare assets/notices; never trust just a manifest.
  pnpm(['check'],path.join(checkout,'webui'));
}
