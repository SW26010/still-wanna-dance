import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { pathToFileURL } from 'node:url';
import { withTemp, run, jsonStream, safePath, cleanRevision, createSource, extractSource, verifyBundle, readJSON, writeJSON, rebuild, checkExecutable, supplementalInputs, desktopBuildFlags, goEnv, filesUnder, sha256, withMihomo } from './release-source.mjs';
import { checkBuildMetadata } from './build-info.mjs';
import { repositoryId } from './repository.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
test('temporary cleanup errors retain the original build diagnostic', async t => {
  const cleanup = fs.rmSync;
  const dirs = [];
  t.after(()=>{for(const dir of dirs)cleanup(dir,{recursive:true,force:true});});
  t.mock.method(fs,'rmSync',dir=>{
    if (dirs.includes(dir)) throw Error('fixture cleanup failed');
    throw Error('unexpected cleanup target');
  });
  const fail=dir=>{dirs.push(dir);throw Error('fixture build failed');};
  assert.throws(()=>withTemp(fail),/fixture build failed/);
  await assert.rejects(withTemp(async dir=>fail(dir)),/fixture build failed/);
});

test('release commands retain failing stdout diagnostics', () => {
  const module = pathToFileURL(path.join(here, 'release-source.mjs')).href;
  const command = 'console.log("failure diagnostic on stdout"); process.exit(7)';
  for (const options of ['{}', "{ stdio: 'inherit' }"]) {
    const script = `import { run } from ${JSON.stringify(module)}; run(process.execPath, ['-e', ${JSON.stringify(command)}], undefined, {}, ${options});`;
    const child = spawnSync(process.execPath, ['--input-type=module', '-e', script], { encoding: 'utf8', windowsHide: true });
    assert.notEqual(child.status, 0);
    assert.match(child.stdout + child.stderr, /failure diagnostic on stdout/);
  }
});

function fixture(temp) {
  const root = path.join(temp, 'repo'); fs.mkdirSync(root);
  for (const [name, text] of Object.entries({ 'go.mod': 'module still-wanna-dance\n\ngo 1.25.0\n', 'go.sum': '', LICENSE: 'fixture GPL', 'LICENSE-MIT': 'fixture MIT', 'LICENSING.md': 'fixture policy', 'THIRD-PARTY-NOTICES.txt': 'fixture notices', 'scripts/build-desktop.ps1': '# fixture', 'cmd/still-wanna-dance-console/main.go': 'package main\nfunc main() {}\n', 'docs/evidence/old.json': '{}', 'experiments/probe.go': 'historical probe', 'docs/research/chart.json': '[1,2,3]', 'scripts/render-chart.py': '# source for an embedded chart' })) {
    const dest = path.join(root, name); fs.mkdirSync(path.dirname(dest), { recursive: true }); fs.writeFileSync(dest, text);
  }
  fs.copyFileSync(path.join(here, 'release-source.mjs'), path.join(root, 'scripts/release-source.mjs'));
  for(const name of ['webui-source.mjs','dashboard-source.mjs','fetch-source-input.mjs','npm-source.mjs','check-webui.mjs','build-info.mjs','repository.mjs','build-desktop.mjs','go-patches.mjs','archive-source.ps1'])fs.copyFileSync(path.join(here,name),path.join(root,'scripts',name));
  fs.mkdirSync(path.join(root, 'internal/buildinfo'), {recursive:true});
  for (const file of ['buildinfo.go', 'standard.go', 'mihomo.go', 'repository.go', 'repository.json']) fs.copyFileSync(path.join(here, '../internal/buildinfo', file), path.join(root, 'internal/buildinfo', file));
  fs.writeFileSync(path.join(root, 'cmd/still-wanna-dance-console/main.go'), 'package main\nimport ("encoding/json"; "os"; "still-wanna-dance/internal/buildinfo")\nfunc main() { json.NewEncoder(os.Stdout).Encode(buildinfo.Current()) }\n');
  fs.mkdirSync(path.join(root, 'internal/branding'), { recursive: true });
  fs.copyFileSync(path.join(here, '../internal/branding/logo.ico'), path.join(root, 'internal/branding/logo.ico'));
  const panel = path.join(root, 'cmd/swd-vr');
  fs.cpSync(path.join(here, '../cmd/swd-vr'), panel, { recursive: true });
  const pins = readJSON(path.join(panel, 'sdk.json'));
  const cache = path.join(root, 'artifacts/steamvr-deps');
  fs.mkdirSync(cache, { recursive: true });
  fs.writeFileSync(path.join(root, '.gitignore'), '/artifacts/\n');
  for (const sdk of Object.values(pins)) {
    const file = path.join(cache, sdk.file);
    fs.writeFileSync(file, 'fixture ' + sdk.file);
    sdk.sha256 = sha256(file);
  }
  writeJSON(path.join(panel, 'sdk.json'), pins);
  fs.copyFileSync(path.join(here, '../.gitattributes'), path.join(root, '.gitattributes'));
  run('git', ['init', '--quiet'], root);
  run('git', ['config', 'core.autocrlf', 'false'], root);
  run('git', ['add', '.'], root);
  run('git', ['-c', 'user.name=SWD test', '-c', 'user.email=test@example.invalid', 'commit', '--quiet', '-m', 'fixture'], root);
  run('git', ['tag', 'v0.0.0-test'], root);
  return root;
}

