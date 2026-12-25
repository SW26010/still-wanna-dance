// SPDX-License-Identifier: GPL-3.0-only
// Local preparation/verification only. Actions publishes the verified artifacts.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { Readable } from 'node:stream';
import { pipeline } from 'node:stream/promises';
import { run, goEnv, sha256, readJSON, writeJSON, filesUnder, withTemp, cleanRevision, createSource, extractSource, extractArchive, executableInfo, checkExecutable, buildPanel, rebuildVariants, desktopEntry, desktopBuildFlags, standard, withMihomo, variants } from './release-source.mjs';
import { matchesRepository, repository, repositoryId, publicRepository } from './repository.mjs';
import { validateNotices } from './release-notices.mjs';
import { assetTag, checkBuildMetadata, isFastPrerelease, releaseKind, versionTag } from './build-info.mjs';
import { mihomoPatch, runGo } from './go-patches.mjs';

export const assetURL = (tag, name, project = repository) => `https://github.com/${project}/releases/download/${encodeURIComponent(tag)}/${encodeURIComponent(name)}`;
export function releaseNames(tag) {
  const base = `still-wanna-dance-${assetTag(tag)}`;
  const zips = Object.fromEntries(variants.map(({ kind }) => [kind, `${base}-windows-amd64-${kind}.zip`]));
  return { ...zips, source: base + '-corresponding-source.tar.gz', manifest: base + '-release.json', notes: base + '-release-notes.md' };
}
export function releaseFiles(tag) {
  const names = releaseNames(tag);
  const downloads = [...variants.map(v => names[v.kind]), names.source];
  return [...downloads.flatMap(name => [name, name + '.sha256']), names.manifest];
}
// Earlier releases bound their sole binary at the top level.
function portableBuilds(manifest) {
  return (manifest.schemaVersion === 1 ? [standard] : variants).map(variant => {
    const asset = manifest.assets.find(a => a.kind === variant.kind);
    return { variant, asset, evidence: manifest.schemaVersion === 1 ? manifest : asset };
  });
}
export function releaseSubjects(manifest) {
  checkReleaseManifest(manifest);
  if (manifest.schemaVersion === 1) throw Error('Both desktop variants are required for publication');
  return portableBuilds(manifest).flatMap(({ asset }) => [
    `${asset.sha256}  ${asset.name}`,
    `${asset.executableSHA256}  ${asset.kind}/SWD.exe`,
    ...(asset.panelSHA256 ? [`${asset.panelSHA256}  ${asset.kind}/runtime/steamvr/SWD-VR.exe`] : []),
  ]).join('\n') + '\n';
}
// Retained only to verify existing artifacts; new releases have no accepted go-lzo risk.
const legacyAcceptedRisk = { module: 'github.com/rasky/go-lzo', version: 'v0.0.0-20200203143853-96a758eda86e', status: 'accepted-nonblocking', acceptedOn: '2026-10-12', evidence: 'source/docs/issue-30-license-audit.md' };
export function renderReleaseNotes({ kind, tag, revision, assets, repository }, versionNotes = '', buildRunURL) {
  const portable = assets.find(asset => asset.kind === 'portable');
  const full = assets.find(asset => asset.kind === withMihomo.kind);
  const source = assets.find(asset => asset.kind === 'source');
  const docs = `https://github.com/${repository}/blob/${revision}`;
  const links = [`[校验文件与验证来源](${docs}/docs/verify-download.md)`];
  if (buildRunURL) links.push(`[查看发布验证](${buildRunURL})`);
  links.push(`[完整对应源码](${source.url})`, `[许可说明](${docs}/LICENSING.md)`);
  const downloads = full ? [
    `[下载默认版](${portable.url})　支持直连和外部 SOCKS5 两种上游。`,
    `[下载内置 Mihomo 版](${full.url})　还支持配置 Mihomo（Clash）上游。`,
    'Windows 64 位便携包，下载解压后即可运行，免安装。',
  ].join('\\\n') : `[下载 Windows 64 位便携版](${portable.url})，解压后运行 \`SWD/SWD.exe\`。`;
  const warning = isFastPrerelease({ kind, tag })
    ? '预发布版未经完整测试，可能出现意外问题。'
    : '这是候选版，仍可能出现意外问题。';
  const sections = [
    versionNotes.trim(),
    kind === 'prerelease' ? `> ${warning}试用前请先备份配置和数据库。` : '## 下载',
    downloads,
    links.join(' · '),
  ];
  return sections.filter(Boolean).join('\n\n') + '\n';
}

