/** The DSH connector ships a library, never a standalone Core service payload. */
import {execFileSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';
execFileSync('pnpm',['build:connector'],{cwd:fileURLToPath(new URL('../',import.meta.url)),stdio:'inherit'});