test('Go JSON stream handles nested and escaped strings and rejects incomplete input', () => {
  assert.deepEqual(jsonStream('{"a":{"b":"}\\\""}}\n{"c":1}'), [{ a: { b: '}"' } }, { c: 1 }]);
  for (const value of ['x{}', '{', '{"a":"', '}']) assert.throws(() => jsonStream(value));
});

test('source paths cannot escape or target Windows alternate streams', () => {
  for (const name of ['../x', '/x', 'a/../../b', 'C:/x', 'a:b', 'a\\b', './a', 'a//b', 'a\nx']) assert.throws(() => safePath(here, name));
  assert.equal(safePath(here, 'a/b'), path.join(here, 'a/b'));
});

test('formal source requires clean worktree and tag at HEAD', () => withTemp(temp => {
  const root = fixture(temp);
  assert.match(cleanRevision(root, 'v0.0.0-test'), /^[a-f0-9]{40}$/);
  assert.throws(() => cleanRevision(root, 'dev'), /version tag/);
  run('git', ['tag', 'v1.02.3'], root);
  const outputDir = path.join(temp, 'out');
  assert.throws(() => createSource({ root, tag: 'v1.02.3', outputDir }), /version tag/);
  assert.equal(fs.existsSync(outputDir), false);
  fs.writeFileSync(path.join(root, 'untracked'), 'dirty');
  assert.throws(() => cleanRevision(root, 'v0.0.0-test'), /clean/);
  run('git', ['add', '.'], root);
  run('git', ['-c', 'user.name=SWD test', '-c', 'user.email=test@example.invalid', 'commit', '--quiet', '-m', 'new head'], root);
  assert.throws(() => cleanRevision(root, 'v0.0.0-test'), /HEAD/);
}));

