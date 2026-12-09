import path from 'node:path';
import { localVersion } from './build-info.mjs';
import { desktopEntry, desktopBuildFlags, goEnv } from './release-source.mjs';
import { runGo } from './go-patches.mjs';

const [output = 'bin/SWD.exe', label, suffix] = process.argv.slice(2);
const version = localVersion(label, suffix);
runGo(['build', ...desktopBuildFlags({ version }), '-buildvcs=true', '-o', path.resolve(output), desktopEntry], process.cwd(), goEnv());