// Only called after the public release and all downloads have been verified.
export function renderReleaseSummary(manifest, attestationURL, previousTag) {
  const { tag, kind, revision, repository } = manifest;
  const repo = `https://github.com/${repository}`;
  return [
    `## [SWD ${tag}](${repo}/releases/tag/${tag}) 发布验证`,
    `${kind === 'formal' ? '正式版' : '预发布版'} · [源码提交 \`${revision.slice(0, 12)}\`](${repo}/commit/${revision}) · [构建来源证明](${attestationURL}) · [如何校验](${repo}/blob/${revision}/docs/verify-download.md)`,
    isFastPrerelease(manifest)
      ? '- 快速预发布跳过了工具、产品和竞态检查。'
      : '- 工具、完整产品测试和六组竞态检查均已通过。',
    manifest.schemaVersion >= 3
      ? '- 仓库检查、WebUI 构建比对、对应源码的 Go 离线重建和便携包启动验证均已通过。'
      : '- 仓库检查、对应源码离线重建和便携包启动验证均已通过。',
    ...(manifest.schemaVersion >= 4 ? ['- 已从归档的 SDK 和面板源码离线重建 SteamVR 面板。'] : []),
    previousTag ? `- 已验证从 ${previousTag} 覆盖升级。` : '- 本次未验证跨版本升级。',
    ...(manifest.schemaVersion >= 2 ? ['- 已验证两个版本共用配置并保留加密节点。'] : []),
    '- 已确认发布标签和附件已锁定，全部公开附件均已下载并核对。',
    ...portableBuilds(manifest).flatMap(({ variant, asset, evidence }) => [
      '', `### ${variant.withMihomo ? '内置 Mihomo 版' : '默认版'}`,
      '', `**${asset.name}** 的 SHA256`, '', '```', asset.sha256, '```',
      '', '**SWD.exe** 的 SHA256', '', '```', evidence.executableSHA256, '```', '',
      ...(asset.panelSHA256 ? ['**SWD-VR.exe** 的 SHA256', '', '```', asset.panelSHA256, '```', ''] : []),
    ]),
  ].join('\n');
}

const moduleIdentity = modules => JSON.stringify([...modules].map(m => [m.path, m.version, m.sum, m.patchSHA256]).sort((a, b) => a[0].localeCompare(b[0])));

export function checkReleaseManifest(m) {
  const legacy = m.schemaVersion === 1;
  const risks = JSON.stringify(m.acceptedRisks);
  // V1 used 'formal' for all packaged builds, including v1.0.0-rc.1 and rc.2.
  if (![1, 2, 3, 4].includes(m.schemaVersion) || !['formal', 'prerelease'].includes(m.kind) || !matchesRepository(m) || !versionTag.test(m.tag) || (!legacy && m.kind === 'formal' && releaseKind(m.tag) !== 'formal') || !/^[a-f0-9]{40}$/.test(m.revision) || m.target !== 'windows/amd64' || !/^go\d+\.\d+/.test(m.toolchain) || (risks !== '[]' && !(legacy && risks === JSON.stringify([legacyAcceptedRisk])))) throw Error('Invalid formal release identity');
  const names = releaseNames(m.tag);
  const kinds = legacy ? ['portable', 'source'] : [...variants.map(v => v.kind), 'source'];
  if (!Array.isArray(m.assets) || m.assets.length !== kinds.length) throw Error('Missing portable or corresponding source');
  for (const kind of kinds) {
    const a = m.assets.find(a => a.kind === kind);
    if (!a || a.name !== names[kind] || a.url !== assetURL(m.tag, a.name, m.repository) || !/^[a-f0-9]{64}$/.test(a.sha256) || !Number.isSafeInteger(a.bytes) || a.bytes < 1) throw Error(`Invalid ${kind} asset`);
  }
  const executables = new Set(), archives = new Set();
  const standardAsset = m.assets.find(asset => asset.kind === standard.kind);
  for (const { variant, asset, evidence } of portableBuilds(m)) {
    const rebuild = m.schemaVersion >= 3 ? evidence.sourceRebuild : evidence.independentRebuild;
    if (!/^[a-f0-9]{64}$/.test(evidence.executableSHA256) || !Array.isArray(evidence.modules) || rebuild?.verified !== true || rebuild?.bitReproducible !== false || !/^[a-f0-9]{64}$/.test(rebuild?.executableSHA256)) throw Error('Missing source rebuild evidence');
    if (m.schemaVersion >= 4) {
      const hashes = [asset.panelSHA256, rebuild.panelSHA256];
      if (asset.panelSHA256 !== standardAsset.panelSHA256 ||
          rebuild.panelSHA256 !== standardAsset.sourceRebuild.panelSHA256 ||
          !hashes.every(hash => /^[a-f0-9]{64}$/.test(hash))) {
        throw Error('Missing or inconsistent SteamVR panel evidence');
      }
    }
    if (!legacy && (asset.withMihomo !== variant.withMihomo || asset.modules.some(mod => mod.path === mihomoPatch.module) !== variant.withMihomo)) throw Error('Portable variant mismatch');
    if (executables.has(evidence.executableSHA256) || archives.has(asset.sha256)) throw Error('Duplicate desktop delivery');
    executables.add(evidence.executableSHA256);
    archives.add(asset.sha256);
  }
  return m;
}

