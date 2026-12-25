import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { createRequire } from 'node:module';
import { spawnSync } from 'node:child_process';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { withTemp } from './release-source.mjs';
import { repository, repositoryId } from './repository.mjs';
import { assetURL, releaseNames, releaseFiles, releaseSubjects, renderReleaseNotes, renderReleaseSummary, checkReleaseManifest, downloadAssets, downloadPreviousPortable, verifyRelease } from './release.mjs';

const lookup = `https://api.github.com/repositories/${repositoryId}`;
const project = { id: Number(repositoryId), full_name: repository };
const content = Buffer.from('test asset');
const hash = crypto.createHash('sha256').update(content).digest('hex');
function fixture(tag = 'v1.2.3') {
  const names = releaseNames(tag);
  return { schemaVersion: 1, kind: 'formal', repository, tag, revision: 'a'.repeat(40), target: 'windows/amd64', toolchain: 'go1.25.0', executableSHA256: hash, modules: [], acceptedRisks: [], independentRebuild: { verified: true, executableSHA256: hash, bitReproducible: false }, assets: ['portable', 'source'].map(kind => ({ kind, name: names[kind], sha256: hash, bytes: content.length, url: assetURL(tag, names[kind]) })) };
}
const fullContent = Buffer.from('with Mihomo');
const fullHash = crypto.createHash('sha256').update(fullContent).digest('hex');
function dualFixture(tag = 'v1.7.0-rc.3') {
  const { executableSHA256, modules, independentRebuild, assets, ...shared } = fixture(tag);
  const name = releaseNames(tag)['portable-with-mihomo'];
  return { ...shared, schemaVersion: 2, kind: 'prerelease', assets: [
    { ...assets[0], withMihomo: false, executableSHA256, modules, independentRebuild },
    { kind: 'portable-with-mihomo', name, url: assetURL(tag, name), sha256: fullHash, bytes: fullContent.length, withMihomo: true,
      executableSHA256: 'b'.repeat(64), modules: [{ path: 'github.com/metacubex/mihomo' }],
      independentRebuild: { ...independentRebuild, executableSHA256: 'c'.repeat(64) } },
    assets[1],
  ] };
}

test('one release names both downloads and binds each program to its own dependency and rebuild evidence', () => {
  const manifest = dualFixture();
  const [standard, full, source] = manifest.assets;
  assert.doesNotThrow(() => checkReleaseManifest(manifest));
  assert.equal(standard.name, 'still-wanna-dance-v1.7.0-rc.3-windows-amd64-portable.zip');
  assert.equal(full.name, 'still-wanna-dance-v1.7.0-rc.3-windows-amd64-portable-with-mihomo.zip');
  assert.equal(releaseFiles(manifest.tag).length, 7);
  for (const kind of ['formal', 'prerelease']) {
    const notes = renderReleaseNotes({ ...manifest, kind });
    const [, downloads, footer] = notes.trimEnd().split('\n\n');
    assert.deepEqual(downloads.split('\\\n'), [
      `[下载默认版](${standard.url})　支持直连和外部 SOCKS5 两种上游。`,
      `[下载内置 Mihomo 版](${full.url})　还支持配置 Mihomo（Clash）上游。`,
      'Windows 64 位便携包，下载解压后即可运行，免安装。',
    ]);
    assert.ok(footer.includes(`[完整对应源码](${source.url})`));
  }
  const summary = renderReleaseSummary(manifest, 'proof', 'v1.6.3');
  const subjects = releaseSubjects(manifest).trim().split('\n');
  assert.equal(subjects.length, 4);
  for (const a of [standard, full]) {
    assert.ok(summary.includes(a.name) && summary.includes(a.executableSHA256));
    assert.ok(subjects.includes(`${a.sha256}  ${a.name}`));
    assert.ok(subjects.includes(`${a.executableSHA256}  ${a.kind}/SWD.exe`));
  }
  assert.ok(!summary.includes(full.independentRebuild.executableSHA256));
  assert.throws(() => releaseSubjects(fixture()), /Both desktop/);
  for (const patch of [{ name: standard.name }, { withMihomo: false }, { modules: [] }, { independentRebuild: null }, { sha256: standard.sha256 }, { executableSHA256: standard.executableSHA256 }]) {
    assert.throws(() => checkReleaseManifest({ ...manifest, assets: [standard, { ...full, ...patch }, source] }));
  }
  assert.throws(() => checkReleaseManifest({ ...manifest, assets: [standard, source] }));
  assert.throws(() => checkReleaseManifest({ ...manifest, assets: [{ ...standard, modules: full.modules }, full, source] }));
});

