// Dependency-free freshness check for builds using the committed browser bundle.
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { fileURLToPath } from 'node:url';
import {checkDashboard} from './dashboard-source.mjs';

export const webuiOutputs = ['internal/console/assets/webui/app.js', 'internal/console/assets/webui/app.css', 'internal/console/assets/webui/software-license.txt','internal/console/assets/webui/third-party-notices.txt','internal/console/assets/webui/webui-notices.txt','docs/licenses/WEBUI-NOTICES.txt','docs/licenses/webui-packages.json','internal/console/assets/webui/zashboard-notices.txt'];

// Each year owns a standalone entry point. No annual source directory is also
// a valid build, and the main application never imports a report.
export function annualEntries(root) {
  const dir = path.join(root, 'webui/src/annual');
  if (!fs.existsSync(dir)) return {};
  return Object.fromEntries(fs.readdirSync(dir, {withFileTypes:true})
    .filter(e => e.isDirectory() && /^\d{4}$/.test(e.name))
    .map(({name}) => ['annual-' + name, 'src/annual/' + name + '/main.tsx']));
}

export function webuiManifest(root) {
  const walk = dir => fs.readdirSync(path.join(root, dir), {withFileTypes:true}).flatMap(e => {
    const name = dir + '/' + e.name;
    if (e.isSymbolicLink()) throw Error('Unexpected Web UI symlink: ' + name);
    return e.isDirectory() ? walk(name) : [name];
  });
  const covers = walk('internal/console/assets/webui/category-covers');
  // Runtime artwork has a total budget; lossless editing masters stay outside the executable.
  if (covers.reduce((bytes, name) => bytes + fs.statSync(path.join(root, name)).size, 0) > 1024 * 1024) {
    throw Error('Category cover assets exceed the 1 MiB runtime budget');
  }
  const inputs = [...walk('webui/src'), ...covers, 'LICENSE','THIRD-PARTY-NOTICES.txt','docs/licenses/ZASHBOARD-NOTICES.txt','docs/research/cache-priority/study-data.json','docs/research/category-cover-assets-20261112.json','webui/build.mjs','webui/package-inputs.mjs','docs/licenses/zashboard-packages.json', 'webui/package.json', 'webui/pnpm-lock.yaml', 'webui/pnpm-workspace.yaml', 'webui/tsconfig.json', 'docs/licenses/fluentui-system-icons-LICENSE', 'scripts/check-webui.mjs','scripts/prepare-category-covers.py'];
  // Match Git LF text on Windows and hash image bytes without decoding them.
  const hashes = names => Object.fromEntries(names.sort().map(name => [name, crypto.createHash('sha256').update(name.endsWith('.webp')?fs.readFileSync(path.join(root,name)):fs.readFileSync(path.join(root,name),'utf8').replaceAll('\r\n','\n')).digest('hex')]));
  const assets = 'internal/console/assets/webui/';
  const reports = Object.keys(annualEntries(root)).flatMap(entry => [entry + '.js', entry + '.css']);
  for (const file of fs.readdirSync(path.join(root, assets))) {
    if (/^annual-\d{4}\.(js|css)$/.test(file) && !reports.includes(file)) {
      throw Error('Remove obsolete annual report asset: ' + assets + file);
    }
  }
  return {schemaVersion:1, inputs:hashes(inputs), outputs:hashes([...webuiOutputs, ...reports.map(file => assets + file)])};
}
export function checkWebUI(root) {
  checkDashboard(root);
  const expected=JSON.parse(fs.readFileSync(path.join(root,'webui/build-manifest.json'),'utf8'));
  if (JSON.stringify(expected)!==JSON.stringify(webuiManifest(root))) throw Error('Stale embedded Web UI. Run pnpm --dir webui build and commit its assets, notices and manifest.');
}
if (process.argv[1] && path.resolve(process.argv[1])===fileURLToPath(import.meta.url)) {
  try {checkWebUI(path.resolve(path.dirname(fileURLToPath(import.meta.url)),'..'));console.log('Embedded Web UI inputs and outputs verified.');}
  catch(e){console.error(e.message);process.exitCode=1;}
}
