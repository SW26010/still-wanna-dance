import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { withTemp, desktopBuildFlags } from './release-source.mjs';
import { publicRepository, repositoryId, syncRepositoryLinks } from './repository.mjs';

const moved = 'new-owner/renamed.project';
const api = 'https://api.github.com';
const byId = `${api}/repositories/${repositoryId}`;
const { names } = JSON.parse(fs.readFileSync(new URL('../internal/buildinfo/repository.json', import.meta.url)));

function redirect(location, status = 301) {
  return new Response(null, { status, headers: { Location: location } });
}

test('only this project can supply its Actions name, including after a transfer', async () => {
  const env = { GITHUB_REPOSITORY_ID: repositoryId, GITHUB_REPOSITORY: moved };
  assert.equal(await publicRepository(assert.fail, env), moved);
  const lookup = async (url, options) => {
    assert.equal(url, byId);
    assert.equal(options.redirect, 'manual');
    return Response.json({ id: Number(repositoryId), full_name: moved });
  };
  assert.equal(await publicRepository(lookup, { GITHUB_REPOSITORY_ID: '1', GITHUB_REPOSITORY: 'fork/project' }), moved);
  assert.ok(desktopBuildFlags({ repository: moved }).at(-1).includes('buildinfo.Repository=' + moved));
});

test('only a missing ID route uses the documented lookup, still bound to the same ID', async () => {
  for (const code of [403, 404, 410, 429, 503]) {
    const calls = [];
    const fetcher = async url => {
      calls.push(url);
      return calls.length === 1 ? new Response(null, { status: code }) : Response.json({ id: Number(repositoryId), full_name: moved });
    };
    if (code === 404 || code === 410) {
      assert.equal(await publicRepository(fetcher, {}), moved);
      assert.deepEqual(calls, [byId, `${api}/repos/${names[0]}`]);
    } else {
      await assert.rejects(publicRepository(fetcher, {}), new RegExp(String(code)));
      assert.equal(calls.length, 1);
    }
  }
  const reused = [new Response(null, { status: 404 }), redirect('/repos/other/project'), Response.json({ id: 1, full_name: 'other/project' })];
  await assert.rejects(publicRepository(async () => reused.shift(), {}), /identity/);
});

test('a named lookup follows up to three metadata redirects under the same timeout', async () => {
  const replies = [
    new Response(null, { status: 404 }),
    redirect('/repos/next/project?ignored=1'),
    redirect(byId, 307),
    redirect('/repos/' + moved, 308),
    Response.json({ id: Number(repositoryId), full_name: moved }),
  ];
  const calls = [];
  let signal;
  const lookup = async (url, options) => {
    assert.equal(options.redirect, 'manual');
    signal ??= options.signal;
    assert.equal(options.signal, signal);
    calls.push(url);
    return replies.shift();
  };
  assert.equal(await publicRepository(lookup, {}), moved);
  assert.deepEqual(calls, [byId, `${api}/repos/${names[0]}`, api + '/repos/next/project', byId, api + '/repos/' + moved]);
});

test('reject unsafe metadata redirects before the next request', async () => {
  for (const target of [
    'http://api.github.com/repos/new/project', '//api.github.com.invalid/repos/new/project',
    'https://user@api.github.com/repos/new/project', 'https://api.github.com:8443/repos/new/project',
    '/repositories/1', '/repos/new/project/releases', '/repos/new%2Fproject', '/repos/new/project#fragment',
  ]) {
    const calls = [];
    const lookup = async url => {
      calls.push(url);
      return calls.length === 1 ? redirect('/repos/next/project', 302) : redirect(target, 303);
    };
    await assert.rejects(publicRepository(lookup, {}), /redirect/, target);
    assert.deepEqual(calls, [byId, api + '/repos/next/project'], target);
  }
});

test('stop before following a fourth metadata redirect', async () => {
  let calls = 0;
  const lookup = async () => {
    assert.ok(++calls <= 4);
    return redirect('/repos/owner/project-' + calls);
  };
  await assert.rejects(publicRepository(lookup, {}), /redirect/);
  assert.equal(calls, 4);
});

test('reject mismatched IDs and invalid names before constructing URLs or build flags', async () => {
  const lookup = data => publicRepository(async () => Response.json(data), {});
  await assert.rejects(lookup({ id: 1, full_name: moved }), /identity/);
  await assert.rejects(publicRepository(async () => new Response(null, { status: 404 }), {}), /404/);
  for (const name of ['user/..', 'host/repo#fragment', 'user/a/b', 'org/repo -X replacement']) {
    await assert.rejects(lookup({ id: Number(repositoryId), full_name: name }), /identity/);
    assert.throws(() => desktopBuildFlags({ repository: name }), /repository/);
  }
});

test('sync current project links while preserving older names and evidence', () => withTemp(temp => {
  const root = pathToFileURL(temp + path.sep);
  const docs = ['README.md', 'README.en.md', 'SECURITY.md', 'docs/verify-download.md', '.github/pull_request_template.md'];
  const metadata = 'internal/buildinfo/repository.json';
  const history = 'docs/evidence/archives.json';
  for (const file of [...docs, metadata, history]) {
    fs.mkdirSync(path.dirname(path.join(temp, file)), { recursive: true });
    fs.copyFileSync(new URL('../' + file, import.meta.url), new URL(file, root));
  }
  const read = file => fs.readFileSync(new URL(file, root), 'utf8');
  const original = JSON.parse(read(metadata)), evidence = read(history);
  syncRepositoryLinks(root, moved);
  syncRepositoryLinks(root, moved);
  assert.deepEqual(JSON.parse(read(metadata)), { id: repositoryId, names: [moved, ...original.names] });
  for (const file of docs) {
    assert.ok(read(file).includes('https://github.com/' + moved + '/'), file);
    assert.ok(!read(file).includes(original.names[0] + '/'), file);
  }
  assert.equal(read(history), evidence);
}));
