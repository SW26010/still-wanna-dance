// The shipped ZIP is an unmodified upstream release. Its full pinned source and
// locked npm inputs travel alongside SWD's corresponding source.
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import {execFileSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import {fetchSources} from './fetch-source-input.mjs';

const hash=p=>crypto.createHash('sha256').update(fs.readFileSync(p)).digest('hex');
export function dashboardRelease(source) {
  const file=path.join(source,'internal/dashboard/release.json');
  return fs.existsSync(file)?JSON.parse(fs.readFileSync(file,'utf8')):null;
}
export function checkDashboard(source) {
  const release=dashboardRelease(source);
  if(release && hash(path.join(source,'internal/dashboard/assets/zashboard.zip'))!==release.assetSHA256)throw Error('Unreviewed zashboard distribution');
  if(release) {
    const inventory=JSON.parse(fs.readFileSync(path.join(source,'docs/licenses/zashboard-packages.json')));
    const notices=fs.readFileSync(path.join(source,'docs/licenses/ZASHBOARD-NOTICES.txt'),'utf8').replaceAll('\r\n','\n');
    if(inventory.revision!==release.revision || crypto.createHash('sha256').update(notices).digest('hex')!==inventory.noticesSHA256)throw Error('Dashboard notices need review');
  }
  return release;
}
export function extractDashboardArchive(archive,unpack) {
  // Windows bsdtar can reject UTF-8 ZIP names outside the system code page.
  // .NET decodes the ZIP's Unicode flag without that lossy conversion.
  if(process.platform==='win32')execFileSync('pwsh',['-NoProfile','-File',fileURLToPath(new URL('./archive-source.ps1',import.meta.url)),'-Action','extract','-Archive',archive,'-Directory',unpack],{windowsHide:true});
  // GNU tar cannot read the pinned GitHub ZIP. Use Python's standard ZIP reader.
  else execFileSync('python3',['-I','-m','zipfile','-e',archive,unpack]);
}
// Auditing and packaging must start from the same pinned snapshot. A working
// tree with a matching version can still contain different sources or plugins.
export function prepareDashboardSource(release,work,localArchive) {
  if (!/^[a-f0-9]{40}$/.test(release.revision) || !release.sourceURL.endsWith('/zipball/'+release.revision))
    throw Error('Dashboard archive URL does not match the pinned revision');
  const archive=path.join(work,'zashboard-source.zip');
  if (localArchive) {
    if (!fs.statSync(localArchive).isFile()) throw Error('Expected a dashboard source ZIP archive');
    fs.copyFileSync(localArchive,archive,fs.constants.COPYFILE_EXCL);
    if (hash(archive)!==release.sourceSHA256) throw Error('Dashboard source archive checksum mismatch');
  } else fetchSources([{url: release.sourceURL, output: archive, sha256: release.sourceSHA256}]);
  const unpack=path.join(work,'dashboard-unpack');fs.mkdirSync(unpack);
  extractDashboardArchive(archive,unpack);
  const checkout=path.join(unpack,release.sourcePrefix);
  checkDashboardVersion(checkout,release);
  return checkout;
}
function checkDashboardVersion(checkout,release) {
  const pkg=JSON.parse(fs.readFileSync(path.join(checkout,'package.json'),'utf8'));
  if('v'+pkg.version!==release.version)throw Error('Dashboard source version mismatch');
}
export function collectDashboard(source,bundle,work) {
  const release=checkDashboard(source);if(!release)return null;
  const upstream=prepareDashboardSource(release,work);
  const checkout=path.join(bundle,'dashboard/source');fs.mkdirSync(path.dirname(checkout));
  fs.renameSync(upstream,checkout);
  return {revision:release.revision,source:'dashboard/source'};
}
export function verifyDashboardBundle(source,bundle,manifest,seen,legacy) {
  const release=checkDashboard(source);
  if (!release && !manifest) return;
  if (!release || manifest?.revision!==release.revision || manifest?.source!=='dashboard/source') throw Error('Missing dashboard source identity');
  for(const file of ['package.json','pnpm-lock.yaml','pnpm-workspace.yaml','vite.config.ts','src/main.ts','LICENSE'])if(!seen.has('dashboard/source/'+file))throw Error('Missing dashboard source: '+file);
  if (legacy) {
    if (manifest.packageManager!==release.rebuildPackageManager || manifest.store!=='dashboard/store') throw Error('Missing dashboard source identity');
    if(![...seen].some(p=>p.startsWith('dashboard/store/registry-cache/v11/metadata-full/')))throw Error('Missing dashboard offline dependency inputs');
    if(seen.has('dashboard/store/registry-cache/lockfile-verified.jsonl'))throw Error('Dashboard source contains cached policy verdicts');
  }
  checkDashboardVersion(path.join(bundle,'dashboard/source'),release);
}
