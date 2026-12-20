import path from 'node:path';
import { localVersion } from './build-info.mjs';
import { desktopEntry, desktopBuildFlags, goEnv, standard, withMihomo } from './release-source.mjs';
import { runGo } from './go-patches.mjs';

const [output = 'bin/SWD.exe', label, suffix, option] = process.argv.slice(2);
if (option && option !== '--with-mihomo') throw Error('Unknown desktop build option');
const version = localVersion(label, suffix);
runGo(['build', ...desktopBuildFlags({ version }, option ? withMihomo : standard), '-buildvcs=true', '-o', path.resolve(output), desktopEntry], process.cwd(), goEnv());
