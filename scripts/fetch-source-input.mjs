// Download reviewed archives in one bounded batch. Never execute their contents.
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import {execFile, execFileSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import {promisify} from 'node:util';
import {setTimeout as delay} from 'node:timers/promises';
import {sri} from './npm-source.mjs';

const script = fileURLToPath(import.meta.url);
export function fetchSources(inputs) {
  if (inputs.length) execFileSync(process.execPath, [script], {
    input: JSON.stringify(inputs), stdio: ['pipe', 'inherit', 'inherit'], windowsHide: true,
  });
}

// A single transient registry failure should not discard the whole batch.
async function fetchBytes(url, redirect) {
  for (let attempt = 1; ; attempt++) {
    let response;
    try {
      response = await fetch(url, {redirect, signal: AbortSignal.timeout(180000)});
      if (response.status === 200 && response.body) return Buffer.from(await response.arrayBuffer());
      await response.body?.cancel();
      throw Error('HTTP ' + response.status);
    } catch (error) {
      const status = response?.status;
      if (attempt >= 3 || (status && status < 500 && ![200, 408, 429].includes(status))) throw error;
      await delay(attempt * 1000);
    }
  }
}

export async function downloadSource({url, output, sha256, integrity}) {
  if (new URL(url).protocol !== 'https:' || !(integrity || /^[a-f0-9]{64}$/.test(sha256)))
    throw Error('Invalid source input identity');
  fs.mkdirSync(path.dirname(output), {recursive: true});
  if (!integrity && process.platform === 'win32') {
    await promisify(execFile)('pwsh', ['-NoProfile', '-File', path.join(path.dirname(script), 'download-source-input.ps1'),
      '-Url', url, '-Output', output], {windowsHide: true});
  } else {
    const bytes = await fetchBytes(url, integrity ? 'error' : 'follow');
    if (integrity && sri(bytes) !== integrity) throw Error('npm checksum mismatch');
    fs.writeFileSync(output, bytes, {flag: 'wx'});
  }
  if (!integrity && crypto.hash('sha256', fs.readFileSync(output)) !== sha256) throw Error('Source input checksum mismatch');
}

if (process.argv[1] && path.resolve(process.argv[1]) === script) {
  const pending = JSON.parse(fs.readFileSync(0, 'utf8')).values();
  let failure;
  async function worker() {
    for (const input of pending) {
      if (failure) return;
      try { await downloadSource(input); }
      catch (error) { failure ??= Error(input.url + ': ' + error.message, {cause: error}); }
    }
  }
  // Let in-flight PowerShell downloads exit before the caller removes the checkout.
  await Promise.all(Array.from({length: 6}, worker));
  if (failure) throw failure;
}