export function checkDelivery(folder, manifest, sourceAsset, sourceRoot, acceptedRisks = [], kind = 'formal', variant = standard) {
  const info = executableInfo(path.join(folder, 'SWD.exe'));
  checkExecutable(info, manifest, true, variant);
  validateNotices(sourceRoot, info.modules);
  const expected = readJSON(fileURLToPath(new URL('./portable-files.json', import.meta.url)));
  if (manifest.schemaVersion >= 4) expected.push(...readJSON(path.join(sourceRoot, 'cmd/swd-vr/portable-files.json')));
  if (JSON.stringify(filesUnder(folder)) !== JSON.stringify(expected.sort())) throw Error('Unexpected Portable layout or missing legal/source files');
  const record = readJSON(path.join(folder, 'licenses/SOURCE.json'));
  if (manifest.schemaVersion >= 4 && record.panelSHA256 !== sha256(path.join(folder, 'runtime/steamvr/SWD-VR.exe'))) throw Error('Portable panel identity mismatch');
  if (manifest.schemaVersion >= 2 && (record.schemaVersion !== manifest.schemaVersion || record.withMihomo !== variant.withMihomo)) throw Error('Portable/source variant mismatch');
  if (record.repositoryId !== manifest.repositoryId || record.kind !== kind || record.tag !== manifest.tag || record.revision !== manifest.revision || record.sourceSHA256 !== sourceAsset.sha256 || record.sourceURL !== assetURL(manifest.tag, sourceAsset.name, manifest.repository) || record.executableSHA256 !== sha256(path.join(folder, 'SWD.exe')) || JSON.stringify(record.acceptedRisks) !== JSON.stringify(acceptedRisks)) throw Error('Portable/source identity mismatch');
  // Windows packaging/verification also exercises the runtime diagnostic, before any app startup.
  // Other hosts still inspect real EXE VCS/module settings above, without executing foreign code.
  if (process.platform === 'win32') {
    checkBuildMetadata(JSON.parse(run(path.join(folder, 'SWD.exe'), ['-build-info'])), { kind, version: manifest.tag, revision: manifest.revision, dirty: false, toolchain: manifest.toolchain, target: manifest.target, withMihomo: record.withMihomo });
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

export function checkPortableArchive({ archive, destination, source, sourceAsset, sourceRoot, executableSHA256, panelSHA256, modules, acceptedRisks = [], kind = 'formal', variant = standard }) {
  extractArchive(archive, destination, 'SWD');
  const folder = path.join(destination, 'SWD');
  const info = checkDelivery(folder, source, sourceAsset, sourceRoot, acceptedRisks, kind, variant);
  if (sha256(path.join(folder, 'SWD.exe')) !== executableSHA256 || moduleIdentity(info.modules) !== moduleIdentity(modules)) throw Error('Release/binary identity mismatch');
  if (source.schemaVersion >= 4 && panelSHA256 !== sha256(path.join(folder, 'runtime/steamvr/SWD-VR.exe'))) throw Error('Release/panel identity mismatch');
  return info;
}

function checkPanelNotices(packaged, rebuilt) {
  for (const file of fs.readdirSync(path.join(rebuilt, 'licenses'))) {
    if (sha256(path.join(packaged, 'licenses', file)) !== sha256(path.join(rebuilt, 'licenses', file))) {
      throw Error('Delivered SteamVR notice differs from source: ' + file);
    }
  }
}

function compareRebuild(original, built) {
  if (moduleIdentity(original.modules) !== moduleIdentity(built.info.modules)) throw Error('Source rebuild has different binary dependencies');
}

export function createRelease({ root, tag, outputDir, previousZip }) {
  if (process.platform !== 'win32') throw Error('Formal Portable packaging requires Windows');
  root = path.resolve(root); outputDir = path.resolve(outputDir);
  if (previousZip) previousZip = path.resolve(previousZip);
  const kind = process.env.GITHUB_ACTIONS === 'true' && process.env.SWD_RELEASE_KIND === 'formal' ? 'formal' : 'prerelease';
  const revision = cleanRevision(root, tag), names = releaseNames(tag);
  const outputs = [...releaseFiles(tag), names.notes];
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
    if (deliveredSource.schemaVersion !== 4 || deliveredSource.repositoryId !== repositoryId || deliveredSource.repository !== repository || deliveredSource.tag !== tag || deliveredSource.revision !== revision || deliveredSource.toolchain !== source.manifest.toolchain) throw Error('Release/source version mismatch');
    const sourceAsset = { kind: 'source', name: names.source, sha256: source.sha256, bytes: fs.statSync(source.archive).size, url: assetURL(tag, names.source) };
    const env = goEnv({ GOPROXY: pathToFileURL(path.join(bundle, 'proxy')).href, GOSUMDB: 'off', GONOPROXY: 'none', GONOSUMDB: 'none', GOPRIVATE: '', GOMODCACHE: path.join(temp, 'modules'), GOCACHE: path.join(temp, 'build') });
    const sourceRoot = path.join(bundle, 'source');
    const panelStage = path.join(temp, 'panel-stage');
    const panelSHA256 = buildPanel(checkout, path.join(bundle, 'native'), panelStage, path.join(temp, 'native-build'));
    const packagedExe = variant => path.join(temp, 'packaged', variant.kind, 'SWD', 'SWD.exe');
    const packages = variants.map(variant => {
      const folder = path.join(temp, variant.kind, 'SWD'), licenses = path.join(folder, 'licenses');
      fs.mkdirSync(licenses, { recursive: true });
      const exe = path.join(folder, 'SWD.exe');
      console.log(`Building ${variant.kind}...`);
      runGo(['build', ...desktopBuildFlags({ kind, version: tag }, variant), '-buildvcs=true', '-o', exe, desktopEntry], checkout, env);
      for (const name of ['LICENSE', 'LICENSE-MIT', 'LICENSING.md']) fs.copyFileSync(path.join(checkout, name), path.join(licenses, name));
      run('pwsh', ['-NoProfile', '-File', path.join(checkout, 'scripts/package-notices.ps1'), '-Executable', exe, '-Output', path.join(licenses, 'THIRD-PARTY-NOTICES.txt')], checkout, goEnv());
      fs.cpSync(panelStage, folder, { recursive: true });
      const record = { panelSHA256, schemaVersion: deliveredSource.schemaVersion, kind, repositoryId, tag, revision, withMihomo: variant.withMihomo, sourceURL: sourceAsset.url, sourceSHA256: source.sha256, executableSHA256: sha256(exe), acceptedRisks: [] };
      writeJSON(path.join(licenses, 'SOURCE.json'), record);
      fs.writeFileSync(path.join(licenses, 'SOURCE.txt'), `Complete Corresponding Source / 完整对应源码\nVersion: ${tag}\nCommit: ${revision}\nBuild: ${variant.kind}\nDownload: ${sourceAsset.url}\nSHA256: ${source.sha256}\n\nDownload the source asset from the same official GitHub Release as this ZIP.\nThe automatic GitHub Source code ZIP/TAR is not a substitute. Extract the\nsource asset and follow BUILD.txt for both editions. Rebuilding the Go programs\nuses the embedded web assets. Editing the frontend requires pnpm and network access.\nMirrors must retain notices and provide this matching source with equivalent\naccess. For offline redistribution supply the matching source archive too;\na network-only link is not an offline source-delivery plan. See LICENSING.md.\n`);
      const info = checkDelivery(folder, deliveredSource, sourceAsset, sourceRoot, [], kind, variant);
      const name = names[variant.kind], zip = path.join(results, name);
      run('pwsh', ['-NoProfile', '-File', path.join(checkout, 'scripts/archive-portable.ps1'), '-Folder', folder, '-Zip', zip], checkout);
      const asset = { kind: variant.kind, name, sha256: sha256(zip), bytes: fs.statSync(zip).size, url: assetURL(tag, name), withMihomo: variant.withMihomo, executableSHA256: record.executableSHA256, modules: info.modules, panelSHA256 };
      fs.writeFileSync(zip + '.sha256', `${asset.sha256}  ${name}\n`);
      console.log(`Checking ${name} and its binding to the corresponding source...`);
      checkPortableArchive({ archive: zip, destination: path.join(temp, 'packaged', variant.kind), source: deliveredSource, sourceAsset, sourceRoot, executableSHA256: asset.executableSHA256, panelSHA256, modules: asset.modules, kind, variant });
      return { variant, asset, info, zip };
    });
    console.log('Rebuilding both variants from delivered source with a fresh module cache and this build’s Go compilation cache...');
    const panelRebuild = path.join(temp, 'panel-rebuilt');
    const rebuiltPanelSHA256 = buildPanel(sourceRoot, path.join(bundle, 'native'), panelRebuild, path.join(temp, 'native-rebuild'));
    const rebuilt = rebuildVariants(bundle, packages.map(({ variant }) => ({ variant, output: path.join(temp, variant.kind + '-rebuilt.exe') })), env.GOCACHE);
    for (const [i, { variant, asset, info, zip }] of packages.entries()) {
      compareRebuild(info, rebuilt[i]);
      checkPanelNotices(path.dirname(packagedExe(variant)), panelRebuild);
      asset.sourceRebuild = { verified: true, panelSHA256: rebuiltPanelSHA256, executableSHA256: rebuilt[i].executableSHA256, bitReproducible: false };
      console.log(`Checking ${asset.name} in an isolated consent-gated process...`);
      const checkZip = (script, evidence, args = []) => run('pwsh', ['-NoProfile', '-File', path.join(checkout, 'scripts', script), ...args, '-Zip', zip, '-EvidenceDir', path.join(root, 'artifacts', evidence, variant.kind)], checkout, {}, { stdio: 'inherit' });
      checkZip('test-portable.ps1', 'portable-smoke');
      if (previousZip) checkZip('test-portable-upgrade.ps1', 'portable-upgrade', ['-PreviousZip', previousZip]);
    }
    console.log('Switching between the verified executables with a shared temporary configuration...');
    runGo(['test', '-tags=' + standard.tags, './internal/console', '-run=^TestPortableVariantSwitch$', '-count=1', '-v'], checkout, goEnv({
      SWD_STANDARD_EXE: packagedExe(standard), SWD_MIHOMO_EXE: packagedExe(withMihomo), SWD_VARIANT_VERSION: tag,
    }), { stdio: 'inherit' });
    const manifest = { schemaVersion: deliveredSource.schemaVersion, kind, repository, repositoryId, tag, revision, target: source.manifest.target, toolchain: source.manifest.toolchain, acceptedRisks: [], assets: [...packages.map(p => p.asset), sourceAsset] };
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
    if (source.schemaVersion !== manifest.schemaVersion || source.repositoryId !== manifest.repositoryId || source.repository !== manifest.repository || source.tag !== manifest.tag || source.revision !== manifest.revision || source.toolchain !== manifest.toolchain) throw Error('Release/source version mismatch');
    const builds = portableBuilds(manifest);
    const originals = builds.map(({ variant, asset, evidence }) => checkPortableArchive({
      archive: path.join(directory, asset.name), destination: path.join(temp, variant.kind), source, sourceAsset,
      sourceRoot: path.join(bundle, 'source'), executableSHA256: evidence.executableSHA256, panelSHA256: asset.panelSHA256, modules: evidence.modules,
      acceptedRisks: manifest.acceptedRisks, kind: manifest.kind, variant,
    }));
    const rebuildPanelHere = source.schemaVersion >= 4 && process.platform === 'win32';
    if (rebuildPanelHere) {
      const panelStage = path.join(temp, 'panel-stage');
      buildPanel(path.join(bundle, 'source'), path.join(bundle, 'native'), panelStage, path.join(temp, 'native-build'));
      for (const { variant } of builds) checkPanelNotices(path.join(temp, variant.kind, 'SWD'), panelStage);
    }
    const rebuilt = rebuildVariants(bundle, builds.map(({ variant }) => ({ variant, output: path.join(temp, variant.kind + '-rebuilt.exe') })));
    originals.forEach((info, index) => compareRebuild(info, rebuilt[index]));
    const hashes = Object.fromEntries(builds.map(({ asset, evidence }) => [asset.name, evidence.executableSHA256]));
    return { tag: manifest.tag, revision: manifest.revision, verified: true, ...(source.schemaVersion >= 4 ? { panelRebuilt: rebuildPanelHere } : {}), executableSHA256: manifest.schemaVersion === 1 ? manifest.executableSHA256 : hashes };
  });
}