function currentFixture() {
  const old = dualFixture();
  const assets = old.assets.map(({independentRebuild, ...asset}) => independentRebuild ? {...asset, sourceRebuild: independentRebuild} : asset);
  return {...old, schemaVersion: 3, repositoryId, assets};
}

function panelFixture() {
  const current = currentFixture();
  const panelSHA256 = 'd'.repeat(64);
  const assets = current.assets.map(asset => asset.sourceRebuild ? {
    ...asset, panelSHA256, sourceRebuild: { ...asset.sourceRebuild, panelSHA256: 'e'.repeat(64) },
  } : asset);
  return { ...current, schemaVersion: 4, assets };
}

test('v4 binds both portable packages to one panel and records its source rebuild', () => {
  const manifest = panelFixture();
  const { assets } = manifest;
  assert.equal(releaseSubjects(manifest).split('runtime/steamvr/SWD-VR.exe').length, 3);
  assert.throws(() => checkReleaseManifest({ ...manifest, assets: currentFixture().assets }), /panel evidence/);
  assets[1].panelSHA256 = 'a'.repeat(64);
  assert.throws(() => checkReleaseManifest(manifest), /panel evidence/);
});

test('v4 requires both variants to record the same panel source rebuild digest', () => {
  const manifest = panelFixture();
  const [standard, mihomo] = manifest.assets;
  assert.notEqual(standard.panelSHA256, standard.sourceRebuild.panelSHA256);
  assert.doesNotThrow(() => checkReleaseManifest(manifest));
  mihomo.sourceRebuild.panelSHA256 = 'f'.repeat(64);
  assert.throws(() => checkReleaseManifest(manifest), /panel evidence/);
});

test('v3 distinguishes source rebuilds from historical independent rebuild evidence', () => {
  const old = dualFixture(), current = currentFixture();
  const {assets} = current;
  assert.doesNotThrow(() => checkReleaseManifest(current));
  assert.equal(releaseSubjects(current), releaseSubjects(old));
  assert.match(renderReleaseSummary(current, 'proof'), /源码.*Go/);
  assert.throws(() => checkReleaseManifest({...old, schemaVersion: 3, repositoryId}), /evidence/);
  assert.throws(() => checkReleaseManifest({...current, schemaVersion: 2, repositoryId: undefined}), /evidence/);
  for (const change of [{verified:false},{executableSHA256:null},{bitReproducible:true}]) {
    const bad={...assets[1],sourceRebuild:{...assets[1].sourceRebuild,...change}};
    assert.throws(()=>checkReleaseManifest({...current,assets:[assets[0],bad,assets[2]]}),/evidence/);
  }
});

test('formal notes lead with authored highlights and link to the matching downloads', () => {
  const manifest = fixture();
  const highlights = '## 本次更新\n\n- 新增曲库预览。';
  const notes = renderReleaseNotes(manifest, highlights + '\n');
  assert.ok(notes.startsWith(highlights + '\n\n## 下载\n'));
  for (const asset of manifest.assets) assert.ok(notes.includes(`](${asset.url})`));
  assert.ok(!notes.includes('预发布版'));
  assert.ok(renderReleaseNotes(manifest).startsWith('## 下载\n'));
});

test('release notes link both release kinds to the verification run when available', () => {
  const url = 'https://github.com/' + repository + '/actions/runs/123';
  for (const kind of ['formal', 'prerelease']) {
    const manifest = { ...fixture(), kind };
    assert.ok(renderReleaseNotes(manifest, '', url).includes(`[查看发布验证](${url})`));
    assert.ok(renderReleaseNotes(manifest).includes(`/blob/${manifest.revision}/docs/verify-download.md`));
    assert.ok(!renderReleaseNotes(manifest).includes('查看发布验证'));
  }
});