test('complete source archive rebuilds without Git metadata or populated Go caches', { timeout: 180000 }, () => withTemp(temp => {
  const root = fixture(temp);
  const result = createSource({ root, tag: 'v0.0.0-test', outputDir: path.join(temp, 'out') });
  if (process.platform === 'win32') {
    const original = path.join(temp, 'formal.exe');
    run('go', ['build', ...desktopBuildFlags({kind:'prerelease',version:'v0.0.0-test'}), '-buildvcs=true', '-o', original, './cmd/still-wanna-dance-console'], root, goEnv());
    checkBuildMetadata(JSON.parse(run(original, ['-build-info'])), {kind:'prerelease',version:'v0.0.0-test',revision:result.manifest.revision,dirty:false,target:'windows/amd64',toolchain:result.manifest.toolchain});
  }
  const bundle = extractSource(result.archive, path.join(temp, 'extracted'));
  assert.equal(fs.existsSync(path.join(bundle, 'source/.git')), false);
  for (const omitted of ['docs/evidence/old.json', 'experiments/probe.go']) {
    assert.ok(fs.existsSync(path.join(root, omitted)), 'history remains in the repository');
    assert.equal(fs.existsSync(path.join(bundle, 'source', omitted)), false);
  }
  for (const kept of ['docs/research/chart.json', 'scripts/render-chart.py']) assert.ok(fs.existsSync(path.join(bundle, 'source', kept)));
  const output = path.join(temp, 'rebuilt.exe');
  assert.equal(rebuild({ bundle, output }).manifest.revision, result.manifest.revision);
  assert.ok(fs.statSync(output).size > 0);
  if (process.platform === 'win32') checkBuildMetadata(JSON.parse(run(output, ['-build-info'])), {kind:'rebuild',version:'v0.0.0-test',revision:result.manifest.revision,dirty:false,target:'windows/amd64',toolchain:result.manifest.toolchain});
  assert.throws(() => createSource({ root, tag: 'v0.0.0-test', outputDir: path.join(temp, 'out') }), /already exists/);
  const manifestFile = path.join(bundle, 'source-manifest.json');
  const original = readJSON(manifestFile);
  assert.equal(original.schemaVersion, 4);
  const native = original.files.filter(f => f.path.startsWith('native/'));
  assert.equal(native.length, 3);
  for (const input of native) {
    writeJSON(manifestFile, { ...original, files: original.files.filter(f => f !== input) });
    assert.throws(() => verifyBundle(bundle), /Missing or altered SteamVR SDK/);
  }
  assert.equal(original.repositoryId, repositoryId);
  writeJSON(manifestFile, { ...original, files: original.files.filter(f => f.path !== 'source/scripts/repository.mjs') });
  assert.throws(() => verifyBundle(bundle), /Missing source input: scripts\/repository/);
  writeJSON(manifestFile, { ...original, repositoryId: '0' });
  assert.throws(() => verifyBundle(bundle), /source identity/);
  assert.doesNotMatch(fs.readFileSync(path.join(bundle,'BUILD.txt'),'utf8'),/frontend-store|offline.*pnpm/);
  assert.equal(original.productionFlags.portable[0], '-tags=no_easytier');
  assert.equal(original.productionFlags['portable-with-mihomo'][0], '-tags=no_easytier,with_mihomo');
  writeJSON(manifestFile, { ...original, productionFlags: { portable: original.productionFlags.portable } });
  assert.throws(() => verifyBundle(bundle), /source identity/);
  writeJSON(manifestFile, { ...original, schemaVersion: 1, repositoryId: undefined, productionFlags: original.productionFlags.portable, tag: 'v1.02.3' });
  assert.equal(verifyBundle(bundle).tag, 'v1.02.3', 'existing manifests retain their original tag grammar');
  assert.throws(() => rebuild({ bundle, variant: withMihomo, output: output + '.other' }), /Variant unavailable/);
  const { goPatches: omittedPatchIdentity, ...withoutPatchIdentity } = original;
  writeJSON(manifestFile, withoutPatchIdentity);
  assert.throws(() => verifyBundle(bundle), /Go patch identity/);
  writeJSON(manifestFile, original);
  const license = path.join(bundle, 'source/LICENSE'); const originalLicense = fs.readFileSync(license);
  fs.appendFileSync(license, 'tampered');
  assert.throws(() => verifyBundle(bundle), /mismatch/);
  fs.writeFileSync(license, originalLicense);
  writeJSON(manifestFile, { ...original, files: original.files.filter(f => f.path !== 'source/LICENSE') });
  assert.throws(() => verifyBundle(bundle), /Missing source input/);
  writeJSON(manifestFile, { ...original, files: [...original.files, { path: '../outside', bytes: 0, sha256: '' }] });
  assert.throws(() => verifyBundle(bundle), /Unsafe path/);
  writeJSON(manifestFile, original);
  fs.writeFileSync(path.join(bundle, 'source/unlisted.go'), 'package main');
  assert.throws(() => verifyBundle(bundle), /unmanifested/);
}));

test('v2 frontend source still requires registry metadata for cold-cache policy verification', () => withTemp(temp => {
  const root = fixture(temp);
  const result = createSource({ root, tag: 'v0.0.0-test', outputDir: path.join(temp, 'out') });
  const bundle = extractSource(result.archive, path.join(temp, 'extracted'));
  const manifest = readJSON(path.join(bundle, 'source-manifest.json'));
  for (const [name, content] of Object.entries({
    'source/webui/package.json': JSON.stringify({ packageManager: 'pnpm@11.25.0' }),
    'source/webui/build-manifest.json': '{}', 'source/webui/pnpm-lock.yaml': 'lockfileVersion: 9',
    'source/webui/build.mjs': '', 'source/webui/src/main.tsx': '',
    'frontend-store/v11/files/package': 'package content',
  })) {
    const file = path.join(bundle, name); fs.mkdirSync(path.dirname(file), { recursive: true }); fs.writeFileSync(file, content);
  }
  manifest.schemaVersion = 2;
  delete manifest.repositoryId;
  manifest.frontend = { packageManager: 'pnpm@11.25.0', store: 'frontend-store' };
  const saveManifest = () => {
    manifest.files = filesUnder(bundle).filter(p => p !== 'source-manifest.json').map(p => ({ path: p, bytes: fs.statSync(path.join(bundle, p)).size, sha256: sha256(path.join(bundle, p)) }));
    writeJSON(path.join(bundle, 'source-manifest.json'), manifest);
  };
  saveManifest();
  assert.throws(() => verifyBundle(bundle), /registry metadata/);
  const metadata = path.join(bundle, 'frontend-store/registry-cache/v11/metadata-full/registry.npmjs.org/fixture.jsonl');
  fs.mkdirSync(path.dirname(metadata), { recursive: true }); fs.writeFileSync(metadata, '{}\n');
  saveManifest();
  assert.doesNotThrow(() => verifyBundle(bundle));
  fs.writeFileSync(path.join(bundle, 'frontend-store/registry-cache/lockfile-verified.jsonl'), '{}\n');
  saveManifest();
  assert.throws(() => verifyBundle(bundle), /cached policy verdicts/);
}));

