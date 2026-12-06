/** Installation control is available before the independent business service exists. */
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { access, appendFile, lstat, mkdir, readFile, realpath, rename, rm } from "node:fs/promises";
import { randomUUID } from "node:crypto";
import { LocalService, type LocalServiceOptions } from "./lifecycle.js";
import { prepareUv, runProgram } from "./runtime-bootstrap.js";
import { formalDirectory, installationLock, privateJson, readPrivateJson, serviceManifestSchema,
  SetupError, unpackService, type LegacyServiceManifest, type ServiceManifest } from "./runtime-files.js";
import {nativeLaunch,nativeSetup,nativeStateRoot,installNativeManaged,verifyNativeProgram,type NativeInstallation} from "./native-installation.js";
import type {NativeServiceManifest} from "./native-service-manifest.js";
export type { ServiceManifest } from "./runtime-files.js";
export interface ManagedServiceOptions extends LocalServiceOptions { manifest?: URL }
export type SetupPhase = "missing" | "installing" | "awaiting_authorization" | "ready" | "stopped" | "failed" | "external" | "saving" | "stopping" | "uninstalling";
export interface RuntimeStatus {
  id: string; name: string; phase: SetupPhase; step: string; endpoint: string;
  installed: boolean; authorized?: boolean; version?: string; error?: { code: string; message: string };
  control?: "native-go";
  ffmpeg: boolean; mode: "managed" | "external";
}
interface Record { directory: string; sha256: string; version: string; account?: string; python?: string; native?:NativeInstallation }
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
  async stop(lockPython?: string) {
    if (!this.local && await this.manager.isNative(this.id)) {
      try { this.local = new LocalService(await this.manager.launchOptions(this.id)); }
      catch(error) { if(error instanceof SetupError && error.code === "setup_authorization_required") return; throw error; }
    }
    await this.local?.stop(lockPython); this.local = undefined; this.manager.stopped(this.id);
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
    if (!/^(core|dsh-[a-z][a-z0-9-]{0,79})$/.test(options.id)) throw new SetupError("service_id", "服务标识无效");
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
      if(value.native) {
        if(value.native.runtime!=="go"||value.native.manifest.id!==id||value.native.manifest.sha256!==value.sha256||value.native.dataRoot!==nativeStateRoot(await this.dataRoot(),id))throw new SetupError("installation_record","原生安装登记与存储位置不匹配");
      }
      return value;
    } catch (e: any) { if (e.code === "ENOENT") return undefined; throw e; }
  }
  private async manifest(id: string): Promise<ServiceManifest> {
    const entry = this.entry(id);
    if (!entry.options.manifest) throw new SetupError("payload_missing", "此安装包未携带独立服务，请更新插件或指定外部服务目录");
    const value = serviceManifestSchema.parse(JSON.parse(await readFile(entry.options.manifest, "utf8")));
    if (value.id !== id || value.package !== "@dsh-plugin-fpl/" + (id === "core" ? "dsh-core" : id))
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
  async isNative(id: string) { return !!this.entry(id).options.nativeGo || !!(await this.record(id))?.native; }
  async configuration(id: string) {
    const entry = this.entry(id);
    if (entry.options.nativeGo) {
      const stateRoot = formalDirectory(entry.options.nativeGo.dataRoot);
      return {directory: dirname(formalDirectory(entry.options.nativeGo.executable)), stateRoot,
        credentialFile: id === 'core' ? undefined : join(stateRoot, 'plugin.json')};
    }
    const record = await this.record(id);
    if (!record || entry.options.serviceDirectory || entry.options.manageService === false) return undefined;
    if (record.native) {
      await verifyNativeProgram(record.directory,record.native.manifest);
      return {directory:record.directory,stateRoot:record.native.dataRoot,nativeGo:nativeLaunch(record.directory,record.native),credentialFile:id=== "core"?undefined:join(record.native.dataRoot,"plugin.json")};
    }
    const base = await this.dataRoot(), stateRoot = id === "core" ? join(base, "core") : join(base, "workshops", id);
    return { directory: record.directory, stateRoot, lockPython: record.python, credentialFile: id === "core" ? undefined : join(stateRoot, "plugin.json") };
  }
  async launchOptions(id: string): Promise<LocalServiceOptions> {
    const entry = this.entry(id);
    if (entry.options.manageService === false || entry.options.serviceDirectory || entry.options.nativeGo) return entry.options;
    const current = await this.configuration(id);
    if (current?.nativeGo) {
      if(id!=="core"&&!(await this.record(id))?.account)throw new SetupError("setup_authorization_required","程序已准备，请先在Core批准服务连接；DSH随后单独授权。");
      return {...entry.options,nativeGo:current.nativeGo};
    }
    if (current) return { ...entry.options, serviceDirectory: current.directory, stateRoot: current.stateRoot, lockPython: current.lockPython };
    // Continue accepting old locally generated path descriptors without publishing new ones.
    try {
      const descriptor = JSON.parse(await readFile(entry.options.installation, "utf8"));
      if (descriptor.version === 1 && descriptor.id === id && descriptor.repository) return entry.options;
    } catch (e: any) { if (e.code !== "ENOENT") throw e; }
    throw new SetupError("setup_required", "请在 FPL 安装与连接设置中安装独立服务");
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
    try { await runProgram("ffmpeg", ["-version"], process.cwd()); await runProgram("ffprobe", ["-version"], process.cwd()); ffmpeg = true; } catch {}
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
        if(id!=="core"&&!record.account)return {id,name:e.name,phase:e.phase||'awaiting_authorization',step:e.step||'服务待连接；DSH待授权',endpoint:e.options.endpoint,installed:true,authorized:false,version,ffmpeg,mode:'managed',control:'native-go'} as RuntimeStatus;
        try {
          const state=await e.handle.nativeStatus();
          return {id,name:e.name,phase:e.phase||(state?.running?(state.ready?(record.account?'ready':'awaiting_authorization'):'failed'):'stopped'),step:pending?e.step:state?.running?'服务已启动；DSH需单独授权':'服务已停止',endpoint:e.options.endpoint,installed:true,authorized:!!record.account,version,ffmpeg,mode:'managed',control:'native-go',error:e.error} as RuntimeStatus;
        } catch(error){this.failed(id,error);return {id,name:e.name,phase:'failed',step:e.step,endpoint:e.options.endpoint,installed:true,authorized:!!record.account,version,ffmpeg,mode:'managed',control:'native-go',error:e.error} as RuntimeStatus;}
      }
      let ready = false;
      try { const r = await fetch(new URL("/ready", e.options.endpoint), { signal: AbortSignal.timeout(1000), redirect: "error" });
        const value = r.ok ? await r.json() : null;
        ready = value?.status === "ready" && (id === "core" ? !value.application || value.application === "dsh-core" : value.application === id);
      } catch {}
      const external = !!e.options.serviceDirectory || e.options.manageService === false;
      const phase = e.phase || (external ? "external" : !record ? "missing" : !ready ? "stopped" : !record.account ? "awaiting_authorization" : "ready");
      return { id, name: e.name, phase, step: e.step, endpoint: e.options.endpoint, installed: !!record || external, authorized: !!record?.account || external,
        version, error: e.error, ffmpeg, mode: external ? "external" : "managed" };
    }));
  }
  async install(id: string) {
    const entry = this.entry(id);
    if (entry.pending) return;
    if (this.closed) throw new SetupError("setup_disposed", "安装控制已关闭");
    if (entry.options.serviceDirectory || entry.options.manageService === false || entry.options.nativeGo)
      throw new SetupError("external_service", "外部服务模式使用原安装目录，不执行托管安装");
    const manifest = await this.manifest(id);
    if (!manifest.platforms.includes((process.platform + "-" + process.arch) as any))
      throw new SetupError("unsupported_platform", "此服务包首轮仅支持 macOS");
    entry.controller = new AbortController();
    const signal = entry.controller.signal;
    entry.phase = "installing"; entry.step = "校验服务资源"; entry.error = undefined;
    entry.pending = (manifest.protocol===2?this.installNativeEntry(id,manifest,signal):this.installEntry(id, manifest, signal)).catch(async error => {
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
  private async installEntry(id: string, manifest: LegacyServiceManifest, signal: AbortSignal) {
    const entry = this.entry(id);
    await mkdir(this.root, { recursive: true, mode: 0o700 });
    const release = await installationLock(this.root, id);
    const directory = join(this.root, "services", id, manifest.sha256), staging = directory + ".preparing";
    let prepared = false, activated = false, stopped = false;
    let previous: Record | undefined;
    const backup = directory + ".repair-" + randomUUID();
    let backedUp = false;
    try {
      previous = await this.record(id);
      await rm(staging, { recursive: true, force: true });
      await mkdir(staging, { recursive: true, mode: 0o700 });
      await unpackService(manifest, new URL(manifest.payload, entry.options.manifest!), staging, signal);
      entry.step = "准备固定 Python 与隔离依赖";
      const uv = await prepareUv(this.root, signal), core = id === "core";
      const toolEnv = { UV_CACHE_DIR: join(this.root, "cache", "uv"), UV_PYTHON_INSTALL_DIR: join(this.root, "tools", "python"), UV_PYTHON_BIN_DIR: join(this.root, "tools", "python-bin"), UV_PYTHON_PREFERENCE: "only-managed", VIRTUAL_ENV: undefined };
      const findPython = async () => {
        const result = await runProgram(uv, ["python", "find", manifest.python], this.root, signal, toolEnv);
        const program = result.stdout.trim();
        if (!program.startsWith(join(this.root, "tools", "python") + "/")) throw new SetupError("python_location", "托管 Python 不在指定运行目录");
        return program;
      };
      let python: string | undefined;
      if (previous) {
        try { python = await findPython(); }
        catch {
          signal.throwIfAborted();
          await runProgram(uv, ["python", "install", "--no-bin", manifest.python], this.root, signal, toolEnv);
          python = await findPython();
        }
      }
      // Code is prepared separately. Python environments must be created at their
      // final path because editable installs and script shebangs retain that path.
      if (previous?.sha256 === manifest.sha256) {
        entry.step = "停止服务并重建环境";
        await entry.handle.stop(python); stopped = true;
        await rename(directory, backup); backedUp = true;
      } else await rm(directory, { recursive: true, force: true });
      await rename(staging, directory); prepared = true;
      const env = { ...toolEnv, UV_PROJECT_ENVIRONMENT: join(directory, core ? ".runtime/worker-venv" : ".runtime/venv"), UV_NO_PROGRESS: "1" };
      try {
        await runProgram(uv, ["sync", "--locked", "--no-dev", "--python", manifest.python, ...(core ? ["--project", join(directory, "python")] : [])], directory, signal, env);
      } catch (error: any) {
        await mkdir(join(this.root, "logs"), { recursive: true, mode: 0o700 });
        await appendFile(join(this.root, "logs", id + "-install.log"), String(error.stderr || error.code || "Installation failed").replace(/(Bearer\s+|[?&](?:token|key)=)[^\s&]+/gi, "$1[redacted]") + "\n", { mode: 0o600 });
        throw new SetupError("python_install", "Python 环境安装失败，请检查网络并重试；诊断保存在运行目录的 logs 中");
      }
      signal.throwIfAborted();
      python ||= await findPython();
      entry.step = "切换已校验的服务版本";
      if (previous && !stopped) { await entry.handle.stop(python); stopped = true; }
      await privateJson(this.recordPath(id), { directory, sha256: manifest.sha256, version: manifest.version, account: previous?.account, python });
      entry.step = "启动并检查服务";
      await entry.handle.start(); activated = true;
      await this.resumeRetained(id);
    } catch (error) {
      const detail = String((error as any)?.stderr || (error as any)?.message || "Installation failed").slice(-16384)
        .replace(/(Bearer\s+|[?&](?:token|key|api_key)=)[^\s&]+/gi, "$1[redacted]")
        .replace(/(https?:\/\/)[^/\s:@]+:[^@\s/]+@/gi, "$1[redacted]@");
      await mkdir(join(this.root, "logs"), { recursive: true, mode: 0o700 });
      await appendFile(join(this.root, "logs", id + "-install.log"), detail + "\n", { mode: 0o600 });
      if (prepared) await entry.handle.stop().catch(() => {});
      if (backedUp) {
        await rm(directory, { recursive: true, force: true });
        await rename(backup, directory); backedUp = false;
      }
      if (previous) {
        await privateJson(this.recordPath(id), previous);
        if (stopped) await entry.handle.start().catch(() => {});
      } else await rm(this.recordPath(id), { force: true });
      throw error;
    } finally {
      await rm(staging, { recursive: true, force: true });
      if (backedUp && activated) await rm(backup, { recursive: true, force: true });
      if (!activated && prepared && previous?.sha256 !== manifest.sha256) await rm(directory, { recursive: true, force: true });
      await release();
    }
  }
  cancel(id: string) { this.entry(id).controller?.abort(new SetupError("installation_cancelled", "安装已取消")); }
  async unregister(id: string) {
    const entry = this.entries.get(id);
    if (!entry) return;
    entry.controller?.abort();
    await entry.pending;
    await entry.handle.settled();
    if (!entry.options.keepRunningOnDispose) await entry.handle.stop();
    this.entries.delete(id);
  }
  async wait(id: string) { await this.entry(id).pending; }
  async start(id: string) { await this.entry(id).handle.start(); }
  async stop(id: string) { await this.entry(id).handle.stop(); }
  async resume(id: string) { await this.entry(id).handle.resume(); }
  async providerCommand(id: string, args: string[]) {
    const options = await this.launchOptions(id);
    if (options.nativeGo) throw new SetupError('native_contract_unavailable', '此旧控制操作尚无 Go 公开合同，不会改用 Python 或新建替代数据。');
    let directory = options.serviceDirectory;
    if (!directory) {
      const legacy = JSON.parse(await readFile(options.installation, "utf8"));
      directory = formalDirectory(legacy.repository);
    }
    const manifest=await this.manifest(id);
    if(manifest.protocol!==1)throw new SetupError("native_contract_unavailable","此旧控制操作没有原生合同。");
    const module = id === "core" ? "dsh_core_worker" : manifest.module;
    const program = join(directory!, id === "core" ? ".runtime/worker-venv/bin/python" : ".runtime/venv/bin/python");
    return runProgram(program, ["-m", module + ".cli", ...args,
      ...(options.stateRoot ? [id === "core" ? "--root" : "--state-root", options.stateRoot] : []),
      "--port", String(new URL(options.endpoint).port)], directory!, undefined,
      { PYTHONPATH: join(directory!, "python") });
  }
  /** Calls only the owning provider, never its database. The receipt precedes removal. */
  async uninstall(id: string, closeWindows: () => Promise<void>) {
    if (id === "core") throw new SetupError("core_uninstall", "不能从应用中心卸载公共 Core");
    const entry = this.entry(id);
    if (entry.pending || entry.options.manageService === false || entry.options.serviceDirectory || entry.options.nativeGo)
      throw new SetupError("installation_busy", "应用正在操作或不由此入口托管");
    const operationPath = join(this.root, "operations", id + "-uninstall.json");
    let operation: any;
    try { operation = await readPrivateJson(operationPath); } catch (error: any) { if (error.code !== "ENOENT") throw error; }
    const previous = operation?.phase === "removing" ? operation.record : await this.record(id);
    if (!previous) throw new SetupError("setup_required", "应用尚未安装");
    if (previous.directory !== join(this.root, "services", id, previous.sha256) || !/^[a-f0-9]{64}$/.test(previous.sha256))
      throw new SetupError("installation_record", "应用安装记录无效");
    const request = operation && operation.phase !== "complete" ? operation.id : randomUUID();
    const run = async () => {
      const release = await installationLock(this.root, id);
      let removing = operation?.phase === "removing";
      const save = (phase: string) => privateJson(operationPath, {id: request, phase, record: previous});
      const control = async (action: string) => {
        const result = await this.providerCommand(id, ["hub-lifecycle", "--hub-action", action, "--operation", request]);
        return JSON.parse(result.stdout.trim());
      };
      try {
        if (!removing) {
          entry.phase = "saving"; entry.step = "正在保存所有编辑窗口"; await save("saving");
          await entry.handle.start();
          await control("begin");
          let receipt: any;
          for (let attempt = 0; attempt < 60; attempt++) {
            receipt = await control("finish");
            if (receipt.phase === "ready") break;
            if (receipt.phase === "blocked") throw new SetupError("uninstall_blocked", "已暂停卸载：" + (receipt.blockers?.some((row: any) => row.kind === "editor_not_saved") ? "请处理未保存内容、冲突或失联窗口后重试" : "任务或文件事务的最终结果仍待核对"));
            await new Promise(resolve => setTimeout(resolve, 500));
          }
          if (receipt?.phase !== "ready") throw new SetupError("save_unconfirmed", "仍有未保存或失联的编辑窗口，程序和草稿已保留");
          entry.phase = "stopping"; entry.step = "已保存，正在停止所属进程";
          await save("ready");
          await closeWindows();
          // Reconstruct a handle even after a desktop restart, then use provider stop.
          await this.providerCommand(id, ["status"]);
          const options = await this.launchOptions(id);
          const result = await runProgram(process.execPath, [join(previous.directory, "scripts/application.mjs"), "stop", "--state-root", options.stateRoot!, "--port", String(new URL(options.endpoint).port)], previous.directory, undefined, {DSH_FPL_LOCK_PYTHON: previous.python});
          void result;
          await entry.handle.stop(previous.python);
          // Persist the readback marker before the first destructive operation.
          await privateJson(join(this.root, "records", id + "-retained.json"), {version:1, operation:request, account:previous.account});
          await save("removing"); removing = true;
        }
        entry.phase = "uninstalling"; entry.step = "正在移除程序，保留业务数据";
        await rm(previous.directory, {recursive:true, force:true});
        await rm(this.recordPath(id), {force:true});
        await privateJson(join(this.root, "records", id + "-retained.json"), {version:1, operation:request, account:previous.account});
        await save("complete");
        entry.phase = undefined; entry.step = "未安装，业务数据已保留"; entry.error = undefined;
      } catch (error) {
        if (!removing) await control("resume").catch(() => {});
        entry.phase = "failed"; entry.step = "卸载暂停，程序和数据已保留";
        throw error;
      } finally { await release(); }
    };
    entry.pending = run();
    try { await entry.pending; } finally { entry.pending = undefined; }
  }
  async recoverUninstall(id: string) {
    let operation: any;
    try { operation = await readPrivateJson(join(this.root, "operations", id + "-uninstall.json")); }
    catch (error: any) { if (error.code === "ENOENT") return; throw error; }
    // The durable removing phase already proves all writers and processes stopped.
    if (operation.phase === "removing") await this.uninstall(id, async () => {});
  }
  async resumeRetained(id: string) {
    const path = join(this.root, "records", id + "-retained.json");
    let retained: any;
    try { retained = await readPrivateJson(path); } catch (error: any) { if(error.code === "ENOENT") return; throw error; }
    await this.providerCommand(id, ["hub-lifecycle", "--hub-action", "resume", "--operation", retained.operation]);
    if (retained.account) await this.authorize(id, retained.account);
    // Recreate all component lifespans after clearing the persisted stop barrier.
    const record = await this.record(id);
    await this.entry(id).handle.stop(record?.python);
    await this.entry(id).handle.start();
    await rm(path, {force:true});
  }
  async openDashboard() {
    const record=await this.record("core");
    if(record?.native) {
      await this.start("core");
      const result=JSON.parse((await nativeSetup(record.directory,record.native,"bootstrap-link")).stdout);
      const origin=new URL(this.endpoint("core")).origin;
      if(!result.needs_setup)return {url:origin+"/"};
      const url=new URL(result.url);
      if(url.origin!==origin||url.pathname!=="/setup/first-admin"||!url.hash.startsWith("#bootstrap_token="))throw new SetupError("native_setup_unconfirmed","提供方首账号地址无效");
      return {url:url.href};
    }
    const output = join(this.root, "tickets", randomUUID() + ".json");
    try {
      await this.providerCommand("core", ["dashboard", "--no-open", "--output", output]);
      return await readPrivateJson(output);
    } finally { await rm(output, { force: true }); }
  }
  endpoint(id: string) { return this.entry(id).options.endpoint; }
  async authorizationTarget(id:string) {
    const record=await this.record(id);
    if(!record?.native)await this.launchOptions(id);
    return {id,origin:new URL(this.endpoint(id)).origin,expected_account:record?.account||null};
  }
  async applyAuthorization(id: string, value: unknown) {
    const record=await this.record(id);
    if(record?.native) {
      const input=join(this.root,"tickets",randomUUID()+".json");
      try {
        await privateJson(input,value);
        const receipt=JSON.parse((await nativeSetup(record.directory,record.native,"connect-core",["--authorization-file",input])).stdout);
        if(receipt.status!=="ready"||receipt.application!==id||receipt.account_id!==(value as any)?.account_id||receipt.origin!==new URL(this.endpoint(id)).origin)throw new SetupError("setup_receipt","提供方安装回执不匹配");
        const options=nativeLaunch(record.directory,record.native);
        const state=await new (await import("./native-go-service.js")).NativeGoService(id,this.endpoint(id),options).command("status");
        await privateJson(this.recordPath(id),{...record,account:receipt.account_id,native:{...record.native,instance:state.instance}});
      } finally {await rm(input,{force:true});}
      return;
    }
    const input = join(this.root, "tickets", randomUUID() + ".json");
    try {
      await privateJson(input, value);
      await this.providerCommand(id, ["connect-core", "--authorization-file", input]);
    } finally { await rm(input, { force: true }); }
  }
  async authorize(id: string, account: string) {
    const record = await this.record(id);
    if (record) {
      if (record.account && record.account !== account) throw new SetupError("account_mismatch", "安装已属于其他账号，不会自动转移私人数据");
      await privateJson(this.recordPath(id), { ...record, account });
    }
  }
  async dispose() {
    this.closed = true;
    for (const e of this.entries.values()) e.controller?.abort();
    await Promise.all([...this.entries.values()].map(e => e.pending));
  }
}
