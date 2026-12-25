// SPDX-License-Identifier: GPL-3.0-only
// Complete module ZIPs preserve upstream source/generator inputs that vendor omits.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import crypto from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { pathToFileURL, fileURLToPath } from 'node:url';
import { collectFrontend, rebuildLegacyFrontend } from './webui-source.mjs';
import { checkWebUI } from './check-webui.mjs';
import { npmInputs, verifyNpmSources } from './npm-source.mjs';
import { fetchSources } from './fetch-source-input.mjs';
import { collectDashboard, verifyDashboardBundle } from './dashboard-source.mjs';
import { assetTag, identityFlags, versionTag } from './build-info.mjs';
import { runGo, mihomoPatch, patchManifest, readPatchedModule } from './go-patches.mjs';
import { matchesRepository, repository, repositoryId } from './repository.mjs';

export const desktopEntry = './cmd/still-wanna-dance-console';
export const standard = { kind: 'portable', withMihomo: false, tags: 'no_easytier' };
export const withMihomo = { kind: 'portable-with-mihomo', withMihomo: true, tags: 'no_easytier,with_mihomo' };
export const variants = [standard, withMihomo];
const productionFlags = variant => ['-tags=' + variant.tags, '-trimpath', '-mod=readonly', '-ldflags', '-s -w -H=windowsgui'];
const variantFlags = Object.fromEntries(variants.map(v => [v.kind, productionFlags(v)]));
export function desktopBuildFlags(identity, variant = standard) {
  const flags = productionFlags(variant);
  flags[flags.length - 1] += ' ' + identityFlags({ repository, ...identity });
  return flags;
}
export function run(command, args, cwd, env = {}, options = {}) {
  try {
    return execFileSync(command, args, { cwd, env: { ...process.env, ...env }, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024, windowsHide: true, ...options });
  } catch (error) {
    if (error.stdout) process.stderr.write(error.stdout);
    throw error;
  }
}
function windowsArchive(action,archive,directory) {
  return run('pwsh',['-NoProfile','-File',fileURLToPath(new URL('./archive-source.ps1',import.meta.url)),'-Action',action,'-Archive',path.resolve(archive),...(directory?['-Directory',path.resolve(directory)]:[])]);
}
export function createArchive(directory,archive) {
  if(process.platform==='win32')windowsArchive('create',archive,directory);
  else run('tar',['-czf',archive,'-C',path.dirname(directory),path.basename(directory)],undefined,{TAR_OPTIONS:''});
}
export function goEnv(extra = {}) {
  return { GOOS: 'windows', GOARCH: 'amd64', GOAMD64: 'v1', CGO_ENABLED: '0', GOFLAGS: '', GOEXPERIMENT: '', GO111MODULE: 'on', GOWORK: 'off', GOTOOLCHAIN: 'local', GOENV: 'off', ...extra };
}
export function sha256(file) {
  const hash = crypto.createHash('sha256'), buffer = Buffer.alloc(1024 * 1024);
  const fd = fs.openSync(file, 'r');
  try { let bytes; while ((bytes = fs.readSync(fd, buffer, 0, buffer.length, null))) hash.update(buffer.subarray(0, bytes)); }
  finally { fs.closeSync(fd); }
  return hash.digest('hex');
}
export const readJSON = file => JSON.parse(fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, ''));
export const writeJSON = (file, value) => fs.writeFileSync(file, JSON.stringify(value, null, 2) + '\n');

export function jsonStream(text) {
  const values = []; let start = -1, depth = 0, quoted = false, escaped = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quoted) { if (escaped) escaped = false; else if (c === '\\') escaped = true; else if (c === '"') quoted = false; continue; }
    if (c === '"') { quoted = true; continue; }
    if (c === '{') { if (depth++ === 0) start = i; }
    else if (c === '}') { if (--depth === 0) { values.push(JSON.parse(text.slice(start, i + 1))); start = -1; } }
    else if (depth === 0 && !/\s|\uFEFF/.test(c)) throw Error('Invalid Go JSON stream');
  }
  if (depth || quoted || start !== -1) throw Error('Incomplete Go JSON stream');
  return values;
}

