// SPDX-License-Identifier: GPL-3.0-only
// The two builds generate inventories from linked code and frozen pnpm locks.
// Keep registry tarballs intact. pnpm's local store and policy cache are not portable inputs.
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

export const sri = bytes => 'sha512-' + crypto.createHash('sha512').update(bytes).digest('base64');
export function npmInputs(bundle) {
  const inputs = new Map();
  const source = path.join(bundle, 'source');
  for (const [name, marker, root, asset] of [
    ['webui', 'webui/package.json', 'source/webui', 'internal/console/assets/webui/app.js'],
    ['zashboard', 'internal/dashboard/release.json', 'dashboard/source', 'internal/dashboard/assets/zashboard.zip'],
  ]) {
    if (!fs.existsSync(path.join(source, marker))) {
      if (fs.existsSync(path.join(source, asset))) throw Error('Missing source input: ' + marker);
      continue;
    }
    const inventory = JSON.parse(fs.readFileSync(path.join(source, 'docs/licenses', name + '-packages.json')));
    const lock = fs.readFileSync(path.join(bundle, root, 'pnpm-lock.yaml'), 'utf8').replaceAll('\r\n', '\n');
    if (inventory.lockfileSHA256 !== crypto.createHash('sha256').update(lock).digest('hex'))
      throw Error(name + ' inventory does not match pnpm lockfile');
    if (!Array.isArray(inventory.packages) || !inventory.packages.length) throw Error('Empty npm inventory: ' + name);
    const seen = new Set();
    for (const {name, version, integrity} of inventory.packages) {
      const id = name + '@' + version;
      if (seen.has(id) || !/^(?:@[a-z0-9][a-z0-9._-]*\/)?[a-z0-9][a-z0-9._-]*$/.test(name) ||
          !/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(version) || !/^sha512-[A-Za-z0-9+/]{86}==$/.test(integrity))
        throw Error('Invalid or duplicate npm input: ' + id);
      seen.add(id);
      if (inputs.has(id) && inputs.get(id).integrity !== integrity) throw Error('Conflicting npm source: ' + id);
      const file = `npm/${name}/-/${path.posix.basename(name)}-${version}.tgz`;
      inputs.set(id, {file, integrity, url: 'https://registry.npmjs.org/' + file.slice('npm/'.length)});
    }
  }
  return inputs;
}

export function verifyNpmSources(bundle, inputs, seen) {
  const files = new Set([...seen].filter(name => name.startsWith('npm/')));
  for (const [id, {file, integrity}] of inputs) {
    if (!files.delete(file) || sri(fs.readFileSync(path.join(bundle, file))) !== integrity)
      throw Error('Missing or incorrect npm source: ' + id);
  }
  if (files.size) throw Error('Unexpected npm source: ' + [...files][0]);
}