test('unused graph modules need metadata only, even when their ZIP is unavailable', { timeout: 180000 }, () => withTemp(temp => {
  const previous = Object.fromEntries(['GOPROXY', 'GOSUMDB', 'GOMODCACHE'].map(k => [k, process.env[k]]));
  try {
    const proxy = path.join(temp, 'metadata-proxy'), base = path.join(proxy, 'example.org/unused/@v');
    fs.mkdirSync(base, { recursive: true });
    fs.writeFileSync(path.join(base, 'v1.0.0.mod'), 'module example.org/unused\n\ngo 1.25.0\n');
    writeJSON(path.join(base, 'v1.0.0.info'), { Version: 'v1.0.0', Time: '2026-01-01T00:00:00Z' });
    process.env.GOPROXY = pathToFileURL(proxy).href;
    process.env.GOSUMDB = 'off';
    process.env.GOMODCACHE = path.join(temp, 'empty-modules');
    const root = fixture(temp);
    fs.appendFileSync(path.join(root, 'go.mod'), '\nrequire example.org/unused v1.0.0\n');
    run('go', ['list', '-mod=mod', '-m', 'all'], root, { GOWORK: 'off', GOTOOLCHAIN: 'local' });
    run('git', ['add', '.'], root);
    run('git', ['-c', 'user.name=SWD test', '-c', 'user.email=test@example.invalid', 'commit', '--quiet', '-m', 'unused dependency'], root);
    run('git', ['tag', 'v0.0.1-test'], root);
    const result = createSource({ root, tag: 'v0.0.1-test', outputDir: path.join(temp, 'out') });
    const bundle = extractSource(result.archive, path.join(temp, 'extracted'));
    assert.equal(result.manifest.modules.length, 1);
    const mod = result.manifest.modules[0];
    assert.equal(mod.sourceIncluded, false);
    assert.equal(mod.sum, null);
    assert.equal(fs.existsSync(path.join(bundle, mod.proxyBase + '.zip')), false);
    assert.ok(fs.existsSync(path.join(bundle, mod.proxyBase + '.mod')));
    rebuild({ bundle, output: path.join(temp, 'rebuilt.exe') });
  } finally {
    for (const [key, value] of Object.entries(previous)) if (value === undefined) delete process.env[key]; else process.env[key] = value;
  }
}));

