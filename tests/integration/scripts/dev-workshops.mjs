#!/usr/bin/env node
/** This entry owns the workspace catalog and Visual source compilation policy. */
import {spawn} from 'node:child_process';
import {access} from 'node:fs/promises';
import {resolve,dirname} from 'node:path';
import {fileURLToPath,pathToFileURL} from 'node:url';
export const workspace = resolve(dirname(fileURLToPath(import.meta.url)), '..');
export const products = [
  ['visual-workshop','fpl_visual','视觉创作工坊'],
  ['video-editor','fpl_video','视频剪辑工坊'],
  ['presentation-workshop','fpl_presentation','演示工坊'],
  ['thought-workshop','fpl_thought','思绪工坊'],
  ['galgame-workshop','fpl_galgame','Galgame 工坊'],
  ['audio-annotation','fpl_annotation','录音标注工坊'],
].map(([id,module,title],index)=>({id,module,title,backendPort:19660+index,webPort:19760+index}));

async function startProduct(product, options) {
  const root=resolve(workspace,'repos',product.id),core=resolve(workspace,'repos/fpl-core');
  if(product.id==='visual-workshop'){
    const {startSourceDevelopment}=await import(pathToFileURL(resolve(root,'scripts/source-development.mjs')).href);
    const bundledGo=resolve(workspace,'.runtime/toolchains/go1.27.4/go/bin/go');
    const go=process.env.FPL_GO_BINARY||await access(bundledGo).then(()=>bundledGo,()=> 'go');
    const dev=await startSourceDevelopment({coreRoot:core,port:product.webPort,desktop:options.desktop,go,goEnv:{GOPROXY:'off',GOTOOLCHAIN:'local',GOMODCACHE:resolve(workspace,'.runtime/go-mod-cache'),GOCACHE:resolve(workspace,'.runtime/go-build-cache')}});
    if(options.browser)spawn('open',[dev.url],{stdio:'ignore'}).on('error',()=>{});
    return {id:product.id,url:dev.url,state:'original Go application root',close:options=>dev.close({stopBackend:true,...options}),canClose:dev.canClose,ensureStarted:dev.ensureStarted,get closed(){return dev.closed},get backendRunning(){return dev.backendRunning},get desktopRunning(){return dev.desktopRunning}};
  }
  const {startNativeSource}=await import(pathToFileURL(resolve(core,'packages/js/runtime/desktop/native-source.mjs')).href);
  return startNativeSource({root,product,options});
}


if(process.argv[1] && resolve(process.argv[1])===fileURLToPath(import.meta.url)) {
 const {runWorkshopDevelopment}=await import(pathToFileURL(resolve(workspace,'repos/fpl-core/packages/js/runtime/desktop/workshop-development.mjs')).href);
 runWorkshopDevelopment({workspace,products,startProduct}).catch(error=>{console.error(error.message);process.exitCode=1;});
}
