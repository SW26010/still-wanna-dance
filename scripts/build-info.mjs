import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

// The Git tag prefix is not part of the SemVer version.
const number = '(?:0|[1-9][0-9]*)';
const identifier = '(?:' + number + '|[0-9]*[A-Za-z-][0-9A-Za-z-]*)';
export const versionTag = new RegExp('^v(' + [number, number, number].join('\\.') +
  ')(?:-(' + identifier + '(?:\\.' + identifier + ')*))?(?:\\+[0-9A-Za-z-]+(?:\\.[0-9A-Za-z-]+)*)?$');

export function releaseKind(tag) {
  const match = versionTag.exec(tag);
  if (!match) throw Error('Expected a version tag such as v1.2.3 or v1.2.3-rc.1');
  return match[2] ? 'prerelease' : 'formal';
}

// Keep build metadata in the tag and binary. Use a filename-safe separator
// which cannot occur in a SemVer identifier.
export const assetTag = tag => tag.replace('+', '_');

// Release candidates keep their prerelease identity but require the stable test suite.
export function isFastPrerelease({ kind, tag }) {
  return kind === 'prerelease' && !/^rc\.\d+$/.test(versionTag.exec(tag)?.[2]);
}

function validateVersion(version, kind) {
  if (kind === 'development' && !/^v?\d+\.\d+\.\d+/.test(version)) {
    if (!/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/.test(version)) throw Error('Invalid executable version label');
    return;
  }
  if (releaseKind(version) === 'prerelease' && kind === 'formal') throw Error('A stable release requires a suffix-free tag');
}

export function localVersion(version, suffix, cwd = process.cwd()) {
  if (!version) {
    const git = args => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim();
    const tags = git(['tag', '--list', 'v[0-9]*']).split(/\r?\n/).filter(tag => versionTag.test(tag));
    const nearest = tags.length && git(['describe', '--first-parent', '--tags', '--abbrev=0', '--always',
      ...tags.flatMap(tag => ['--match', tag]), 'HEAD']);
    version = nearest && versionTag.test(nearest) ? nearest : 'dev';
  }
  if (suffix) {
    const [label, metadata] = version.split('+');
    const candidate = label.split('-')[0] + '-' + suffix + (metadata ? '+' + metadata : '');
    if (!versionTag.test(version) || suffix.includes('+') || !versionTag.test(candidate)) throw Error('A suffix requires a version tag and valid prerelease identifiers');
    version = candidate;
  }
  validateVersion(version, 'development');
  return version;
}

export function validRepositoryName(name) {
  return typeof name === 'string' && /^[A-Za-z0-9-]+\/(?!\.{1,2}$)[\w.-]+$/.test(name);
}

export function identityFlags({ kind = 'development', version = 'dev', builtAtUtc = new Date().toISOString(), revision = '', repository = '' } = {}) {
  if (!['development', 'formal', 'prerelease', 'rebuild'].includes(kind) || !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/.test(builtAtUtc)) throw Error('Invalid executable build identity');
  validateVersion(version, kind);
  if ((kind === 'rebuild' && !/^[a-f0-9]{40}$/.test(revision)) || (kind !== 'rebuild' && revision !== '')) throw Error('Only source rebuilds supply the recorded source revision');
  if (repository && !validRepositoryName(repository)) throw Error('Invalid build repository');
  return Object.entries({ Kind: kind, Version: version, BuiltAtUTC: builtAtUtc, SourceRevision: revision, Repository: repository }).filter(([, value]) => value).map(([key, value]) => `-X still-wanna-dance/internal/buildinfo.${key}=${value}`).join(' ');
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  if (process.argv[2] === '--check-tag') releaseKind(process.argv[3]);
  else console.log(localVersion(...process.argv.slice(2)));
}

export function checkBuildMetadata(metadata, expected) {
  if (expected.withMihomo !== undefined && metadata.withMihomo !== expected.withMihomo) throw Error('Executable build identity mismatch: withMihomo');
  for (const key of ['kind', 'version', 'revision', 'dirty', 'target', 'toolchain']) {
    if (metadata[key] !== expected[key]) throw Error(`Executable build identity mismatch: ${key}`);
  }
  if (!/^\d{4}-\d\d-\d\dT.*Z$/.test(metadata.builtAtUtc) || !Number.isFinite(Date.parse(metadata.builtAtUtc))) throw Error('Missing executable build time');
  return metadata;
}
