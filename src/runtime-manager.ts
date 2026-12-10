/** Installation control is available before the independent business service exists. */
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { access, lstat, mkdir, readFile, realpath, rm } from "node:fs/promises";
import { randomUUID } from "node:crypto";
import { LocalService, type LocalServiceOptions } from "./lifecycle.js";
import { formalDirectory, installationLock, privateJson, readPrivateJson, serviceManifestSchema,
  SetupError, type ServiceManifest } from "./runtime-files.js";
import {nativeLaunch,initializeNativeApplication,nativeStateRoot,installNativeManaged,verifyNativeProgram,type NativeInstallation} from "./native-installation.js";
import type {NativeServiceManifest} from "./native-service-manifest.js";
export type { ServiceManifest } from "./runtime-files.js";
export interface ManagedServiceOptions extends LocalServiceOptions { manifest?: URL }
export type SetupPhase = "missing" | "installing" | "awaiting_initialization" | "ready" | "stopped" | "failed" | "external" | "saving" | "stopping" | "uninstalling";
export interface RuntimeStatus {
  id: string; name: string; phase: SetupPhase; step: string; endpoint: string;
  installed: boolean; initialized?: boolean; version?: string; error?: { code: string; message: string };
  control?: "native-go";
  ffmpeg: boolean; mode: "managed" | "external";
}
interface Record { directory: string; sha256: string; version: string; native:NativeInstallation }
interface Entry { options: ManagedServiceOptions; name: string; handle: ManagedService;
  phase?: SetupPhase; step: string; error?: RuntimeStatus["error"]; pending?: Promise<void>; controller?: AbortController }
