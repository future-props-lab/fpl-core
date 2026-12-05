/** Read existing projects through the real packaged UI and authenticated API. */
import {createRequire} from 'node:module';
import {resolve} from 'node:path';
import {mkdir,writeFile} from 'node:fs/promises';
import assert from 'node:assert/strict';
import {products} from '../scripts/dev-workshops.mjs';
const root=resolve(import.meta.dirname,'..'),output=resolve(root,'.local/shared-data');
const require=createRequire(resolve(root,'repos/visual-workshop/web/package.json'));
const {_electron}=require('@playwright/test');
await mkdir(output,{recursive:true});const results={};
for(const product of products){
 const env={...process.env};delete env.FPL_DESKTOP_STATE_ROOT;delete env.ELECTRON_RUN_AS_NODE;
 const app=await _electron.launch({executablePath:resolve(root,"repos", product.id,'.runtime/desktop/0.2.1',product.title+'.app/Contents/MacOS/Electron'),env,timeout:60000});
 try {
  const page=await app.firstWindow({timeout:60000});
  await page.getByRole('heading',{name:product.title,exact:true}).waitFor({timeout:60000});
  const result=await page.evaluate(async id=>{
   const endpoint='/v1/'+id+(id==='thought-workshop'?'/knowledge-bases':'/projects');
   const response=await fetch(endpoint);if(!response.ok)throw Error('projects '+response.status);
   const value=await response.json();const items=Array.isArray(value)?value:value.items||value.projects||[];
   const storage=await fetch('/v1/app/storage').then(r=>r.json());
   return {visible:items.length,total:value.total??items.length,path:storage.path};
  },product.id);
  assert(result.visible>0);assert(result.path.endsWith('/FPL/dsh-'+product.id));
  await page.getByRole('button',{name:'项目',exact:true}).click();await page.waitForURL('**/apps/**');
  await page.screenshot({path:resolve(output,product.id+'-private.png')});
  results[product.id]={passed:true,...result};console.log(JSON.stringify({product:product.id,...results[product.id]}));
  await writeFile(resolve(output,'real-desktops.json'),JSON.stringify(results,null,2),{mode:0o600});
 }finally{await app.close();}
}
