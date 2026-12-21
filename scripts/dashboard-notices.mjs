// Run against the pinned source when updating the embedded dashboard. Rebuilds only
// the audit checkout; the shipped upstream ZIP is never rewritten.
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import {fileURLToPath} from 'node:url';
import {dashboardRelease,prepareDashboardSource} from './dashboard-source.mjs';
import {run,withTemp} from './release-source.mjs';
import {installDashboardDependencies} from './webui-source.mjs';
import {lockedPackages} from '../webui/package-inputs.mjs';
const root=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'..');

if (process.argv.length>3) throw Error('Usage: node scripts/dashboard-notices.mjs [source.zip]');
const release=dashboardRelease(root);
withTemp(work=>{
  const checkout=prepareDashboardSource(release,work,process.argv[2]);
  installDashboardDependencies(checkout, release);
  // Vite loads native modules which Windows locks until the process exits.
  const modules=path.join(work,'modules.json');
  run(process.execPath, [path.join(root,'scripts/dashboard-modules.mjs'),modules], checkout,
    {FONT:'none',GIT_DIR:path.join(checkout,'no-swd-git')}, {stdio:'inherit'});
  const ids=JSON.parse(fs.readFileSync(modules,'utf8'));
  const packages=new Map();
  function add(dir) {
    while(dir!==path.dirname(dir)) {
      const file=path.join(dir,'package.json');
      if(fs.existsSync(file)) {const pkg=JSON.parse(fs.readFileSync(file));if(pkg.name&&pkg.version){packages.set(pkg.name+'@'+pkg.version,{dir,pkg});return;}}
      dir=path.dirname(dir);
    }
  }
  for(const id of ids)if(id.includes('node_modules/'))add(path.dirname(id.replace(/^\0/,'')));
  // Worker/PWA and generated CSS helpers can be emitted by separate builds.
  // Conservatively include their installed packages, even if a helper is unused.
  const store=path.join(checkout,'node_modules/.pnpm');
  for(const entry of fs.readdirSync(store)) {
    const nm=path.join(store,entry,'node_modules');if(!fs.existsSync(nm))continue;
    for(const name of fs.readdirSync(nm))if(name.startsWith('workbox-')||['mmdb-lib','vite','tailwindcss','daisyui'].includes(name)){
      const dir=path.join(nm,name);if(!fs.lstatSync(dir).isSymbolicLink())add(dir);
    }
  }
  const walk=dir=>fs.readdirSync(dir,{withFileTypes:true}).flatMap(e=>{
    if(e.isSymbolicLink()||e.name==='node_modules')return [];
    const file=path.join(dir,e.name);return e.isDirectory()?walk(file):[file];
  });
  const hash=b=>crypto.createHash('sha256').update(b).digest('hex');
  const text=file=>fs.readFileSync(file,'utf8').replaceAll('\r\n','\n').trim();
  let notices=`zashboard ${release.version} — unmodified dist-no-fonts distribution\nSource revision: ${release.revision}\nSource: ${release.sourceURL}\n\nThe no-fonts build still includes flag fonts. Assets keep their own licenses.\nDOMPurify is used under its Apache-2.0 option.\nPackage inventory covers source-build chunks and conservatively includes worker/PWA/CSS helpers.\nIt is not a claim that every listed package is in every loaded page.\n\n`;
  notices+=text(path.join(checkout,'LICENSE'))+'\n\n'+text(path.join(checkout,'public/THIRD_PARTY_NOTICES.md'))+'\n';
  const inventory=[];
  for(const [id,{dir,pkg}] of [...packages].sort(([a],[b])=>a.localeCompare(b,'en'))) {
    const files=walk(dir).filter(f=>/^(licen[cs]e|copying|notice|copyright)([._-]|$)/i.test(path.basename(f))||/\.LICENSE\.txt$/i.test(f)).sort();
    if(!files.length)throw Error('Missing bundled license: '+id);
    const licenseFiles=[];notices+=`\n----------------------------------------\nPackage: ${id}\nLicense: ${pkg.license}\n`;
    for(const file of files){const relative=path.relative(dir,file).split(path.sep).join('/');notices+=`\nSource: ${relative}\n\n${text(file)}\n`;licenseFiles.push({path:relative,sha256:hash(fs.readFileSync(file))});}
    inventory.push({name:pkg.name,version:pkg.version,license:pkg.license,licenseFiles});
  }
  for(const file of walk(path.join(root,'docs/licenses/zashboard')).filter(f=>/\.(txt|md)$/.test(f)&&!f.endsWith('dependency-trust.md')).sort())notices+='\n----------------------------------------\nSupplement: '+path.basename(file)+'\n\n'+text(file)+'\n';
  const locked=lockedPackages(checkout,inventory);
  fs.writeFileSync(path.join(root,'docs/licenses/ZASHBOARD-NOTICES.txt'),notices);
  fs.writeFileSync(path.join(root,'docs/licenses/zashboard-packages.json'),JSON.stringify({revision:release.revision,noticesSHA256:hash(notices),...locked},null,2)+'\n');
  console.log(`Reviewed dashboard notice inputs: ${packages.size} packages.`);
});
