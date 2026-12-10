/** Current Go-only lifecycle acceptance. Each command reports its real result. */
import {execFileSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';
const root=fileURLToPath(new URL('../',import.meta.url));
execFileSync('python3',['scripts/verify_embedded_workshops.py'],{cwd:root,stdio:'inherit'});
execFileSync(process.execPath,['--test','tests/lifecycle.test.mjs','tests/native-go-lifecycle.test.mjs','tests/native-installation.test.mjs'],{cwd:root+'repos/fpl-core',stdio:'inherit'});
for(const app of ['visual-workshop','video-editor','presentation-workshop','thought-workshop','galgame-workshop','audio-annotation']){
 execFileSync(process.execPath,['--test','tests/plugin.test.mjs'],{cwd:root+'repos/'+app,stdio:'inherit'});
}