export function safePath(root, relative) {
  if (!relative || relative.includes('\\') || relative.includes(':') || /[\x00-\x1f]/.test(relative) || path.posix.isAbsolute(relative) || relative.split('/').some(p => !p || p === '.' || p === '..')) throw Error(`Unsafe path: ${relative}`);
  const full = path.resolve(root, relative);
  if (!full.startsWith(path.resolve(root) + path.sep)) throw Error(`Path escapes root: ${relative}`);
  return full;
}
export function filesUnder(root, dir = root) {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap(e => {
    const file = path.join(dir, e.name);
    if (e.isSymbolicLink() || (!e.isFile() && !e.isDirectory())) throw Error(`Unsupported source entry: ${file}`);
    return e.isDirectory() ? filesUnder(root, file) : [path.relative(root, file).split(path.sep).join('/')];
  }).sort();
}
export function withTemp(fn) {
  const base = path.resolve(os.tmpdir());
  const dir = fs.mkdtempSync(path.join(base, 'swd-source-'));
  const cleanup = () => {
    const target = path.resolve(dir);
    if (path.dirname(target) !== base || !path.basename(target).startsWith('swd-source-')) throw Error('Refusing unsafe temporary cleanup');
    fs.rmSync(target, { recursive: true, force: true, maxRetries: 3 });
  };
  const done = value => { cleanup(); return value; };
  const failed = error => {
    try { cleanup(); }
    catch (secondary) { console.warn('Temporary cleanup also failed: ' + secondary.message); }
    throw error;
  };
  let result;
  try { result = fn(dir); } catch (error) { return failed(error); }
  return result?.then ? result.then(done, failed) : done(result);
}
export function cleanRevision(root, tag) {
  if (!versionTag.test(tag)) throw Error('Expected a version tag such as v1.2.3');
  if (run('git', ['status', '--porcelain', '--untracked-files=all'], root).trim()) throw Error('Source packaging requires a clean tracked and untracked worktree');
  const revision = run('git', ['rev-parse', 'HEAD'], root).trim();
  if (run('git', ['rev-parse', `refs/tags/${tag}^{commit}`], root).trim() !== revision) throw Error('Release tag does not point to HEAD');
  const tree = run('git', ['ls-tree', '-r', revision], root);
  if (/^(120000|160000) /m.test(tree)) throw Error('Source delivery must explicitly handle symlinks or submodules before release');
  return revision;
}
export const escapeModule = text => text.replace(/[A-Z]/g, c => '!' + c.toLowerCase());

export function supplementalInputs(policy, modules, npm) {
  const inputs = [];
  for (const mod of modules) {
    const rule = policy.generatedModules.find(r => r.module === mod.path);
    if (!rule) continue;
    if (rule.version !== mod.version) throw Error(`Generated source input review required: ${mod.path}@${mod.version}`);
    if (rule.blocked) throw Error(`Incomplete corresponding source: ${mod.path}: ${rule.blocked}`);
    inputs.push(...rule.inputs);
  }
  if (npm?.size) {
    const covered = new Set();
    const nameOf = id => id.slice(0, id.lastIndexOf('@'));
    for (const {packages, additionalInputs = [], ...primary} of policy.generatedPackages) {
      for (const id of packages) {
        if (!npm.has(id)) throw Error('Generated npm source review required: ' + id);
        if (covered.has(id)) throw Error('Duplicate npm source rule: ' + id);
        covered.add(id);
      }
      // One reviewed version may require both a generator and its separate data.
      for (const input of [primary, ...additionalInputs]) inputs.push({packages, ...input, kind: 'https'});
    }
    // An upgrade may add a version while a transitive dependency retains the old one.
    const generated = new Set([...covered].map(nameOf));
    for (const id of npm.keys()) {
      if (generated.has(nameOf(id)) && !covered.has(id)) throw Error('Generated npm source review required: ' + id);
    }
  }
  return inputs;
}