export class ManagedService {
  private local?: LocalService;
  private starting?: Promise<void>;
  constructor(private manager: RuntimeManager, readonly id: string) {}
  start() {
    if (this.starting) return this.starting;
    this.starting = this.startOnce().finally(() => { this.starting = undefined; });
    return this.starting;
  }
  async settled() { await this.starting?.catch(() => {}); }
  private async startOnce() {
    const options = await this.manager.launchOptions(this.id);
    if (options.manageService === false) return;
    this.local ||= new LocalService(options);
    try { await this.local.start(); this.manager.started(this.id); }
    catch (e) { this.manager.failed(this.id, e); throw e; }
  }
  async nativeStatus() {
    const options = await this.manager.launchOptions(this.id);
    if (!options.nativeGo) return undefined;
    this.local ||= new LocalService(options);
    return this.local.nativeStatus();
  }
  async resume() {
    const options = await this.manager.launchOptions(this.id);
    if (!options.nativeGo) throw new SetupError('native_control_required', '此提供方没有选择 Go 控制合同。');
    this.local ||= new LocalService(options);
    await this.local.resume();
  }
  async stop() {
    if (!this.local && await this.manager.isNative(this.id)) {
      try { this.local = new LocalService(await this.manager.launchOptions(this.id)); }
      catch(error) { throw error; }
    }
    await this.local?.stop(); this.local = undefined; this.manager.stopped(this.id);
  }
  async dispose() { await this.manager.unregister(this.id); }
}
export class RuntimeManager {
  readonly root: string;
  private entries = new Map<string, Entry>();
  private closed = false;
  constructor(root = process.env.DSH_FPL_RUNTIME_ROOT || join(homedir(), "Library/Application Support/DSH-FPL-Runtime/.runtime")) {
    this.root = formalDirectory(root);
  }
  register(options: ManagedServiceOptions) {
    if (this.closed) throw new SetupError("setup_disposed", "安装控制已关闭");
    if (!/^dsh-[a-z][a-z0-9-]{0,79}$/.test(options.id)) throw new SetupError("service_id", "服务标识无效");
    if (['serviceDirectory','installation','stateRoot','lockPython'].some(key=>key in options)) throw new SetupError('native_control_required','请使用 Go 应用程序和既有数据目录。');
    if (this.entries.has(options.id)) throw new SetupError("service_conflict", "此服务已有安装控制");
    const handle = new ManagedService(this, options.id);
    this.entries.set(options.id, { options: { ...options }, handle, name: options.id, step: "等待检查" });
    return handle;
  }
  private entry(id: string) {
    const value = this.entries.get(id);
    if (!value) throw new SetupError("service_unregistered", "请先启用对应的工坊插件");
    return value;
  }
  /** Trusted desktop/catalog adapter supplies a locally verified manifest. */
  setManifest(id: string, manifest: URL) {
    const entry = this.entry(id);
    if (entry.pending || manifest.protocol !== "file:") throw new SetupError("manifest_busy", "安装过程中不能更换应用清单");
    entry.options.manifest = manifest;
  }
  private recordPath(id: string) { return join(this.root, "records", id + ".json"); }
  async record(id: string): Promise<Record | undefined> {
    try {
      const value = await readPrivateJson(this.recordPath(id));
      if (!/^[a-f0-9]{64}$/.test(value.sha256) || value.directory !== join(this.root, "services", id, value.sha256))
        throw new SetupError("installation_record", "服务安装登记无效");
      const info = await lstat(value.directory);
      if (!info.isDirectory() || info.isSymbolicLink() || await realpath(value.directory) !== value.directory)
        throw new SetupError("installation_record", "服务安装目录已被替换");
      if(!value.native)throw new SetupError("installation_record","需要本应用的 Go 安装记录");
      {
        serviceManifestSchema.parse(value.native.manifest);
        if(value.native.runtime!=="go"||value.native.manifest.id!==id||value.native.manifest.sha256!==value.sha256||value.native.dataRoot!==nativeStateRoot(await this.dataRoot(),id))throw new SetupError("installation_record","原生安装登记与存储位置不匹配");
      }
      return value;
    } catch (e: any) { if (e.code === "ENOENT") return undefined; throw e; }
  }
  private async manifest(id: string): Promise<ServiceManifest> {
    const entry = this.entry(id);
    if (!entry.options.manifest) throw new SetupError("payload_missing", "此安装包未携带独立服务，请更新插件或指定外部服务目录");
    const parsed = serviceManifestSchema.safeParse(JSON.parse(await readFile(entry.options.manifest, "utf8")));
    if (!parsed.success) throw new SetupError("service_manifest", "需要当前工坊的 Go 程序清单");
    const value = parsed.data;
    if (value.id !== id || value.package !== "@dsh-plugin-fpl/" + id)
      throw new SetupError("service_manifest", "服务载荷与当前插件不匹配");
    entry.name = value.name;
    return value;
  }
  /** Read only the public storage locator, never a provider database. */
  async dataRoot() {
    const locator = process.env.DSH_FPL_STORAGE_CONFIG || join(homedir(), "Library/Preferences/dsh-fpl-storage.json");
    try {
      const value = await readPrivateJson(locator);
      const root = formalDirectory(value.root);
      const marker = JSON.parse(await readFile(join(root, ".dsh-fpl-storage.json"), "utf8"));
      if (value.version !== 1 || marker.instance !== value.instance) throw new SetupError("storage_instance", "统一存储目录不匹配");
      return root;
    } catch (e: any) {
      // A configured but unavailable disk must not turn into an empty replacement library.
      if (e.code !== "ENOENT" || await access(locator).then(() => true, () => false)) throw e;
      return formalDirectory(process.env.DSH_FPL_DATA_ROOT || join(homedir(), "Library/Application Support/DSH-FPL"));
    }
  }
  has(id: string) { return this.entries.has(id); }
  async isNative(id: string) { return !!this.entry(id).options.nativeGo || !!(await this.record(id))?.native.instance; }
  async configuration(id: string) {
    const entry = this.entry(id);
    if (entry.options.nativeGo) {
      const stateRoot = formalDirectory(entry.options.nativeGo.dataRoot);
      return {directory: dirname(formalDirectory(entry.options.nativeGo.executable)), stateRoot,
        credentialFile: join(stateRoot, 'plugin.json')};
    }
    const record = await this.record(id);
    if (!record || entry.options.manageService === false) return undefined;
    await verifyNativeProgram(record.directory,record.native.manifest);
    return {directory:record.directory,stateRoot:record.native.dataRoot,nativeGo:nativeLaunch(record.directory,record.native),credentialFile:join(record.native.dataRoot,'plugin.json')};
  }
  async launchOptions(id: string): Promise<LocalServiceOptions> {
    const entry=this.entry(id);
    if(entry.options.manageService===false||entry.options.nativeGo)return entry.options;
    const record=await this.record(id);
    if(!record)throw new SetupError('setup_required','请先准备本工坊的 Go 程序');
    if(!record.native.instance)throw new SetupError('application_initialization_required','请显式初始化新数据或迁入已有账号；DSH 授权在工坊内单独管理。');
    return {...entry.options,nativeGo:(await this.configuration(id))!.nativeGo};
  }
  /** Explicit new-root initialization, never part of activation or repair. */
  async initialize(id:string) {
    const entry=this.entry(id);
    if(entry.pending)throw new SetupError('installation_busy','应用正在安装');
    const record=await this.record(id);if(!record)throw new SetupError('setup_required','请先准备程序');
    const release=await installationLock(this.root,id);
    try{const native=await initializeNativeApplication(this.root,record.directory,record.native,this.endpoint(id),new AbortController().signal);await privateJson(this.recordPath(id),{...record,native});}
    finally{await release();}
  }
  started(id: string) { const e = this.entry(id); e.phase = undefined; e.step = "服务已启动"; e.error = undefined; }
  stopped(id: string) { const e = this.entry(id); if (!e.pending) { e.phase = undefined; e.step = "服务已停止"; } }
  failed(id: string, error: any) {
    const entry = this.entry(id);
    if (error instanceof SetupError && error.code === "setup_required") {
      entry.phase = "missing"; entry.step = error.message; entry.error = undefined; return;
    }
    entry.phase = "failed"; entry.step = "操作失败，可重试";
    entry.error = { code: error instanceof SetupError ? error.code : "service_failed",
      message: error instanceof SetupError ? error.message : "服务操作失败，请检查安装目录中的私有日志" };
  }
  async status(): Promise<RuntimeStatus[]> {
    let ffmpeg = false;
    return Promise.all([...this.entries].map(async ([id, e]) => {
      if (e.options.nativeGo) {
        try {
          const state = await e.handle.nativeStatus();
          return {id, name:e.name, phase:state?.running ? (state.ready ? 'external' : 'failed') : 'stopped',
            step:state?.running ? (state.ready ? '原生实例已就绪' : '原生实例尚未就绪') : '原生实例已停止',
            endpoint:e.options.endpoint, installed:true, control:'native-go', version:state?.version, ffmpeg, mode:'external'} as RuntimeStatus;
        } catch (error) {
          this.failed(id, error);
          return {id,name:e.name,phase:'failed',step:e.step,endpoint:e.options.endpoint,installed:true,control:'native-go',error:e.error,ffmpeg,mode:'external'} as RuntimeStatus;
        }
      }
      let record: Record | undefined, version: string | undefined;
      try { record = await this.record(id); version = (await this.manifest(id)).version; }
      catch (error: any) { if (error.code !== "ENOENT" && !(error instanceof SetupError && error.code === "payload_missing")) this.failed(id, error); }
      if (record?.native) {
        const pending=!!e.pending;
        if(!record.native.instance)return {id,name:e.name,phase:e.phase||'awaiting_initialization',step:e.step||'等待工坊账号初始化',endpoint:e.options.endpoint,installed:true,initialized:false,version,ffmpeg,mode:'managed',control:'native-go'} as RuntimeStatus;
        try {
          const state=await e.handle.nativeStatus();
          return {id,name:e.name,phase:e.phase||(state?.running?(state.ready?(record.native.instance?'ready':'awaiting_initialization'):'failed'):'stopped'),step:pending?e.step:state?.running?'服务已启动；DSH需单独授权':'服务已停止',endpoint:e.options.endpoint,installed:true,initialized:!!record.native.instance,version,ffmpeg,mode:'managed',control:'native-go',error:e.error} as RuntimeStatus;
        } catch(error){this.failed(id,error);return {id,name:e.name,phase:'failed',step:e.step,endpoint:e.options.endpoint,installed:true,initialized:!!record.native.instance,version,ffmpeg,mode:'managed',control:'native-go',error:e.error} as RuntimeStatus;}
      }
      let ready = false;
      try { const r = await fetch(new URL("/ready", e.options.endpoint), { signal: AbortSignal.timeout(1000), redirect: "error" });
        const value = r.ok ? await r.json() : null;
        ready = value?.status === "ready" && value.application === id;
      } catch {}
      const external = e.options.manageService === false;
      const phase = e.phase || (external ? "external" : !record ? "missing" : !ready ? "stopped" : !record.native.instance ? "awaiting_initialization" : "ready");
      return { id, name: e.name, phase, step: e.step, endpoint: e.options.endpoint, installed: !!record || external, initialized: !!record?.native.instance || external,
        version, error: e.error, ffmpeg, mode: external ? "external" : "managed" };
    }));
  }
  async install(id: string) {
    const entry = this.entry(id);
    if (entry.pending) return;
    if (this.closed) throw new SetupError("setup_disposed", "安装控制已关闭");
    if (entry.options.manageService === false || entry.options.nativeGo)
      throw new SetupError("external_service", "外部服务模式使用原安装目录，不执行托管安装");
    const manifest = await this.manifest(id);
    if (!manifest.platforms.includes((process.platform + "-" + process.arch) as any))
      throw new SetupError("unsupported_platform", "此服务包首轮仅支持 macOS");
    entry.controller = new AbortController();
    const signal = entry.controller.signal;
    entry.phase = "installing"; entry.step = "校验服务资源"; entry.error = undefined;
    entry.pending = this.installNativeEntry(id,manifest,signal).catch(async error => {
      this.failed(id, signal.aborted ? new SetupError("installation_cancelled", "安装已取消，可重新开始") : error);
    }).finally(() => { entry.pending = undefined; entry.controller = undefined; });
  }
  private async installNativeEntry(id:string,manifest:NativeServiceManifest,signal:AbortSignal) {
    const entry=this.entry(id);
    await mkdir(this.root,{recursive:true,mode:0o700});
    const release=await installationLock(this.root,id);
    try {
      await installNativeManaged({root:this.root,source:entry.options.manifest!,base:await this.dataRoot(),manifest,endpoint:this.endpoint(id),previous:await this.record(id),signal,
        step:value=>{entry.step=value;},stop:()=>entry.handle.stop(),start:()=>entry.handle.start(),
        save:record=>privateJson(this.recordPath(id),record)});
      entry.phase=undefined;entry.error=undefined;
    } finally {await release();}
  }
  cancel(id: string) { this.entry(id).controller?.abort(new SetupError("installation_cancelled", "安装已取消")); }
  async unregister(id: string) {
    const entry = this.entries.get(id);
    if (!entry) return;
    entry.controller?.abort();
    await entry.pending;
    await entry.handle.settled();
    this.entries.delete(id);
  }
  async wait(id: string) { await this.entry(id).pending; }
  async start(id: string) { await this.entry(id).handle.start(); }
  async stop(id: string) { await this.entry(id).handle.stop(); }
  async resume(id: string) { await this.entry(id).handle.resume(); }
  /** Stop through the application's save barrier, then remove only program bytes. */
  async uninstall(id:string,closeWindows:()=>Promise<void>) {
    const entry=this.entry(id);
    if(entry.pending||entry.options.manageService===false||entry.options.nativeGo)throw new SetupError('installation_busy','应用正在操作或由外部入口管理');
    const path=join(this.root,'operations',id+'-uninstall.json'),release=await installationLock(this.root,id);
    try {
      let operation:any;try{operation=await readPrivateJson(path);}catch(error:any){if(error.code!=='ENOENT')throw error;}
      const record:Record|undefined=operation?.phase==='removing'?operation.record:await this.record(id);
      if(!record)throw new SetupError('setup_required','应用尚未安装');
      if(!/^[a-f0-9]{64}$/.test(record.sha256)||record.directory!==join(this.root,'services',id,record.sha256)||record.native?.manifest.id!==id)throw new SetupError('installation_record','应用安装记录无效');
      if(operation?.phase!=='removing'){
        await closeWindows();if(record.native.instance)await entry.handle.stop();
        operation={id:randomUUID(),phase:'removing',record};await privateJson(path,operation);
      }
      await rm(record.directory,{recursive:true,force:true});await rm(this.recordPath(id),{force:true});
      await privateJson(path,{...operation,phase:'complete'});entry.phase=undefined;entry.step='程序已移除，账号与业务数据保留';
    }finally{await release();}
  }
  async recoverUninstall(id:string){let operation:any;try{operation=await readPrivateJson(join(this.root,'operations',id+'-uninstall.json'));}catch(error:any){if(error.code==='ENOENT')return;throw error;}if(operation.phase==='removing')await this.uninstall(id,async()=>{});}
  endpoint(id:string){return this.entry(id).options.endpoint;}
  async dispose() {
    this.closed = true;
    for (const e of this.entries.values()) e.controller?.abort();
    await Promise.all([...this.entries.values()].map(e => e.pending));
  }
}
