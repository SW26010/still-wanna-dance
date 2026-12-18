// SPDX-License-Identifier: GPL-3.0-only
// Local preparation/verification only. Actions publishes the verified artifacts.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { Readable } from 'node:stream';
import { pipeline } from 'node:stream/promises';
import { run, goEnv, sha256, readJSON, writeJSON, filesUnder, withTemp, cleanRevision, createSource, extractSource, extractArchive, executableInfo, checkExecutable, rebuild, repository, desktopEntry, desktopBuildFlags } from './release-source.mjs';
import { validateNotices } from './release-notices.mjs';
import { assetTag, checkBuildMetadata, isFastPrerelease, releaseKind, versionTag } from './build-info.mjs';
import { runGo } from './go-patches.mjs';

export const assetURL = (tag, name) => `https://github.com/${repository}/releases/download/${encodeURIComponent(tag)}/${encodeURIComponent(name)}`;
export function releaseNames(tag) {
  const base = `still-wanna-dance-${assetTag(tag)}`;
  return { portable: base + '-windows-amd64-portable.zip', source: base + '-corresponding-source.tar.gz', manifest: base + '-release.json', notes: base + '-release-notes.md' };
}
// Retained only to verify existing artifacts; new releases have no accepted go-lzo risk.
const legacyAcceptedRisk = { module: 'github.com/rasky/go-lzo', version: 'v0.0.0-20200203143853-96a758eda86e', status: 'accepted-nonblocking', acceptedOn: '2026-10-12', evidence: 'source/docs/issue-30-license-audit.md' };
export function renderReleaseNotes({ kind, tag, revision, assets }, versionNotes = '', buildRunURL) {
  const portable = assets.find(asset => asset.kind === 'portable');
  const source = assets.find(asset => asset.kind === 'source');
  const docs = `https://github.com/${repository}/blob/${revision}`;
  const links = [`[校验文件与验证来源](${docs}/docs/verify-download.md)`];
  if (buildRunURL) links.push(`[查看发布验证](${buildRunURL})`);
  links.push(`[完整对应源码](${source.url})`, `[许可说明](${docs}/LICENSING.md)`);
  const warning = isFastPrerelease({ kind, tag })
    ? '预发布版未经完整测试，可能出现意外问题。'
    : '这是候选版，仍可能出现意外问题。';
  const sections = [
    versionNotes.trim(),
    kind === 'prerelease' ? `> ${warning}试用前请先备份配置和数据库。` : '## 下载',
    `[下载 Windows 64 位便携版](${portable.url})，解压后运行 \`SWD/SWD.exe\`。`,
    links.join(' · '),
  ];
  return sections.filter(Boolean).join('\n\n') + '\n';
}

// Only called after the public release and all five downloads have been verified.
export function renderReleaseSummary(manifest, attestationURL, previousTag) {
  const { tag, kind, revision, assets, executableSHA256 } = manifest;
  const portable = assets.find(asset => asset.kind === 'portable');
  const repo = `https://github.com/${repository}`;
  return [
    `## [SWD ${tag}](${repo}/releases/tag/${tag}) 发布验证`,
    `${kind === 'formal' ? '正式版' : '预发布版'} · [源码提交 \`${revision.slice(0, 12)}\`](${repo}/commit/${revision}) · [构建来源证明](${attestationURL}) · [如何校验](${repo}/blob/${revision}/docs/verify-download.md)`,
    isFastPrerelease(manifest)
      ? '- 快速预发布跳过了工具、产品和竞态检查。'
      : '- 工具、完整产品测试和六组竞态检查均已通过。',
    '- 仓库检查、对应源码离线重建和便携包启动验证均已通过。',
    previousTag ? `- 已验证从 ${previousTag} 覆盖升级。` : '- 本次未验证跨版本升级。',
    '- 已确认发布标签和附件已锁定，五个公开附件均已下载并核对。',
    '', `**${portable.name}** 的 SHA256`, '', '```', portable.sha256, '```',
    '', '**SWD.exe** 的 SHA256', '', '```', executableSHA256, '```', '',
  ].join('\n');
}

