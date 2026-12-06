import {build} from 'esbuild';
import {cp,mkdir} from 'node:fs/promises';
const out='.runtime/hub/app';await mkdir(out,{recursive:true});
await build({entryPoints:['src/runtime-manager.ts','src/runtime-bootstrap.ts','src/runtime-files.ts','src/app-distribution.ts','src/setup-authorization.ts'],outdir:out,bundle:true,format:'esm',platform:'node',target:'node22'});
for(const name of ['main.mjs','preload.cjs','index.html','renderer.js','style.css','package.json'])await cp('desktop/'+name,out+'/'+name);
await cp('packages/desktop-runtime/permissions.mjs',out+'/permissions.mjs');