export function createSource({ root, tag, outputDir }) {
  root = path.resolve(root); outputDir = path.resolve(outputDir);
  const revision = cleanRevision(root, tag);
  const name = `still-wanna-dance-${assetTag(tag)}-corresponding-source.tar.gz`;
  const archive = path.join(outputDir, name);
  if (fs.existsSync(archive) || fs.existsSync(archive + '.sha256')) throw Error('Source output already exists');
  fs.mkdirSync(outputDir, { recursive: true });
  return withTemp(temp => {
    const bundle = path.join(temp, 'SWD-source'); fs.mkdirSync(bundle);
    const source = path.join(bundle, 'source'); fs.mkdirSync(source);
    const snapshot = path.join(temp, 'snapshot.tar');
    run('git', ['archive', '--format=tar', '--output', snapshot, revision], root);
    if(process.platform==='win32')windowsArchive('extract',snapshot,source);
    else run('tar', ['-xf', snapshot, '-C', source], root, { TAR_OPTIONS: '' });
    const panelPins = path.join(source, 'cmd/swd-vr/sdk.json');
    const panelSDKs = Object.values(readJSON(panelPins));
    const frontend = collectFrontend(source, temp, revision);
    const dashboard = collectDashboard(source, bundle, temp);
    const npm = npmInputs(bundle);
    const env = goEnv();
    const graph = jsonStream(run('go', ['list', '-mod=readonly', '-m', '-json', 'all'], source, env));
    if (graph.some(m => m.Replace)) throw Error('Replacement modules require review before source delivery');
    const selected = graph.filter(m => !m.Main).sort((a, b) => a.Path.localeCompare(b.Path));
    // One corresponding source covers the union of both production builds.
    const compiled = new Set();
    for (const variant of variants) {
      const packages = jsonStream(runGo(['list', '-tags=' + variant.tags, '-mod=readonly', '-deps', '-json', desktopEntry], source, env));
      for (const p of packages) if (p.Module && !p.Module.Main) compiled.add(p.Module.Path);
    }
    const policyFile = path.join(source, 'docs/licenses/source-inputs.json');
    const policy = compiled.size || npm.size ? readJSON(policyFile) : { generatedModules: [] };
    const extras = supplementalInputs(policy, selected.filter(m => compiled.has(m.Path)).map(m => ({ path: m.Path, version: m.Version })), npm);
    // Preserve full graph metadata, but supply ZIPs for this production build.
    // Unlinked modules can contain unrelated precompiled artifacts with their
    // own source obligations; do not redistribute them as incidental payload.
    // Explicit metadata queries fetch .mod/.info only, including lazy graph
    // entries. Download source ZIPs only for compiled modules. Work outside the
    // snapshot so queries cannot add unrelated sums to its go.sum.
    const metadata = [], downloaded = [];
    const sourceModules = selected.filter(m => compiled.has(m.Path));
    for (let i = 0; i < selected.length; i += 40) metadata.push(...jsonStream(run('go', ['list', '-m', '-json', ...selected.slice(i, i + 40).map(m => `${m.Path}@${m.Version}`)], temp, env)));
    for (let i = 0; i < sourceModules.length; i += 40) downloaded.push(...jsonStream(run('go', ['mod', 'download', '-json', ...sourceModules.slice(i, i + 40).map(m => `${m.Path}@${m.Version}`)], temp, env)));
    const modules = [];
    for (const m of selected) {
      const base = `proxy/${escapeModule(m.Path)}/@v/${escapeModule(m.Version)}`;
      const sourceIncluded = compiled.has(m.Path);
      const d = (sourceIncluded ? downloaded : metadata).find(d => d.Path === m.Path && d.Version === m.Version);
      if (!d || d.Error || !d.GoMod || sourceIncluded && (!d.Zip || !d.Info || !d.Sum || !d.GoModSum)) throw Error(`Incomplete module source: ${m.Path}@${m.Version}`);
      if (sourceIncluded && (m.Sum && m.Sum !== d.Sum || m.GoModSum && m.GoModSum !== d.GoModSum)) throw Error(`Module checksum changed: ${m.Path}`);
      if (sourceIncluded && d.Dir && filesUnder(d.Dir).some(p => /\.(wasm|syso|a|dll)$/i.test(p)) && !policy.generatedModules.some(r => r.module === m.Path && r.inputs.length)) throw Error(`Embedded binary requires original source review: ${m.Path}`);
      for (const [suffix, original] of [...(sourceIncluded ? [['.zip', d.Zip]] : []), ['.mod', d.GoMod]]) {
        const dest = safePath(bundle, base + suffix); fs.mkdirSync(path.dirname(dest), { recursive: true }); fs.copyFileSync(original, dest);
      }
      fs.writeFileSync(safePath(bundle, path.posix.dirname(base) + '/list'), m.Version + '\n');
      writeJSON(safePath(bundle, base + '.info'), { Version: m.Version, Time: d.Time ?? m.Time });
      // No source hash is invented for an unused module whose ZIP was not
      // downloaded. Every delivered metadata file still has a manifest SHA256.
      modules.push({ path: m.Path, version: m.Version, sum: sourceIncluded ? d.Sum : m.Sum ?? null, goModSum: sourceIncluded ? d.GoModSum : m.GoModSum ?? null, proxyBase: base, sourceIncluded });
    }
    const downloads = [...npm.values()].map(({file, integrity, url}) => ({url, integrity, output: safePath(bundle, file)}));
    if (extras.length) fs.mkdirSync(path.join(bundle, 'upstream'));
    for (const [i, input] of extras.entries()) {
      const dest = safePath(bundle, 'upstream/' + input.file);
      if (input.kind === 'git') {
        const checkout = path.join(temp, `upstream-${i}`);
        if (!Array.isArray(input.paths) || !input.paths.length) throw Error('Git source input needs an explicit path selection');
        for (const name of input.paths) safePath(checkout, name);
        run('git', ['clone', '--quiet', '--filter=blob:none', '--no-checkout', '--depth', '1', '--branch', input.ref, input.url, checkout], temp);
        if (run('git', ['rev-parse', 'HEAD'], checkout).trim() !== input.revision) throw Error('Upstream source tag changed');
        run('git', ['-c', 'core.autocrlf=false', 'archive', '--format=tar', `--prefix=${input.prefix}`, '--output', dest, input.revision, '--', ...input.paths], checkout);
        if (sha256(dest) !== input.sha256) throw Error('Upstream source hash mismatch: ' + input.file);
      } else if (input.kind === 'https') downloads.push({url: input.url, output: dest, sha256: input.sha256});
      else throw Error('Unsupported source input');
    }
    for (const { file, url, sha256: digest } of panelSDKs) {
      const output = safePath(bundle, 'native/' + file);
      const cached = safePath(process.env.SWD_PANEL_SDK_DIR || path.join(root, 'artifacts/steamvr-deps'), file);
      if (fs.existsSync(cached)) {
        fs.mkdirSync(path.dirname(output), { recursive: true });
        fs.copyFileSync(cached, output);
        if (sha256(output) !== digest) throw Error('SteamVR SDK checksum mismatch: ' + file);
      } else if (process.env.SWD_PANEL_SDK_DIR) {
        throw Error('Missing offline SteamVR SDK: ' + file);
      } else downloads.push({ url, sha256: digest, output });
    }
    fetchSources(downloads);
    // Downloading must not silently revise the checked-in build inputs.
    const currentMod = run('git', ['show', `${revision}:go.mod`], root);
    const currentSum = run('git', ['show', `${revision}:go.sum`], root);
    if (fs.readFileSync(path.join(source, 'go.mod'), 'utf8') !== currentMod || fs.readFileSync(path.join(source, 'go.sum'), 'utf8') !== currentSum) throw Error('Module download changed source go.mod/go.sum');
    const toolchain = run('go', ['env', 'GOVERSION'], source, env).trim();
    fs.writeFileSync(path.join(bundle, 'BUILD.txt'), `SWD ${tag}
Commit: ${revision}
License: GPL-3.0-only for new SWD contributions. See source/LICENSING.md.

Install ${toolchain}, Node.js (see source/.node-version), and PowerShell 7.3+ on
Windows or tar on other systems. Run from this directory:
  node source/scripts/release-source.mjs rebuild --bundle . --output ../SWD-rebuilt.exe
  node source/scripts/release-source.mjs rebuild --bundle . --variant portable-with-mihomo --output ../SWD-with-mihomo.exe

Each command checks the delivered files and embedded assets, then builds
from source/ with fresh Go caches and only the included proxy/ modules.
No pnpm install or network is required for these Go builds. The output
identifies itself as a rebuild. Binary identity is not guaranteed.

To change the UI, work in a copy of source/. Use the pnpm version recorded
in webui/package.json and network access for development tools:
  pnpm --dir webui install --frozen-lockfile --ignore-scripts --trust-policy no-downgrade
  pnpm --dir webui build
  node scripts/build-desktop.mjs bin/SWD.exe local
See docs/development.md and docs/corresponding-source.md in that copy.
npm/ contains original registry tarballs, including sources in source maps.
See docs/licenses/{webui,zashboard}-packages.json for exact versions.
upstream/ contains supplemental originals and generators identified by
docs/licenses/source-inputs.json. See patches/README.md for Go patches.
For Fluent theme changes and the published TypeScript in the npm source maps,
see source/docs/corresponding-source.md. The upstream design JSON was unavailable.
Only the Mihomo edition embeds the unmodified zashboard no-fonts ZIP.
dashboard/source/ contains the pinned upstream source and build scripts.
Build the SteamVR panel offline on Windows x64 with MSVC, Windows SDK, CMake 3.24+ and Ninja:
  node source/scripts/release-source.mjs rebuild-panel --bundle . --output ../panel-staging
The native/ SDK archives are pinned in source/cmd/swd-vr/sdk.json.
The project archive omits historical experiments/ and docs/evidence/.
`);
    const manifest = { schemaVersion: 4, tag, revision, repository, repositoryId, target: 'windows/amd64', toolchain, entry: desktopEntry, productionFlags: variantFlags, modules, goPatches: patchManifest(source, modules), supplementalInputs: extras, frontend, dashboard,
      files: filesUnder(bundle).map(p => ({ path: p, bytes: fs.statSync(safePath(bundle, p)).size, sha256: sha256(safePath(bundle, p)) })) };
    writeJSON(path.join(bundle, 'source-manifest.json'), manifest);
    verifyBundle(bundle);
    if (cleanRevision(root, tag) !== revision) throw Error('Source changed during packaging');
    const partial = path.join(temp, name);
    createArchive(bundle,partial);
    fs.copyFileSync(partial, archive, fs.constants.COPYFILE_EXCL);
    const hash = sha256(archive); fs.writeFileSync(archive + '.sha256', `${hash}  ${name}\n`);
    return { archive, sha256: hash, manifest };
  });
}