const moduleIdentity = modules => JSON.stringify([...modules].map(m => [m.path, m.version, m.sum, m.patchSHA256]).sort((a, b) => a[0].localeCompare(b[0])));

export function checkReleaseManifest(m) {
  if (m.schemaVersion !== 1 || !['formal', 'prerelease'].includes(m.kind) || m.repository !== repository || !versionTag.test(m.tag) || (m.kind === 'formal' && releaseKind(m.tag) !== 'formal') || !/^[a-f0-9]{40}$/.test(m.revision) || m.target !== 'windows/amd64' || !/^go\d+\.\d+/.test(m.toolchain) || (JSON.stringify(m.acceptedRisks) !== '[]' && JSON.stringify(m.acceptedRisks) !== JSON.stringify([legacyAcceptedRisk]))) throw Error('Invalid formal release identity');
  const names = releaseNames(m.tag);
  if (!Array.isArray(m.assets) || m.assets.length !== 2) throw Error('Both Portable and corresponding source are required');
  if (!/^[a-f0-9]{64}$/.test(m.executableSHA256) || !Array.isArray(m.modules) || m.independentRebuild?.verified !== true || m.independentRebuild?.bitReproducible !== false || !/^[a-f0-9]{64}$/.test(m.independentRebuild?.executableSHA256)) throw Error('Missing independent build evidence');
  for (const kind of ['portable', 'source']) {
    const a = m.assets.find(a => a.kind === kind);
    if (!a || a.name !== names[kind] || a.url !== assetURL(m.tag, a.name) || !/^[a-f0-9]{64}$/.test(a.sha256) || !Number.isSafeInteger(a.bytes) || a.bytes < 1) throw Error(`Invalid ${kind} asset`);
  }
  return m;
}

export function checkDelivery(folder, manifest, sourceAsset, sourceRoot, acceptedRisks = [], kind = 'formal') {
  const info = executableInfo(path.join(folder, 'SWD.exe'));
  checkExecutable(info, manifest);
  validateNotices(sourceRoot, info.modules);
  const expected = readJSON(fileURLToPath(new URL('./portable-files.json', import.meta.url))).sort();
  if (JSON.stringify(filesUnder(folder)) !== JSON.stringify(expected)) throw Error('Unexpected Portable layout or missing legal/source files');
  const record = readJSON(path.join(folder, 'licenses/SOURCE.json'));
  if (record.kind !== kind || record.tag !== manifest.tag || record.revision !== manifest.revision || record.sourceSHA256 !== sourceAsset.sha256 || record.sourceURL !== assetURL(manifest.tag, sourceAsset.name) || record.executableSHA256 !== sha256(path.join(folder, 'SWD.exe')) || JSON.stringify(record.acceptedRisks) !== JSON.stringify(acceptedRisks)) throw Error('Portable/source identity mismatch');
  // Windows packaging/verification also exercises the runtime diagnostic, before any app startup.
  // Other hosts still inspect real EXE VCS/module settings above, without executing foreign code.
  if (process.platform === 'win32') {
    checkBuildMetadata(JSON.parse(run(path.join(folder, 'SWD.exe'), ['-build-info'])), { kind, version: manifest.tag, revision: manifest.revision, dirty: false, toolchain: manifest.toolchain, target: manifest.target });
    if (run(path.join(folder, 'SWD.exe'), ['-show-terms']) !== fs.readFileSync(path.join(sourceRoot, 'internal/legal/TERMS.txt'), 'utf8')) throw Error('Embedded terms differ from corresponding source');
  }
  for (const name of ['LICENSE', 'LICENSE-MIT', 'LICENSING.md']) if (sha256(path.join(folder, 'licenses', name)) !== sha256(path.join(sourceRoot, name))) throw Error(`Delivered license differs from source: ${name}`);
  const notices = fs.readFileSync(path.join(folder, 'licenses/THIRD-PARTY-NOTICES.txt'), 'utf8');
  if (!notices.startsWith(fs.readFileSync(path.join(sourceRoot, 'THIRD-PARTY-NOTICES.txt'), 'utf8').trimEnd()) || !notices.includes(`Go runtime and standard library: ${manifest.toolchain}`)) throw Error('Incomplete packaged notices');
  const webuiNotices=path.join(sourceRoot,'docs/licenses/WEBUI-NOTICES.txt');
  if(fs.existsSync(webuiNotices) && !notices.includes(fs.readFileSync(webuiNotices,'utf8').trim()))throw Error('Missing embedded frontend license notices');
  const instructions = fs.readFileSync(path.join(folder, 'licenses/SOURCE.txt'), 'utf8');
  if (!instructions.includes(record.sourceURL) || !instructions.includes(record.sourceSHA256)) throw Error('Missing source download instructions');
  return info;
}

