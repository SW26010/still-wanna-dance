import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

// Canonical vMAJOR.MINOR.PATCH with an optional SemVer prerelease suffix.
const number = '(?:0|[1-9][0-9]*)';
const identifier = '(?:' + number + '|[0-9]*[A-Za-z-][0-9A-Za-z-]*)';
export const versionTag = new RegExp('^v' + [number, number, number].join('\\.') +
  '(?:-' + identifier + '(?:\\.' + identifier + ')*)?$');

function validateVersion(version, kind) {
  if (!/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/.test(version)) throw Error('Invalid executable version label');
  if ((kind !== 'development' || /^v?\d+\.\d+\.\d+/.test(version)) && !versionTag.test(version)) throw Error('Expected a version tag such as v1.2.3-beta.1');
  if (kind === 'formal' && version.includes('-')) throw Error('A stable release requires a suffix-free tag');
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
    const base = version.split('-')[0];
    if (!versionTag.test(version) || !versionTag.test(base + '-' + suffix)) throw Error('A suffix requires a version tag and valid prerelease identifiers');
    version = base + '-' + suffix;
  }
  validateVersion(version, 'development');
  return version;
}

export function identityFlags({ kind = 'development', version = 'dev', builtAtUtc = new Date().toISOString(), revision = '' } = {}) {
  if (!['development', 'formal', 'prerelease', 'rebuild'].includes(kind) || !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/.test(builtAtUtc)) throw Error('Invalid executable build identity');
  validateVersion(version, kind);
  if ((kind === 'rebuild' && !/^[a-f0-9]{40}$/.test(revision)) || (kind !== 'rebuild' && revision !== '')) throw Error('Only source rebuilds supply the recorded source revision');
  return Object.entries({ Kind: kind, Version: version, BuiltAtUTC: builtAtUtc, SourceRevision: revision }).filter(([, value]) => value).map(([key, value]) => `-X still-wanna-dance/internal/buildinfo.${key}=${value}`).join(' ');
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  console.log(localVersion(...process.argv.slice(2)));
}

export function checkBuildMetadata(metadata, expected) {
  for (const key of ['kind', 'version', 'revision', 'dirty', 'target', 'toolchain']) {
    if (metadata[key] !== expected[key]) throw Error(`Executable build identity mismatch: ${key}`);
  }
  if (!/^\d{4}-\d\d-\d\dT.*Z$/.test(metadata.builtAtUtc) || !Number.isFinite(Date.parse(metadata.builtAtUtc))) throw Error('Missing executable build time');
  return metadata;
}