async function downloadAsset(a, url, directory, fetcher) {
  console.log(`Checking public ${a.kind} asset...`);
  const response = await fetcher(url, { signal: AbortSignal.timeout(600000) });
  if (!response.ok || response.status !== 200 || !response.body) throw Error(`Public ${a.kind} asset is unavailable (HTTP ${response.status})`);
  const file = path.join(directory, a.name);
  await pipeline(Readable.fromWeb(response.body), fs.createWriteStream(file, { flags: 'wx' }));
  if (fs.statSync(file).size !== a.bytes || sha256(file) !== a.sha256) throw Error(`Downloaded ${a.kind} asset differs from release manifest`);
  return file;
}

export async function downloadPreviousPortable({ tag, directory, fetcher = fetch }) {
  if (!versionTag.test(tag)) throw Error('Invalid previous release tag');
  const current = await publicRepository(fetcher);
  const response = await fetcher(assetURL(tag, releaseNames(tag).manifest, current), { signal: AbortSignal.timeout(60000) });
  if (!response.ok || response.status !== 200) throw Error(`Previous release manifest is unavailable (HTTP ${response.status})`);
  const manifest = checkReleaseManifest(await response.json());
  if (manifest.tag !== tag) throw Error('Previous release manifest has a different tag');
  const a = manifest.assets.find(asset => asset.kind === 'portable');
  const url = assetURL(tag, a.name, current);
  const checksum = await fetcher(url + '.sha256', { signal: AbortSignal.timeout(60000) });
  if (!checksum.ok || checksum.status !== 200 || (await checksum.text()).trim() !== `${a.sha256}  ${a.name}`) throw Error('Previous portable checksum is unavailable or differs');
  directory = path.resolve(directory); fs.mkdirSync(directory, { recursive: true });
  const file = path.join(directory, a.name), checksumFile = file + '.sha256', text = `${a.sha256}  ${a.name}\n`;
  if (fs.existsSync(file)) {
    if (fs.statSync(file).size !== a.bytes || sha256(file) !== a.sha256) throw Error('Existing previous portable differs from release manifest');
  } else {
    await withTemp(async temp => {
      const downloaded = await downloadAsset(a, url, temp, fetcher);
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
  const current = await publicRepository(fetcher);
  const url = name => assetURL(manifest.tag, name, current);
  for (const a of manifest.assets) await downloadAsset(a, url(a.name), directory, fetcher);
  console.log('Checking public checksums and manifest...');
  for (const a of manifest.assets) {
    const response = await fetcher(url(a.name) + '.sha256', { signal: AbortSignal.timeout(60000) });
    if (!response.ok || response.status !== 200 || (await response.text()).trim() !== `${a.sha256}  ${a.name}`) throw Error(`Public ${a.kind} checksum is unavailable or differs`);
  }
  const response = await fetcher(url(releaseNames(manifest.tag).manifest), { signal: AbortSignal.timeout(60000) });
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