export function checkPortableArchive({ archive, destination, source, sourceAsset, sourceRoot, executableSHA256, modules, acceptedRisks = [], kind = 'formal' }) {
  extractArchive(archive, destination, 'SWD');
  const folder = path.join(destination, 'SWD');
  const info = checkDelivery(folder, source, sourceAsset, sourceRoot, acceptedRisks, kind);
  if (sha256(path.join(folder, 'SWD.exe')) !== executableSHA256 || moduleIdentity(info.modules) !== moduleIdentity(modules)) throw Error('Release/binary identity mismatch');
  return info;
}

function compareRebuild(original, built) {
  if (moduleIdentity(original.modules) !== moduleIdentity(built.info.modules)) throw Error('Independent rebuild has different binary dependencies');
}

export function createRelease({ root, tag, outputDir, previousZip }) {
  if (process.platform !== 'win32') throw Error('Formal Portable packaging requires Windows');
  root = path.resolve(root); outputDir = path.resolve(outputDir);
  if (previousZip) previousZip = path.resolve(previousZip);
  const kind = process.env.GITHUB_ACTIONS === 'true' && process.env.SWD_RELEASE_KIND === 'formal' ? 'formal' : 'prerelease';
  const revision = cleanRevision(root, tag), names = releaseNames(tag);
  const outputs = [names.portable, names.portable + '.sha256', names.source, names.source + '.sha256', names.notes, names.manifest];
  for (const name of outputs) if (fs.existsSync(path.join(outputDir, name))) throw Error(`Output already exists: ${name}`);
  return withTemp(temp => {
    // A clean checkout excludes ignored local Go files or embedded assets too.
    const checkout = path.join(temp, 'checkout');
    run('git', ['clone', '--quiet', '--no-hardlinks', '--no-checkout', root, checkout], root);
    run('git', ['-c', 'core.autocrlf=false', 'checkout', '--quiet', '--detach', revision], checkout);
    // Product/tool tests belong to release-preflight and the workflow gates.
    // Packaging always checks the actual delivery below, without nesting suites.
    const results = path.join(temp, 'results'); fs.mkdirSync(results);
    console.log('Collecting complete corresponding source...');
    const source = createSource({ root: checkout, tag, outputDir: results });
    const bundle = extractSource(source.archive, path.join(temp, 'unpacked'));
    const deliveredSource = readJSON(path.join(bundle, 'source-manifest.json'));
    if (deliveredSource.tag !== tag || deliveredSource.revision !== revision || deliveredSource.toolchain !== source.manifest.toolchain) throw Error('Release/source version mismatch');
    const folder = path.join(temp, 'portable/SWD'), licenses = path.join(folder, 'licenses'); fs.mkdirSync(licenses, { recursive: true });
    const env = goEnv({ GOPROXY: pathToFileURL(path.join(bundle, 'proxy')).href, GOSUMDB: 'off', GONOPROXY: 'none', GONOSUMDB: 'none', GOPRIVATE: '', GOMODCACHE: path.join(temp, 'modules'), GOCACHE: path.join(temp, 'build') });
    console.log('Building pinned desktop executable...');
    runGo(['build', ...desktopBuildFlags({ kind, version: tag }), '-buildvcs=true', '-o', path.join(folder, 'SWD.exe'), desktopEntry], checkout, env);
    for (const name of ['LICENSE', 'LICENSE-MIT', 'LICENSING.md']) fs.copyFileSync(path.join(checkout, name), path.join(licenses, name));
    run('pwsh', ['-NoProfile', '-File', path.join(checkout, 'scripts/package-notices.ps1'), '-Executable', path.join(folder, 'SWD.exe'), '-Output', path.join(licenses, 'THIRD-PARTY-NOTICES.txt')], checkout, goEnv());
    const sourceAsset = { kind: 'source', name: names.source, sha256: source.sha256, bytes: fs.statSync(source.archive).size, url: assetURL(tag, names.source) };
    const record = { schemaVersion: 1, kind, tag, revision, sourceURL: sourceAsset.url, sourceSHA256: source.sha256, executableSHA256: sha256(path.join(folder, 'SWD.exe')), acceptedRisks: [] };
    writeJSON(path.join(licenses, 'SOURCE.json'), record);
    fs.writeFileSync(path.join(licenses, 'SOURCE.txt'), `Complete Corresponding Source / 完整对应源码\nVersion: ${tag}\nCommit: ${revision}\nDownload: ${sourceAsset.url}\nSHA256: ${source.sha256}\n\nDownload the source asset from the same official GitHub Release as this ZIP.\nThe automatic GitHub Source code ZIP/TAR is not a substitute. Extract the\nsource asset and follow BUILD.txt (recorded Go toolchain, Node.js 22+, pinned pnpm, tar).\nMirrors must retain notices and provide this matching source with equivalent\naccess. For offline redistribution supply the matching source archive too;\na network-only link is not an offline source-delivery plan. See LICENSING.md.\n`);
    const info = checkDelivery(folder, deliveredSource, sourceAsset, path.join(bundle, 'source'), [], kind);
    console.log('Rebuilding independently from delivered source with fresh caches...');
    const built = rebuild({ bundle, output: path.join(temp, 'rebuilt.exe') }); compareRebuild(info, built);
    const zip = path.join(results, names.portable);
    run('pwsh', ['-NoProfile', '-File', path.join(checkout, 'scripts/archive-portable.ps1'), '-Folder', folder, '-Zip', zip], checkout);
    fs.writeFileSync(zip + '.sha256', `${sha256(zip)}  ${names.portable}\n`);
    console.log('Checking packaged ZIP identity and source binding...');
    checkPortableArchive({ archive: zip, destination: path.join(temp, 'packaged'), source: deliveredSource, sourceAsset, sourceRoot: path.join(bundle, 'source'), executableSHA256: record.executableSHA256, modules: info.modules, kind });
    console.log('Checking actual Portable ZIP in an isolated consent-gated process...');
    // Retain diagnostics in the original repository, outside both temporary roots.
    run('pwsh', ['-NoProfile', '-File', path.join(checkout, 'scripts/test-portable.ps1'), '-Zip', zip, '-EvidenceDir', path.join(root, 'artifacts/portable-smoke')], checkout, {}, { stdio: 'inherit' });
    if (previousZip) run('pwsh', ['-NoProfile', '-File', path.join(checkout, 'scripts/test-portable-upgrade.ps1'), '-PreviousZip', previousZip, '-Zip', zip, '-EvidenceDir', path.join(root, 'artifacts/portable-upgrade')], checkout, {}, { stdio: 'inherit' });
    const portableAsset = { kind: 'portable', name: names.portable, sha256: sha256(zip), bytes: fs.statSync(zip).size, url: assetURL(tag, names.portable) };
    fs.writeFileSync(zip + '.sha256', `${portableAsset.sha256}  ${names.portable}\n`);
    const manifest = { schemaVersion: 1, kind, repository, tag, revision, target: source.manifest.target, toolchain: source.manifest.toolchain, executableSHA256: record.executableSHA256, modules: info.modules, acceptedRisks: [], independentRebuild: { verified: true, executableSHA256: built.executableSHA256, bitReproducible: false }, assets: [portableAsset, sourceAsset] };
    checkReleaseManifest(manifest);
    writeJSON(path.join(results, names.manifest), manifest);
    const notesFile = path.join(checkout, 'docs', 'releases', tag + '.md');
    const versionNotes = fs.existsSync(notesFile) ? fs.readFileSync(notesFile, 'utf8') : '';
    fs.writeFileSync(path.join(results, names.notes), renderReleaseNotes(manifest, versionNotes, process.env.SWD_BUILD_RUN_URL));
    if (cleanRevision(root, tag) !== revision || cleanRevision(checkout, tag) !== revision) throw Error('Release inputs changed during packaging');
    fs.mkdirSync(outputDir, { recursive: true });
    for (const name of outputs) fs.copyFileSync(path.join(results, name), path.join(outputDir, name), fs.constants.COPYFILE_EXCL);
    return manifest;
  });
}