export function verifyBundle(bundle) {
  const m = readJSON(path.join(bundle, 'source-manifest.json'));
  // Historical bundles predate strict SemVer. New builds pass cleanRevision first.
  const legacyTag = /^v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/;
  const flags = m.schemaVersion === 1 ? productionFlags(standard) : variantFlags;
  if (![1, 2, 3, 4].includes(m.schemaVersion) || !/^[a-f0-9]{40}$/.test(m.revision) || !(versionTag.test(m.tag) || m.schemaVersion < 3 && legacyTag.test(m.tag)) || !/^go\d+\.\d+/.test(m.toolchain) || !matchesRepository(m) || m.entry !== desktopEntry || m.target !== 'windows/amd64' || JSON.stringify(m.productionFlags) !== JSON.stringify(flags)) throw Error('Invalid corresponding-source identity');
  const seen = new Set();
  for (const f of m.files) {
    const full = safePath(bundle, f.path);
    if (seen.has(f.path) || !fs.lstatSync(full).isFile() || fs.statSync(full).size !== f.bytes || sha256(full) !== f.sha256) throw Error(`Source hash or entry mismatch: ${f.path}`);
    seen.add(f.path);
  }
  for (const name of ['go.mod', 'go.sum', 'LICENSE', 'LICENSE-MIT', 'LICENSING.md', 'THIRD-PARTY-NOTICES.txt', 'scripts/build-desktop.ps1', 'scripts/build-desktop.mjs', 'scripts/build-info.mjs', 'scripts/release-source.mjs']) if (!seen.has('source/' + name)) throw Error(`Missing source input: ${name}`);
  // Earlier published source bundles predate repository dependency patches.
  if (m.goPatches !== undefined || seen.has('source/scripts/go-patches.mjs')) {
    if (!seen.has('source/scripts/go-patches.mjs') || JSON.stringify(m.goPatches) !== JSON.stringify(patchManifest(path.join(bundle, 'source'), m.modules))) throw Error('Go patch identity differs from delivered source');
    if (m.goPatches.length && (!seen.has('source/' + mihomoPatch.replacement) || !seen.has('source/patches/README.md'))) throw Error('Missing reviewed Go patch source');
  }
  if (!seen.has('BUILD.txt')) throw Error('Missing build instructions');
  const source = path.join(bundle, 'source');
  if (m.schemaVersion >= 4) {
    if (!seen.has('source/internal/branding/logo.ico')) throw Error('Missing SteamVR panel icon');
    const pins = readJSON(path.join(source, 'cmd/swd-vr/sdk.json'));
    for (const component of ['openvr', 'webview2', 'loader']) {
      const { file, sha256: digest } = pins[component];
      if (!m.files.some(f => f.path === 'native/' + file && f.sha256 === digest)) throw Error('Missing or altered SteamVR SDK: ' + file);
    }
    for (const file of ['build.cmd','panel.cpp','panel.rc','panel.js','overlay.h','CMakeLists.txt','portable-files.json']) {
      if (!seen.has('source/cmd/swd-vr/' + file)) throw Error('Missing SteamVR panel source: ' + file);
    }
  }
  const legacy = m.schemaVersion < 3;
  if (!legacy) {
    for (const name of ['scripts/repository.mjs', 'internal/buildinfo/repository.go', 'internal/buildinfo/repository.json']) {
      if (!seen.has('source/' + name)) throw Error('Missing source input: ' + name);
    }
    if (readJSON(path.join(source, 'internal/buildinfo/repository.json')).id !== m.repositoryId) throw Error('Source repository ID mismatch');
  }
  if (seen.has('source/webui/package.json') || m.frontend) {
    const pkg = readJSON(path.join(source, 'webui/package.json'));
    if (m.frontend?.packageManager !== pkg.packageManager) throw Error('Missing frontend package manager');
    for (const name of ['build-manifest.json', 'pnpm-lock.yaml', 'build.mjs', 'src/main.tsx'])
      if (!seen.has('source/webui/' + name)) throw Error('Missing frontend build input: ' + name);
    if (legacy) {
      if (m.frontend.store !== 'frontend-store' || ![...seen].some(p => p.startsWith('frontend-store/'))) throw Error('Missing locked frontend source store');
      if (![...seen].some(p => p.startsWith('frontend-store/registry-cache/v11/metadata-full/'))) throw Error('Missing frontend registry metadata for offline policy verification');
      if (seen.has('frontend-store/registry-cache/lockfile-verified.jsonl')) throw Error('Frontend source must not include cached policy verdicts');
    } else checkWebUI(source);
  }
  verifyDashboardBundle(source, bundle, m.dashboard, seen, legacy);
  const npm = legacy ? null : npmInputs(bundle);
  if (!legacy) {
    for (const script of ['check-webui.mjs', 'dashboard-source.mjs', 'webui-source.mjs', 'npm-source.mjs', 'fetch-source-input.mjs', 'go-patches.mjs', 'archive-source.ps1'])
      if (!seen.has('source/scripts/' + script)) throw Error('Missing source script: ' + script);
    if (m.dashboard?.store || m.frontend?.store || [...seen].some(p => /^(frontend-store|dashboard\/store)\//.test(p))) throw Error('Unexpected pnpm store in source');
    verifyNpmSources(bundle, npm, seen);
  }
  const modules = new Set();
  for (const mod of m.modules) {
    const id = `${mod.path}@${mod.version}`;
    const base = `proxy/${escapeModule(mod.path)}/@v/${escapeModule(mod.version)}`;
    if (modules.has(id) || mod.proxyBase !== base || [mod.sum, mod.goModSum].some(s => s !== null && !/^h1:/.test(s)) || mod.sourceIncluded && (!mod.sum || !mod.goModSum)) throw Error(`Invalid module identity: ${id}`);
    modules.add(id);
    if (typeof mod.sourceIncluded !== 'boolean') throw Error(`Missing module source scope: ${id}`);
    if (!mod.sourceIncluded && seen.has(base + '.zip')) throw Error(`Unexpected uncompiled module ZIP: ${id}`);
    for (const suffix of [...(mod.sourceIncluded ? ['.zip'] : []), '.mod', '.info']) if (!seen.has(base + suffix)) throw Error(`Missing complete module source: ${id}${suffix}`);
  }
  const compiled = m.modules.filter(mod => mod.sourceIncluded);
  const policy = compiled.length || npm?.size ? readJSON(path.join(bundle, 'source/docs/licenses/source-inputs.json')) : { generatedModules: [] };
  const extras = supplementalInputs(policy, compiled, npm);
  if (JSON.stringify(extras) !== JSON.stringify(m.supplementalInputs)) throw Error('Supplemental source inventory mismatch');
  for (const input of extras) if (!seen.has('upstream/' + input.file) || sha256(safePath(bundle, 'upstream/' + input.file)) !== input.sha256) throw Error(`Missing original source input: ${input.file}`);
  const actual = filesUnder(bundle).filter(p => p !== 'source-manifest.json');
  if (actual.length !== seen.size || actual.some(p => !seen.has(p))) throw Error('Unexpected unmanifested source input');
  return m;
}

export function extractSource(archive, dest) {
  extractArchive(archive, dest, 'SWD-source');
  const bundle = path.join(dest, 'SWD-source'); verifyBundle(bundle); return bundle;
}

export function extractArchive(archive, dest, prefix) {
  // Reject traversal, links and non-regular entries before extraction. Windows
  // reads Unicode names as structured data, avoiding code-page conversions.
  const entries=process.platform==='win32'?JSON.parse(windowsArchive('list',archive)):null;
  const names = entries?entries.map(entry=>entry.name):run('tar', ['-tf', path.resolve(archive)], undefined, { TAR_OPTIONS: '' }).trim().split(/\r?\n/);
  const modes = entries?entries.map(entry=>entry.type==='Directory'?'d':['RegularFile','V7RegularFile'].includes(entry.type)?'-':'!'):run('tar', ['-tvf', path.resolve(archive)], undefined, { TAR_OPTIONS: '' }).trim().split(/\r?\n/);
  const seen = new Set();
  for (const name of names) {
    const p = name.replace(/\/$/, ''); safePath(dest, p);
    if (!(p === prefix || p.startsWith(prefix + '/')) || seen.has(p)) throw Error('Unexpected archive entry');
    seen.add(p);
  }
  if (modes.length !== names.length || modes.some(line => !/^[-d]/.test(line))) throw Error('Source archive contains links or special entries');
  if (fs.existsSync(dest)) throw Error('Extraction destination must be new');
  fs.mkdirSync(dest, { recursive: true });
  if(process.platform==='win32')windowsArchive('extract',archive,dest);
  else run('tar', ['-xf', path.resolve(archive), '-C', dest], undefined, { TAR_OPTIONS: '' });
}

export function executableInfo(executable) {
  const text = run('go', ['version', '-m', path.resolve(executable)]);
  const modules = []; const settings = {};
  let entry, toolchain;
  for (const [i, line] of text.split(/\r?\n/).entries()) {
    if (i === 0) toolchain = line.slice(line.lastIndexOf(': ') + 2);
    const fields = line.trim().split('\t');
    if (fields[0] === '=>') readPatchedModule(modules.at(-1), fields);
    if (fields[0] === 'path') entry = fields[1];
    if (fields[0] === 'dep') modules.push({ path: fields[1], version: fields[2], sum: fields[3] ?? null });
    if (fields[0] === 'build') { const kv = fields.slice(1).join(' '); const at = kv.indexOf('='); settings[kv.slice(0, at)] = kv.slice(at + 1); }
  }
  return { entry, toolchain, modules, settings };
}
export function checkExecutable(info, manifest, requireRevision = true, variant = standard) {
  if (info.entry !== 'still-wanna-dance/' + desktopEntry.slice(2) || info.toolchain !== manifest.toolchain || info.settings.GOOS !== 'windows' || info.settings.GOARCH !== 'amd64' || info.settings.GOAMD64 !== 'v1' || info.settings.CGO_ENABLED !== '0' || info.settings['-trimpath'] !== 'true' || info.settings['-tags'] !== variant.tags) throw Error('Binary target/toolchain/entry differs from source');
  if (manifest.schemaVersion >= 2 && info.modules.some(m => m.path === mihomoPatch.module) !== variant.withMihomo) throw Error('Mihomo dependency does not match the selected variant');
  if (info.modules.some(m => m.path === 'github.com/easytier/easytier/easytier-go')) throw Error('EasyTier must be excluded from the desktop build');
  if (requireRevision && (info.settings['vcs.revision'] !== manifest.revision || info.settings['vcs.modified'] !== 'false')) throw Error('Binary revision is missing, dirty or differs from source');
  for (const mod of info.modules) {
    const patch = manifest.goPatches?.find(p => p.module === mod.path);
    if (mod.patchSHA256 !== patch?.sha256 || !manifest.modules.some(m => m.path === mod.path && m.version === mod.version && m.sum === (patch ? patch.originalSum : mod.sum) && m.sourceIncluded)) throw Error(`Binary dependency differs from source: ${mod.path}`);
  }
}

export function rebuild({ bundle, output, variant = standard }) {
  return rebuildVariants(bundle, [{ variant, output }])[0];
}

// A new module cache always exercises the delivered proxy. Only v3 packaging
// may reuse its own temporary Go compilation cache. Standalone checks start cold.
export function rebuildVariants(bundle, builds, buildCache) {
  bundle = path.resolve(bundle);
  const manifest = verifyBundle(bundle);
  const outputs = new Set();
  for (const { variant, output } of builds) {
    const file = path.resolve(output);
    if (!variants.includes(variant) || (manifest.schemaVersion === 1 && variant.withMihomo)) throw Error('Variant unavailable in this source bundle');
    if (outputs.has(file) || fs.existsSync(file)) throw Error('Rebuild output already exists');
    if (file.startsWith(bundle + path.sep)) throw Error('Rebuild output must be outside the source bundle');
    outputs.add(file);
    fs.mkdirSync(path.dirname(file), { recursive: true });
  }
  return withTemp(temp => {
    const env = goEnv({ GOPROXY: pathToFileURL(path.join(bundle, 'proxy')).href, GOSUMDB: 'off', GONOPROXY: 'none', GONOSUMDB: 'none', GOPRIVATE: '', GOMODCACHE: path.join(temp, 'modules'), GOCACHE: manifest.schemaVersion >= 3 && buildCache ? buildCache : path.join(temp, 'build') });
    const source = path.join(bundle, 'source');
    if (manifest.schemaVersion < 3) rebuildLegacyFrontend(source, bundle, temp);
    if (run('go', ['env', 'GOVERSION'], source, env).trim() !== manifest.toolchain) throw Error(`Install recorded toolchain ${manifest.toolchain} for independent verification`);
    const rebuilt = builds.map(({ variant, output }) => {
      const args = ['build', ...desktopBuildFlags({ kind: 'rebuild', version: manifest.tag, revision: manifest.revision, repository: manifest.repository }, variant), '-buildvcs=false', '-o', path.resolve(output), desktopEntry];
      if (manifest.goPatches !== undefined) runGo(args, source, env);
      else run('go', args, source, env); // Preserve the inputs of earlier releases.
      const info = executableInfo(output);
      checkExecutable(info, manifest, false, variant);
      return { manifest, info, executableSHA256: sha256(output) };
    });
    verifyBundle(bundle); // readonly build must not revise supplied inputs
    return rebuilt;
  });
}

// Use a separate native build tree so SDK extraction never changes the source bundle.
export function buildPanel(source, sdkDir, stage, buildDir) {
  if (process.platform !== 'win32') throw Error('SteamVR panel builds require Windows x64 with MSVC');
  run('pwsh', ['-NoProfile', '-Command', '& ./cmd/swd-vr/build.cmd $env:SWD_PANEL_STAGE; exit $LASTEXITCODE'], source, {
    SWD_PANEL_SDK_DIR: path.resolve(sdkDir), SWD_PANEL_STAGE: path.resolve(stage), SWD_PANEL_BUILD_DIR: path.resolve(buildDir),
  });
  const expected = readJSON(path.join(source, 'cmd/swd-vr/portable-files.json')).sort();
  if (JSON.stringify(filesUnder(stage)) !== JSON.stringify(expected)) throw Error('Unexpected SteamVR panel installation layout');
  return sha256(path.join(stage, 'runtime/steamvr/SWD-VR.exe'));
}

function args(values) {
  const out = {}; for (let i = 0; i < values.length; i += 2) { if (!values[i]?.startsWith('--') || !values[i + 1]) throw Error('Expected --name value pairs'); out[values[i].slice(2)] = values[i + 1]; } return out;
}
if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const [command, ...rest] = process.argv.slice(2); const a = args(rest);
    if (command === 'create') { const r = createSource({ root: a.root ?? '.', tag: a.tag, outputDir: a.output ?? 'artifacts' }); console.log(JSON.stringify({ archive: r.archive, sha256: r.sha256 })); }
    else if (command === 'rebuild-panel') {
      const bundle = path.resolve(a.bundle), output = path.resolve(a.output);
      if (output === bundle || output.startsWith(bundle + path.sep) || fs.existsSync(output)) throw Error('Select a new staging directory outside the source bundle');
      if (verifyBundle(bundle).schemaVersion < 4) throw Error('This source bundle predates the SteamVR panel');
      withTemp(temp => console.log(buildPanel(path.join(bundle, 'source'), path.join(bundle, 'native'), output, temp)));
    }
    else if (command === 'rebuild') {
      const variant = variants.find(v => v.kind === (a.variant ?? standard.kind));
      if (!variant) throw Error('Unknown desktop variant');
      const r = rebuild({ bundle: a.bundle, output: a.output, variant });
      console.log(JSON.stringify({ revision: r.manifest.revision, variant: variant.kind, executableSHA256: r.executableSHA256 }));
    }
    else throw Error('Use create --tag vX.Y.Z [--root .] [--output artifacts], rebuild --bundle DIR --output EXE [--variant portable|portable-with-mihomo], or rebuild-panel --bundle DIR --output STAGING');
  } catch (e) { console.error(e.message); process.exitCode = 1; }
}