test('binary identity rejects wrong revision, dirty state and unrecorded module versions; reviewed go-lzo is allowed', () => {
  const mod = { path: 'github.com/rasky/go-lzo', version: 'v0.0.0-20200203143853-96a758eda86e', sum: 'h1:fixture', sourceIncluded: true };
  const manifest = { revision: 'a'.repeat(40), toolchain: 'go1.25.0', modules: [mod] };
  const info = { entry: 'still-wanna-dance/cmd/still-wanna-dance-console', toolchain: 'go1.25.0', modules: [mod], settings: { GOOS: 'windows', GOARCH: 'amd64', GOAMD64: 'v1', CGO_ENABLED: '0', '-trimpath': 'true', '-tags': 'no_easytier', 'vcs.revision': manifest.revision, 'vcs.modified': 'false' } };
  assert.doesNotThrow(() => checkExecutable(info, manifest));
  const core = { ...mod, path: 'github.com/metacubex/mihomo' };
  const dual = { ...manifest, schemaVersion: 2, modules: [mod, core] };
  const full = { ...info, modules: [mod, core], settings: { ...info.settings, '-tags': withMihomo.tags } };
  assert.doesNotThrow(() => checkExecutable(info, dual));
  assert.doesNotThrow(() => checkExecutable(full, dual, true, withMihomo));
  assert.throws(() => checkExecutable(full, dual), /target/);
  assert.throws(() => checkExecutable({ ...info, modules: full.modules }, dual), /Mihomo dependency/);
  assert.throws(() => checkExecutable({ ...full, modules: info.modules }, dual, true, withMihomo), /Mihomo dependency/);
  for (const change of [{ 'vcs.modified': 'true' }, { 'vcs.revision': 'b'.repeat(40) }, { GOOS: 'linux' }, { GOAMD64: 'v3' }, { '-tags': '' }]) assert.throws(() => checkExecutable({ ...info, settings: { ...info.settings, ...change } }, manifest));
  const easytier = { ...mod, path: 'github.com/easytier/easytier/easytier-go' };
  assert.throws(() => checkExecutable({ ...info, modules: [easytier] }, { ...manifest, modules: [easytier] }), /EasyTier must be excluded/);
  assert.throws(() => checkExecutable({ ...info, modules: [{ ...mod, version: 'v1.0.0' }] }, manifest), /dependency differs/);
  assert.throws(() => checkExecutable(info, { ...manifest, modules: [{ ...mod, sourceIncluded: false }] }), /dependency differs/);
});

test('an upstream source archive can cover multiple exact npm versions and must be reviewed on upgrade', () => {
  const input={packages:['react@1.0.0','react-dom@1.0.0'],file:'react.tar.gz',url:'https://example.invalid/react.tar.gz',sha256:'a'.repeat(64)};
  const policy={generatedModules:[],generatedPackages:[input]};
  const npm=new Set(input.packages);
  assert.deepEqual(supplementalInputs(policy,[],npm),[{...input,kind:'https'}]);
  assert.throws(()=>supplementalInputs(policy,[],new Set(['react@1.0.1','react-dom@1.0.0'])),/review.*react@1\.0\.0/i);
  assert.throws(()=>supplementalInputs(policy,[],new Set([...npm,'react@2.0.0'])),/review.*react@2\.0\.0/i);
  assert.throws(()=>supplementalInputs({...policy,generatedPackages:[input,input]},[],npm),/duplicate/i);
  const registered=readJSON(path.join(here,'../docs/licenses/source-inputs.json'));
  const packages=new Set(['webui','zashboard'].flatMap(name=>readJSON(path.join(here,'../docs/licenses',name+'-packages.json')).packages.map(p=>p.name+'@'+p.version)));
  const extras=supplementalInputs(registered,[],packages);
  assert.ok(extras.some(e=>e.packages.some(p=>p.startsWith('react-dom@'))));
  assert.equal(new Set(extras.map(e=>e.file)).size, extras.length);
  const sourcesFor=name=>extras.filter(e=>e.packages.some(p=>p.startsWith(name+'@'))).map(e=>e.url);
  assert.deepEqual(sourcesFor('tldts'),[
    'https://codeload.github.com/remusao/tldts/tar.gz/200a338cf46f31c27ec2ab16914d683041f8e053',
    'https://codeload.github.com/publicsuffix/list/tar.gz/3955e3ec29b94c3cca7bd4509c5f14a7c0959e26',
  ]);
  assert.ok(sourcesFor('@fluentui/tokens').some(url=>url.includes('/microsoft/fluentui-token-pipeline/')));
  assert.ok(sourcesFor('@fluentui/tokens').some(url=>url.endsWith('/scripts/generators/src/token-pipeline.ts')));
  assert.ok(fs.existsSync(path.join(here,'../docs/licenses/fluentui-LICENSE')));
});

test('embedded artifacts need supplemental source; go-lzo is covered by its module source', () => {
  const policy = readJSON(path.join(here, '../docs/licenses/source-inputs.json'));
  assert.deepEqual(supplementalInputs(policy, [{ path: 'github.com/rasky/go-lzo', version: 'v0.0.0-20200203143853-96a758eda86e' }]), []);
  assert.throws(() => supplementalInputs(policy, [{ path: 'github.com/easytier/easytier/easytier-go', version: 'v0.0.0-20260910071355-3d0c9c3ca5e2' }]), /Incomplete corresponding source/);
  assert.equal(supplementalInputs(policy, [{ path: 'modernc.org/sqlite', version: 'v1.40.1' }]).length, 2);
  assert.throws(() => supplementalInputs(policy, [{ path: 'modernc.org/sqlite', version: 'v9.0.0' }]), /review required/);
});