export function verifyRelease({ manifest, directory }) {
  checkReleaseManifest(manifest); directory = path.resolve(directory);
  for (const a of manifest.assets) {
    const file = path.join(directory, a.name);
    if (fs.statSync(file).size !== a.bytes || sha256(file) !== a.sha256) throw Error(`Release asset checksum mismatch: ${a.name}`);
  }
  return withTemp(temp => {
    const sourceAsset = manifest.assets.find(a => a.kind === 'source');
    const bundle = extractSource(path.join(directory, sourceAsset.name), path.join(temp, 'source'));
    const source = readJSON(path.join(bundle, 'source-manifest.json'));
    if (source.tag !== manifest.tag || source.revision !== manifest.revision || source.toolchain !== manifest.toolchain) throw Error('Release/source version mismatch');
    const info = checkPortableArchive({ archive: path.join(directory, manifest.assets.find(a => a.kind === 'portable').name), destination: path.join(temp, 'portable'), source, sourceAsset, sourceRoot: path.join(bundle, 'source'), executableSHA256: manifest.executableSHA256, modules: manifest.modules, acceptedRisks: manifest.acceptedRisks, kind: manifest.kind });
    const built = rebuild({ bundle, output: path.join(temp, 'rebuilt.exe') }); compareRebuild(info, built);
    return { tag: manifest.tag, revision: manifest.revision, verified: true, executableSHA256: manifest.executableSHA256 };
  });
}

