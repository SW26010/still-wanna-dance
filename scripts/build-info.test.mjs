import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { withTemp } from './release-source.mjs';
import { localVersion, identityFlags, checkBuildMetadata } from './build-info.mjs';

test('build arguments preserve development identity for versioned builds and reject invalid labels', () => {
  assert.match(identityFlags({version:'dev-test'}), /Kind=development/);
  for (const version of ['v1.2.3', 'v1.2.3-beta.1']) assert.match(identityFlags({version}), /Kind=development/);
  assert.throws(() => identityFlags({kind:'formal', version:'v1.2.3-beta.1'}));
  for (const version of ['v1.02.3', 'v1.2.3-beta..1', '1.2.3', 'dev -X injected=yes', 'dev\n-X injected=yes', '../dev']) {
    assert.throws(() => localVersion(version));
    assert.throws(() => identityFlags({version}));
  }
  assert.throws(() => identityFlags({kind:'formal', version:'dev-test'}));
  assert.throws(() => identityFlags({kind:'formal', version:'v1.2.3', revision:'a'.repeat(40)}));
  assert.match(identityFlags({kind:'rebuild', version:'v1.2.3', revision:'a'.repeat(40)}), /SourceRevision=/);
  assert.throws(() => identityFlags({kind:'rebuild', version:'v1.2.3'}));
});

test('release diagnostics must agree with the independently verified binary/source identity', () => {
  const expected = {kind:'formal', version:'v1.2.3', revision:'a'.repeat(40), dirty:false, target:'windows/amd64', toolchain:'go1.25.0'};
  const metadata = {...expected, builtAtUtc:'2026-10-19T00:00:00Z'};
  assert.equal(checkBuildMetadata(metadata, expected), metadata);
  for (const patch of [{kind:'development'}, {dirty:true}, {revision:'b'.repeat(40)}, {version:'v1.2.4'}, {target:'linux/amd64'}, {toolchain:'unknown'}, {builtAtUtc:''}]) assert.throws(() => checkBuildMetadata({...metadata,...patch}, expected));
});

test('local versions follow the nearest version tag on the first-parent history', () => withTemp(root => {
  const git = (...args) => execFileSync('git', args, {cwd:root});
  const commit = () => git('-c','user.name=Fixture','-c','user.email=test@example.invalid','-c','commit.gpgsign=false','commit','--quiet','--allow-empty','-m','fixture');
  git('init','--quiet','-b','main');
  commit();
  assert.equal(localVersion('', '', root), 'dev');
  git('tag','v1.2.3');
  assert.equal(localVersion('', 'beta.1', root), 'v1.2.3-beta.1');
  git('switch','-q','-c','topic');
  commit();
  git('tag','v9.0.0');
  git('switch','-q','main');
  git('-c','user.name=Fixture','-c','user.email=test@example.invalid','merge','--no-ff','-qm','merge','topic');
  git('tag','v1.invalid');
  assert.equal(localVersion('', '', root), 'v1.2.3');
  git('tag','v1.3.0-rc.1');
  assert.equal(localVersion('', '', root), 'v1.3.0-rc.1');
  assert.equal(localVersion('', 'dev', root), 'v1.3.0-dev');
  assert.throws(() => localVersion('', 'beta..1', root));
}));
