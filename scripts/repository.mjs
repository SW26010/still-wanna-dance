// SPDX-License-Identifier: GPL-3.0-only
import fs from 'node:fs';
import { pathToFileURL } from 'node:url';
import { validRepositoryName } from './build-info.mjs';

const metadata = new URL('../internal/buildinfo/repository.json', import.meta.url);
const { id, names } = JSON.parse(fs.readFileSync(metadata, 'utf8'));
if (typeof id !== 'string' || !/^[1-9]\d*$/.test(id) || !names.length || !names.every(validRepositoryName)) throw Error('Invalid repository metadata');
export const repositoryId = id;
const githubAPI = 'https://api.github.com';
const idPath = `/repositories/${id}`;

// Only a workflow in this repository can supply a new publication address.
// In particular, do not derive the upstream from a checkout's origin or fork.
export function workflowRepository(env) {
  if (env.GITHUB_REPOSITORY_ID !== id) return;
  if (!validRepositoryName(env.GITHUB_REPOSITORY)) throw Error('Invalid workflow repository name');
  return env.GITHUB_REPOSITORY;
}

export const repository = workflowRepository(process.env) ?? names[0];

// Older source and delivery manifests have only their exact publication name.
// A recorded name describes the archived URLs, never where to fetch files.
export function matchesRepository(manifest) {
  if (manifest.schemaVersion < 3) return manifest.repositoryId === undefined && (manifest.repository === repository || names.includes(manifest.repository));
  return [3, 4].includes(manifest.schemaVersion) && manifest.repositoryId === id && validRepositoryName(manifest.repository);
}

async function repositoryResponse(path, fetcher, signal) {
  let url = githubAPI + path;
  for (let redirects = 0; ; redirects++) {
    const response = await fetcher(url, { redirect: 'manual', signal });
    if (response.status === 200) return response;
    await response.body?.cancel();
    if (![301, 302, 303, 307, 308].includes(response.status)) return response;
    const location = response.headers.get('location');
    if (!location || redirects >= 3) throw Error('Invalid repository redirect');
    const target = new URL(location, url);
    const named = target.pathname.startsWith('/repos/') && validRepositoryName(target.pathname.slice('/repos/'.length));
    if (target.origin !== githubAPI || target.username || target.password || target.hash ||
        (target.pathname !== idPath && !named)) throw Error('Unexpected repository redirect');
    url = githubAPI + target.pathname;
  }
}

export async function publicRepository(fetcher = fetch, env = process.env) {
  const workflowName = workflowRepository(env);
  if (workflowName) return workflowName;
  const signal = AbortSignal.timeout(30000);
  let response = await repositoryResponse(idPath, fetcher, signal);
  if (response.status === 404 || response.status === 410) {
    // The published name may redirect after a transfer. Verify the upstream ID
    // before using the returned name to construct any download URL.
    response = await repositoryResponse(`/repos/${names[0]}`, fetcher, signal);
  }
  if (response.status !== 200) throw Error(`Repository lookup failed (HTTP ${response.status})`);
  const data = await response.json();
  if (String(data.id) !== id || !validRepositoryName(data.full_name)) throw Error('Repository identity mismatch');
  return data.full_name;
}

// Only current user-facing links move. Reports and evidence retain the URLs
// that were actually recorded at the time.
export function syncRepositoryLinks(root, name) {
  if (!validRepositoryName(name)) throw Error('Invalid repository name');
  const file = new URL('internal/buildinfo/repository.json', root);
  const project = JSON.parse(fs.readFileSync(file, 'utf8'));
  if (project.id !== id) throw Error('Repository identity mismatch');
  const previous = project.names[0];
  if (previous === name) return;
  for (const path of ['README.md', 'README.en.md', 'SECURITY.md', 'docs/verify-download.md', '.github/pull_request_template.md']) {
    const doc = new URL(path, root);
    const text = fs.readFileSync(doc, 'utf8');
    const updated = text.replaceAll(`https://github.com/${previous}/`, `https://github.com/${name}/`);
    if (updated !== text) fs.writeFileSync(doc, updated);
  }
  project.names = [name, ...project.names.filter(old => old !== name)];
  fs.writeFileSync(file, JSON.stringify(project, null, 2) + '\n');
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  const name = await publicRepository();
  if (process.argv[2] === '--sync-links') syncRepositoryLinks(new URL('../', import.meta.url), name);
  console.log(name);
}
