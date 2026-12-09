/** DSH-owned transfer artifacts. No account/model service or daemon is involved. */
import {createHash,randomUUID} from 'node:crypto';
import {createReadStream} from 'node:fs';
import {mkdir,lstat,open,readFile,rename,rm} from 'node:fs/promises';
import {join} from 'node:path';
import type {Resource} from './contracts.js';
import {privateJson,readPrivateJson,SetupError} from './runtime-files.js';
const LIMIT=256*1024*1024;
export class ResourceStore {
 constructor(readonly root:string){}
 private path(id:string){if(!/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(id))throw new SetupError('resource_id','资源不属于当前 DSH 传输存储');return join(this.root,id);}
 async import(source:AsyncIterable<Uint8Array>,metadata:{name:string;mime_type:string;application_id:string;byte_size:number;sha256?:string},signal?:AbortSignal):Promise<Resource>{
  if(!/^[a-z][a-z0-9-]{0,79}$/.test(metadata.application_id)||!metadata.name||metadata.name.length>512||!metadata.mime_type||metadata.mime_type.length>160||!Number.isSafeInteger(metadata.byte_size)||metadata.byte_size<0||metadata.byte_size>LIMIT)throw new SetupError('resource_metadata','资源描述或大小无效');
  await mkdir(this.root,{recursive:true,mode:0o700});const root=await lstat(this.root);if(!root.isDirectory()||root.isSymbolicLink()||(root.mode&0o077))throw new SetupError('resource_storage','传输存储需要私有目录');
  const id=randomUUID(),target=this.path(id),temporary=target+'.incoming';await mkdir(temporary,{mode:0o700});let published=false;
  try{const out=await open(join(temporary,'content'),'wx',0o600),hash=createHash('sha256');let total=0;
   try{for await(const bytes of source){signal?.throwIfAborted();total+=bytes.byteLength;if(total>metadata.byte_size)throw new SetupError('resource_size','资源超过声明长度');hash.update(bytes);await out.writeFile(bytes)}await out.sync()}finally{await out.close()}
   signal?.throwIfAborted();const sha256=hash.digest('hex');if(total!==metadata.byte_size||metadata.sha256&&metadata.sha256!==sha256)throw new SetupError('resource_digest','资源长度或摘要不符');
   const value={id,name:metadata.name,mime_type:metadata.mime_type,application_id:metadata.application_id,byte_size:total,sha256};await privateJson(join(temporary,'resource.json'),value);await rename(temporary,target);published=true;return value;
  }finally{if(!published)await rm(temporary,{recursive:true,force:true})}
 }
 private async verified(id:string){const directory=this.path(id),stat=await lstat(directory);if(!stat.isDirectory()||stat.isSymbolicLink()||(stat.mode&0o077))throw new SetupError('resource_storage','资源目录不可核验');const value=await readPrivateJson(join(directory,'resource.json')) as Resource;const path=join(directory,'content'),s=await lstat(path);if(!s.isFile()||s.isSymbolicLink()||(s.mode&0o077)||s.size!==value.byte_size||value.id!==id)throw new SetupError('resource_receipt','资源回执不可核验');const hash=createHash('sha256');for await(const b of createReadStream(path))hash.update(b);if(hash.digest('hex')!==value.sha256)throw new SetupError('resource_digest','资源摘要不符');return {value,path};}
 async chunk(id:string,offset=0,signal?:AbortSignal){signal?.throwIfAborted();const {value,path}=await this.verified(id);if(!Number.isSafeInteger(offset)||offset<0||offset>value.byte_size)throw new SetupError('resource_offset','资源偏移无效');const f=await open(path,'r');try{const data=Buffer.alloc(Math.min(1024*1024,value.byte_size-offset)),{bytesRead}=await f.read(data,0,data.length,offset);signal?.throwIfAborted();return {...value,data_base64:data.subarray(0,bytesRead).toString('base64'),offset,next_offset:offset+bytesRead,eof:offset+bytesRead===value.byte_size}}finally{await f.close()}}
 async read(id:string){const {value,path}=await this.verified(id);if(value.byte_size>8*1024*1024)throw new SetupError('resource_stream_required','大文件请使用分块读取');return {...value,data_base64:(await readFile(path)).toString('base64')}}
}
