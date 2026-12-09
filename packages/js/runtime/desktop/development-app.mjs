/** Brand the cached source shell so macOS Dock uses the product identity. */
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {createRequire} from 'node:module';
import {resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
const execute=promisify(execFile);
export async function developmentDesktopExecutable({root,id,title}) {
  const electron=createRequire(resolve(root,'desktop/package.json'))('electron');
  if(process.platform!=='darwin')return electron;
  const {stdout}=await execute('python3',[fileURLToPath(new URL('./prepare-development-app.py',import.meta.url)),
    '--root',root,'--electron',electron,'--id',id,'--title',title],{maxBuffer:1<<20});
  return stdout.trim();
}