async function downloadAsset(a, directory, fetcher) {
  console.log(`Checking public ${a.kind} asset...`);
  const response = await fetcher(a.url, { signal: AbortSignal.timeout(600000) });
  if (!response.ok || response.status !== 200 || !response.body) throw Error(`Public ${a.kind} asset is unavailable (HTTP ${response.status})`);
  const file = path.join(directory, a.name);
  await pipeline(Readable.fromWeb(response.body), fs.createWriteStream(file, { flags: 'wx' }));
  if (fs.statSync(file).size !== a.bytes || sha256(file) !== a.sha256) throw Error(`Downloaded ${a.kind} asset differs from release manifest`);
  return file;
}

export async function downloadPreviousPortable({ tag, directory, fetcher = fetch }) {
  if (!versionTag.test(tag)) throw Error('Invalid previous release tag');
  const response = await fetcher(assetURL(tag, releaseNames(tag).manifest), { signal: AbortSignal.timeout(60000) });
  if (!response.ok || response.status !== 200) throw Error(`Previous release manifest is unavailable (HTTP ${response.status})`);
  const manifest = checkReleaseManifest(await response.json());
  if (manifest.tag !== tag) throw Error('Previous release manifest has a different tag');
  const a = manifest.assets.find(asset => asset.kind === 'portable');
  const checksum = await fetcher(a.url + '.sha256', { signal: AbortSignal.timeout(60000) });
  if (!checksum.ok || checksum.status !== 200 || (await checksum.text()).trim() !== `${a.sha256}  ${a.name}`) throw Error('Previous portable checksum is unavailable or differs');
  directory = path.resolve(directory); fs.mkdirSync(directory, { recursive: true });
  const file = path.join(directory, a.name), checksumFile = file + '.sha256', text = `${a.sha256}  ${a.name}\n`;
  if (fs.existsSync(file)) {
    if (fs.statSync(file).size !== a.bytes || sha256(file) !== a.sha256) throw Error('Existing previous portable differs from release manifest');
  } else {
    await withTemp(async temp => {
      const downloaded = await downloadAsset(a, temp, fetcher);
      fs.copyFileSync(downloaded, file, fs.constants.COPYFILE_EXCL);
    });
  }
  if (fs.existsSync(checksumFile)) {
    if (fs.readFileSync(checksumFile, 'utf8').trim() !== text.trim()) throw Error('Existing previous portable checksum differs');
  } else fs.writeFileSync(checksumFile, text, { flag: 'wx' });
  return file;
}

