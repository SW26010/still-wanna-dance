// Called by dashboard-notices.mjs in the verified upstream checkout.
import fs from 'node:fs';
import path from 'node:path';
import {pathToFileURL} from 'node:url';

const {build} = await import(pathToFileURL(path.resolve('node_modules/vite/dist/node/index.js')));
const ids = new Set();
const inventory = () => ({
  name: 'swd-license-inventory',
  generateBundle(_, bundle) {
    for (const output of Object.values(bundle)) {
      if (output.type !== 'chunk') continue;
      // A Windows build can mix native paths and Vite's slash-separated IDs.
      for (const id of Object.keys(output.modules)) ids.add(id.replaceAll('\\', '/'));
    }
  },
});
await build({plugins: [inventory()], worker: {plugins: () => [inventory()]}});
fs.writeFileSync(process.argv[2], JSON.stringify([...ids]), {flag: 'wx'});
