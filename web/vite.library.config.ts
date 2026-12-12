import { designSources } from "../packages/js/design/editor-session/build.mjs";
import {mergeConfig, defineConfig} from 'vite';
import {resolve} from 'node:path';
import {execFileSync} from 'node:child_process';
import {readFileSync,writeFileSync,readdirSync,mkdirSync} from 'node:fs';
import base from './vite.config';
export default mergeConfig(base, defineConfig({
  plugins: [{name:'assistant-public-types',apply:'build',generateBundle(){this.emitFile({type:'asset',fileName:'application-build.mjs',source:readFileSync(resolve(import.meta.dirname,'../packages/js/design/editor-session/build.mjs'),'utf8')});},buildStart(){
    writeFileSync(resolve(import.meta.dirname,'../packages/js/core-ui/shell.css'),
      ['responsive-sidebar.css','workshop-sidebar.css'].map(name=>readFileSync(resolve(import.meta.dirname,'../packages/js/design/layout/src',name),'utf8')).join('\n'));

    writeFileSync(resolve(import.meta.dirname,'../packages/js/core-ui/files.d.ts'),
      readFileSync(resolve(import.meta.dirname,'../packages/js/design/file-picker/index.d.ts')));
    const source=resolve(import.meta.dirname,'src/features/assistant/ui');
    const styles=resolve(import.meta.dirname,'../packages/js/core-ui/styles/assistant');
    mkdirSync(styles,{recursive:true});
    for(const name of readdirSync(source).filter(name=>name.endsWith('.css')))writeFileSync(resolve(styles,name),readFileSync(resolve(source,name)));
    execFileSync(process.execPath,[resolve(import.meta.dirname,'../scripts/build-assistant-ui-types.mjs')],{stdio:'inherit'});
    execFileSync(process.execPath,[resolve(import.meta.dirname,'node_modules/typescript/bin/tsc'),
      '--skipLibCheck','--declaration','--emitDeclarationOnly','--moduleResolution','bundler',
      '--module','esnext','--target','es2022','--lib','es2022,dom,dom.iterable','--jsx','react-jsx',
      '--allowImportingTsExtensions','--rootDir','..','--outDir','../packages/js/core-ui/types/lifecycle',
      'src/shared/lifecycle/index.ts'],{cwd:import.meta.dirname,stdio:'inherit'});
    execFileSync(process.execPath,[resolve(import.meta.dirname,'node_modules/typescript/bin/tsc'),
      '--skipLibCheck','--declaration','--emitDeclarationOnly','--moduleResolution','bundler',
      '--module','esnext','--target','es2022','--lib','es2022,dom,dom.iterable','--jsx','react-jsx',
      '--allowImportingTsExtensions','--rootDir','..','--outDir','../packages/js/core-ui/types/auth',
      'src/shared/auth/index.ts'],{cwd:import.meta.dirname,stdio:'inherit'});
    execFileSync(process.execPath,[resolve(import.meta.dirname,'node_modules/typescript/bin/tsc'),
      '--skipLibCheck','--declaration','--emitDeclarationOnly','--moduleResolution','bundler',
      '--module','esnext','--target','es2022','--outDir','../packages/js/core-ui/types/assistant',
      'src/features/assistant/model/index.ts'],{cwd:import.meta.dirname,stdio:'inherit'});
  }}],
  build: {outDir: '../packages/js/core-ui/dist', emptyOutDir: true,
    lib: {entry: {index: resolve(import.meta.dirname, 'src/embedded.tsx'), files: resolve(import.meta.dirname, "..", designSources["@fpl/file-picker"]), shell: resolve(import.meta.dirname, 'src/shared/shell/index.ts'), lifecycle: resolve(import.meta.dirname, 'src/shared/lifecycle/index.ts'), auth: resolve(import.meta.dirname, 'src/shared/auth/index.ts'), 'assistant-model': resolve(import.meta.dirname, 'src/features/assistant/model/index.ts'), 'assistant-ui': resolve(import.meta.dirname, 'src/features/assistant/ui/index.ts')}, formats: ['es'], cssFileName: 'index', fileName: (_format, entryName) => entryName + '.js'},
    rollupOptions: {external: ['@fpl/navigation','@fpl/http-errors','react','react-dom','react/jsx-runtime','@tanstack/react-query']}}
}));