export async function downloadAssets(manifest, directory, fetcher = fetch) {
  checkReleaseManifest(manifest);
  for (const a of manifest.assets) await downloadAsset(a, directory, fetcher);
  console.log('Checking public checksums and manifest...');
  for (const a of manifest.assets) {
    const response = await fetcher(a.url + '.sha256', { signal: AbortSignal.timeout(60000) });
    if (!response.ok || response.status !== 200 || (await response.text()).trim() !== `${a.sha256}  ${a.name}`) throw Error(`Public ${a.kind} checksum is unavailable or differs`);
  }
  const response = await fetcher(assetURL(manifest.tag, releaseNames(manifest.tag).manifest), { signal: AbortSignal.timeout(60000) });
  if (!response.ok || response.status !== 200) throw Error(`Public release manifest is unavailable (HTTP ${response.status})`);
  let published;
  try { published = await response.json(); } catch { throw Error('Public release manifest is not valid JSON'); }
  if (JSON.stringify(published) !== JSON.stringify(manifest)) throw Error('Public release manifest differs from the verified delivery');
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const [command, ...rest] = process.argv.slice(2); const a = {};
    for (let i = 0; i < rest.length; i += 2) { if (!rest[i].startsWith('--') || !rest[i + 1]) throw Error('Expected --name value pairs'); a[rest[i].slice(2)] = rest[i + 1]; }
    if (command === 'create') console.log(JSON.stringify(createRelease({ root: a.root ?? '.', tag: a.tag, outputDir: a.output ?? 'artifacts', previousZip: a['previous-portable'] })));
    else if (command === 'verify') console.log(JSON.stringify(verifyRelease({ manifest: readJSON(a.manifest), directory: a.directory ?? path.dirname(path.resolve(a.manifest)) })));
    else if (command === 'verify-published') await withTemp(async temp => { const manifest = readJSON(a.manifest); await downloadAssets(manifest, temp); console.log(JSON.stringify(verifyRelease({ manifest, directory: temp }))); });
    else if (command === 'verify-published-assets') await withTemp(async temp => { const manifest = readJSON(a.manifest); await downloadAssets(manifest, temp); console.log(JSON.stringify({ tag: manifest.tag, revision: manifest.revision, verifiedAssets: true })); });
    else if (command === 'download-previous') console.log(await downloadPreviousPortable({ tag: a.tag, directory: a.output ?? 'artifacts/upgrade-baseline' }));
    else throw Error('Use create --tag vX.Y.Z [--output artifacts], verify --manifest FILE [--directory DIR], verify-published --manifest FILE, verify-published-assets --manifest FILE, or download-previous --tag vX.Y.Z [--output DIR]');
  } catch (e) { console.error(e.message); process.exitCode = 1; }
}