test('a prerelease with a plain tag keeps its backup warning with or without a summary', () => {
  const manifest = { ...fixture(), kind: 'prerelease' };
  const notes = renderReleaseNotes(manifest);
  assert.match(notes, /^> .*未经完整测试.*备份[^\n]+\n\n\[下载/);
  const summary = '曲库预览会记住上次的音量。';
  assert.equal(renderReleaseNotes(manifest, summary), summary + '\n\n' + notes);
});

test('the published summary uses the shipped EXE, labels skipped checks and distinguishes RCs', () => {
  const m = { ...fixture(), kind:'prerelease', tag:'v1.7.0-rc.1', executableSHA256:'b'.repeat(64) };
  const proof = 'https://github.com/' + repository + '/attestations/123';
  const notes = renderReleaseNotes(m);
  assert.match(notes, /候选版.*备份/);
  assert.doesNotMatch(notes, /未经完整测试/);
  for (const item of [m, fixture()]) {
    const summary = renderReleaseSummary(item, proof, 'v1.0.0');
    for (const text of [item.revision, item.tag, proof, 'v1.0.0', '六组竞态', item.executableSHA256, item.assets[0].sha256]) assert.ok(summary.includes(text));
    assert.ok(!summary.includes('跳过'));
  }
  const beta = renderReleaseSummary({ ...m, tag:'v1.7.0-beta.5' }, proof, '');
  assert.match(beta, /跳过.*产品/);
  assert.match(beta, /未验证跨版本升级/);
  assert.doesNotMatch(beta, /六组竞态/);
});

test('formal manifest binds both exact release assets and rebuild evidence', () => {
  const m = fixture(); assert.doesNotThrow(() => checkReleaseManifest(m));
  assert.doesNotThrow(() => checkReleaseManifest({...m, kind:'prerelease'}));
  for (const patch of [{ kind: 'development' }, { tag: 'dirty' }, { revision: '' }, { assets: [m.assets[0]] }, { assets: [m.assets[0], m.assets[0]] }, { independentRebuild: { verified: false } }, { acceptedRisks: undefined }, { acceptedRisks: [{ status: 'unreviewed' }] }]) assert.throws(() => checkReleaseManifest({ ...m, ...patch }));
  for (const patch of [{ name: '../source.tar.gz' }, { sha256: 'bad' }, { url: 'https://example.invalid/source' }, { bytes: 0 }]) assert.throws(() => checkReleaseManifest({ ...m, assets: [m.assets[0], { ...m.assets[1], ...patch }] }));
});
test('only single-download v1 manifests predate the separate prerelease kind', () => {
  assert.doesNotThrow(() => checkReleaseManifest(fixture('v1.0.0-rc.2')));
  for (const m of [dualFixture(), currentFixture()]) {
    assert.throws(() => checkReleaseManifest({...m,kind:'formal'}),/release identity/);
  }
});

test('published legacy risk records remain verifiable without allowing other exceptions', () => {
  const legacy = { module: 'github.com/rasky/go-lzo', version: 'v0.0.0-20200203143853-96a758eda86e', status: 'accepted-nonblocking', acceptedOn: '2026-10-12', evidence: 'source/docs/issue-30-license-audit.md' };
  assert.doesNotThrow(() => checkReleaseManifest({ ...fixture(), acceptedRisks: [legacy] }));
  for (const patch of [{ module: 'unreviewed/module' }, { version: 'v9.0.0' }, { status: 'unreviewed' }]) assert.throws(() => checkReleaseManifest({ ...fixture(), acceptedRisks: [{ ...legacy, ...patch }] }));
});
test('release identity binds modern manifests by ID and older releases by registered name', () => {
  const m = currentFixture();
  for (const invalid of [undefined, '0', Number(repositoryId)]) {
    assert.throws(() => checkReleaseManifest({ ...m, repositoryId: invalid }), /release identity/);
  }
  const previous = 'previous-owner/old-project';
  const renamed = manifest => ({ ...manifest, repository: previous,
    assets: manifest.assets.map(a => ({ ...a, url: assetURL(manifest.tag, a.name, previous) })) });
  assert.doesNotThrow(() => checkReleaseManifest(renamed(m)));
  assert.throws(() => checkReleaseManifest({ ...m, repository: previous }), /portable asset/);
  assert.throws(() => checkReleaseManifest(renamed(dualFixture())), /release identity/);
  assert.throws(() => checkReleaseManifest({ ...renamed(dualFixture()), repositoryId }), /release identity/);
});

test('all public release assets are accessible and match the verified delivery', async () => {
  const m = fixture();
  const published = () => new Map([
    ...m.assets.flatMap(a => [[a.url, content], [a.url + '.sha256', `${a.sha256}  ${a.name}\n`]]),
    [assetURL(m.tag, releaseNames(m.tag).manifest), JSON.stringify(m)],
  ]);
  const fetchFrom = (files, requested = []) => async url => {
    if (url === lookup) return Response.json(project);
    requested.push(url);
    return files.has(url) ? new Response(files.get(url)) : new Response('missing', { status: 404 });
  };
  await withTemp(async temp => {
    const requested = [];
    await downloadAssets(m, temp, fetchFrom(published(), requested));
    assert.equal(requested.length, 5);
    assert.deepEqual(fs.readFileSync(path.join(temp, m.assets[1].name)), content);
  });
  for (const [url, value, error] of [
    [m.assets[1].url, null, /source asset is unavailable/],
    [m.assets[0].url, 'tampered', /differs/],
    [m.assets[1].url + '.sha256', 'wrong checksum', /source checksum/],
    [assetURL(m.tag, releaseNames(m.tag).manifest), JSON.stringify({ ...m, revision: 'b'.repeat(40) }), /manifest.*differs/],
  ]) {
    await withTemp(async temp => {
      const files = published();
      if (value === null) files.delete(url); else files.set(url, value);
      await assert.rejects(downloadAssets(m, temp, fetchFrom(files)), error);
    });
  }
});
test('publish an RC once, then retry only public verification of the locked assets', () => withTemp(async temp => {
  const workflow = fs.readFileSync(new URL('../.github/workflows/check.yml', import.meta.url), 'utf8');
  const check = workflow.split('Check release identity and existing destination')[1].split('script: |')[1].split('      - name:')[0];
  const destination = new (async () => {}).constructor('context', 'core', 'github', 'require', 'process', check);
  const script = workflow.split('Publish and verify public delivery')[1].split('script: |')[1];
  const publish = new (async () => {}).constructor('context', 'core', 'github', 'require', 'exec', 'process', script);
  const manifest = panelFixture();
  const files = new Map([[releaseNames(manifest.tag).manifest, JSON.stringify(manifest)]]);
  for (const asset of manifest.assets) {
    files.set(asset.name, asset.withMihomo ? fullContent : content);
    files.set(asset.name + '.sha256', asset.sha256 + '  ' + asset.name);
  }
  const assets = Array.from(files, ([name, bytes]) => {
    fs.writeFileSync(path.join(temp, name), bytes);
    return { name, size: Buffer.byteLength(bytes), digest: 'sha256:' + crypto.createHash('sha256').update(bytes).digest('hex'), state: 'uploaded' };
  });
  const release = { id: 1, tag_name: manifest.tag, draft: true, immutable: false, assets };
  assert.deepEqual(assets.map(a => a.name).sort(), releaseFiles(manifest.tag).sort());
  const updates = [], summaries = [];
  const repos = {
    getRelease: async () => ({ data: release }),
    updateRelease: async change => { updates.push(change); Object.assign(release, change, { immutable: true }); },
    getCommit: async () => ({ data: { sha: manifest.revision } }),
  };
  const outputs = {};
  const core = { setOutput: (name, value) => { outputs[name] = value; }, summary: { addRaw: body => ({ write: () => summaries.push(body) }) } };
  const require = createRequire(import.meta.url);
  const local = name => name === 'node:path' ? { ...path, join: (_, file) => path.join(temp, file) } : require(name);
  const env = { GITHUB_REPOSITORY_ID: repositoryId, RELEASE_ID: '1', RELEASE_TAG: manifest.tag, PREVIOUS_TAG: 'v1.6.3', SWD_RELEASE_KIND: manifest.kind };
  const [owner, repo] = repository.split('/');
  const context = { repo: { owner, repo }, sha: manifest.revision };
  const github = { rest: { repos, git: { getRef: async () => ({}) } }, paginate: async () => [release] };
  const prepare = () => destination(context, core, github, local, { env });
  env.GITHUB_REPOSITORY_ID = '0';
  await assert.rejects(prepare(), /does not match this workflow/);
  env.GITHUB_REPOSITORY_ID = repositoryId;
  const checksum = manifest.assets.find(asset => asset.withMihomo).name + '.sha256';
  fs.writeFileSync(path.join(temp, checksum), 'invalid');
  await assert.rejects(prepare(), /Wrong checksum file: .*with-mihomo/);
  fs.writeFileSync(path.join(temp, checksum), files.get(checksum));
  await prepare();
  assert.deepEqual(outputs.files.split('\n').sort(), [...files.keys()].map(name => 'artifacts/' + name).sort());
  assert.equal(outputs.published_id, undefined);
  const run = (exec = async () => {}) => publish(context, core, github, local, { exec }, { env });
  await assert.rejects(run(), /Missing build attestation/);
  env.ATTESTATION_URL = 'https://github.com/' + repository + '/attestations/1';
  release.assets = assets.filter(a => !a.name.includes('with-mihomo'));
  await assert.rejects(run(), /Unexpected release delivery/);
  release.assets = assets;
  assets[0].digest += '0';
  await assert.rejects(run(), /asset mismatch/);
  assets[0].digest = assets[0].digest.slice(0, -1);
  assert.equal(updates.length, 0);
  await assert.rejects(run(async () => { throw Error('public download failed'); }), /public download/);
  assert.equal(summaries.length, 0);
  await prepare();
  assert.equal(outputs.published_id, release.id);
  await run();
  assert.deepEqual(updates, [{ owner, repo, release_id: 1, draft: false, prerelease: true, make_latest: 'false' }]);
  assert.equal(summaries.length, 1);
  assert.ok(summaries[0].includes(env.ATTESTATION_URL));
  assert.match(summaries[0], /v1\.6\.3/);
}));

test('public CLI fetches all seven assets from the new name and verifies the original manifest', () => withTemp(temp => {
  const m = currentFixture();
  const manifest = path.join(temp, 'manifest.json'), preload = path.join(temp, 'fetch.mjs');
  fs.writeFileSync(manifest, JSON.stringify(m));
  const moved = 'next-owner/new.name';
  const url = name => assetURL(m.tag, name, moved);
  const files = [
    [lookup, JSON.stringify({ ...project, full_name: moved })],
    ...m.assets.flatMap(a => [[url(a.name), (a.withMihomo ? fullContent : content).toString()], [url(a.name) + '.sha256', `${a.sha256}  ${a.name}\n`]]),
    [url(releaseNames(m.tag).manifest), JSON.stringify(m)],
  ];
  fs.writeFileSync(preload, `const files = new Map(${JSON.stringify(files)}); globalThis.fetch = async url => files.has(url) ? new Response(files.get(url)) : new Response('missing', {status: 404});`);
  const script = fileURLToPath(new URL('./release.mjs', import.meta.url));
  const child = spawnSync(process.execPath, ['--import', pathToFileURL(preload).href, script, 'verify-published-assets', '--manifest', manifest], { encoding: 'utf8', env: { ...process.env, GITHUB_REPOSITORY_ID: '', PATH: '' }, windowsHide: true });
  assert.equal(child.status, 0, child.stderr);
  const result = JSON.parse(child.stdout.trim().split(/\r?\n/).at(-1));
  assert.deepEqual(result, { tag: m.tag, revision: m.revision, verifiedAssets: true });
}));
test('local verification rejects missing or corrupt source before extraction', () => withTemp(temp => {
  const m = fixture(); fs.writeFileSync(path.join(temp, m.assets[0].name), content);
  assert.throws(() => verifyRelease({ manifest: m, directory: temp }), /ENOENT/);
  fs.writeFileSync(path.join(temp, m.assets[1].name), 'corrupt');
  assert.throws(() => verifyRelease({ manifest: m, directory: temp }), /checksum mismatch/);
}));

test('upgrade baseline downloads only the published portable and reuses it after rechecking identity', () => withTemp(async temp => {
  const m = currentFixture(), a = m.assets[0], requested = [];
  m.repository = 'previous-owner/old-project';
  for (const asset of m.assets) asset.url = assetURL(m.tag, asset.name, m.repository);
  const url = assetURL(m.tag, a.name);
  const files = new Map([[assetURL(m.tag, releaseNames(m.tag).manifest), JSON.stringify(m)], [url, content], [url + '.sha256', `${a.sha256}  ${a.name}\n`]]);
  const fetcher = async url => {
    if (url === lookup) return Response.json(project);
    requested.push(url);
    return files.has(url) ? new Response(files.get(url)) : new Response('missing', { status: 404 });
  };
  const file = await downloadPreviousPortable({ tag: m.tag, directory: temp, fetcher });
  assert.deepEqual(fs.readFileSync(file), content);
  assert.equal(requested.length, 3);
  await downloadPreviousPortable({ tag: m.tag, directory: temp, fetcher });
  assert.equal(requested.filter(request => request === url).length, 1);
  fs.writeFileSync(file, 'tampered');
  await assert.rejects(downloadPreviousPortable({ tag: m.tag, directory: temp, fetcher }), /Existing previous portable differs/);
}));

test('bad or unavailable upgrade inputs fail before exposing a usable baseline', async () => {
  for (const kind of ['manifest unavailable', 'wrong tag', 'checksum', 'bytes']) await withTemp(async temp => {
    const m = fixture(), a = m.assets[0], tag = kind === 'wrong tag' ? 'v9.9.9' : m.tag;
    const fetcher = async url => {
      if (url === lookup) return Response.json(project);
      if (url.endsWith('-release.json')) return kind === 'manifest unavailable' ? new Response('', { status: 404 }) : new Response(JSON.stringify(m));
      if (url.endsWith('.sha256')) return new Response(kind === 'checksum' ? 'wrong' : `${a.sha256}  ${a.name}`);
      return new Response(kind === 'bytes' ? 'tampered' : content);
    };
    await assert.rejects(downloadPreviousPortable({ tag, directory: temp, fetcher }));
    assert.equal(fs.existsSync(path.join(temp, a.name)), false);
  });
});
