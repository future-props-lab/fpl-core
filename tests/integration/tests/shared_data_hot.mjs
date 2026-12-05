/** Read-only post-cleanup verification against all live hot development frontends. */
import {createRequire} from 'node:module';
import {readFile,writeFile,access} from 'node:fs/promises';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {products} from '../scripts/dev-workshops.mjs';
const root=resolve(import.meta.dirname,'..');
const require=createRequire(resolve(root,'repos/visual-workshop/web/package.json'));
const {chromium}=require('@playwright/test');
const before=JSON.parse(await readFile(resolve(root,'.local/shared-data/real-desktops.json'),'utf8'));
const browser=await chromium.launch({channel:'chrome',headless:true});const results={};
try {
 for(const product of products){
  const page=await browser.newPage();
  await page.goto(`http://127.0.0.1:${product.webPort}/core/`);
  await page.getByRole('heading',{name:product.title,exact:true}).waitFor({timeout:60000});
  const result=await page.evaluate(async id=>{
   const storage=await fetch('/v1/app/storage').then(r=>r.json());
   const endpoint='/v1/'+id+(id==='thought-workshop'?'/knowledge-bases':'/projects');
   const response=await fetch(endpoint);if(!response.ok)throw Error(String(response.status));
   const value=await response.json();const items=Array.isArray(value)?value:value.items||value.projects||[];
   return {path:storage.path,visible:items.length,total:value.total??items.length};
  },product.id);
  assert.equal(result.path,before[product.id].path);assert.equal(result.total,before[product.id].total);
  await assert.rejects(access(resolve(root,"repos", product.id,'.runtime/hot-dev/state')),{code:'ENOENT'});
  results[product.id]={passed:true,...result};
  console.log(JSON.stringify({product:product.id,...results[product.id]}));
  await page.close();
 }
 await writeFile(resolve(root,'.runtime/shared-data-control/post-cleanup-verification.json'),JSON.stringify(results,null,2),{mode:0o600});
}finally{await browser.close();}
