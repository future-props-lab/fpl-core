/** Public provider CLI consumer. Never reads control secrets, business files or saved PIDs. */
import { execFile } from "node:child_process";
import { constants } from "node:fs";
import { access, lstat, realpath } from "node:fs/promises";
import { createHash } from "node:crypto";
import { isAbsolute, sep, dirname } from "node:path";
import { promisify } from "node:util";
const execute = promisify(execFile);
const engineEnvironmentKeys = [
  "FPL_GALGAME_ENGINE_PYTHON",
  "FPL_GALGAME_ENGINE_SCRIPT",
  "FPL_VIDEO_ENGINE_PYTHON",
  "FPL_VIDEO_ENGINE_SCRIPT",
  "FPL_VIDEO_ENGINE_TOOL_DIRECTORY",
  "FPL_VIDEO_EXPORT_ENGINE_SCRIPT",
  "FPL_VIDEO_MEDIA_ENGINE_SCRIPT",
  "FPL_PRESENTATION_ENGINE_PYTHON",
  "FPL_PRESENTATION_ENGINE_SCRIPT",
  "FPL_MEDIA_ENGINE_PYTHON",
  "FPL_MEDIA_ENGINE_SCRIPT",
  "FPL_MEDIA_ENGINE_TOOL_DIRECTORY",
  "FPL_AGENT_ENGINE_PYTHON",
  "FPL_AGENT_ENGINE_SCRIPT",
  "FPL_AGENT_ENGINE_TOOL_DIRECTORY",
] as const;
export type NativeGoOptions = {
  executable: string;
  dataRoot: string;
  webRoot?: string;
  instance?: string;
  environment?: Partial<Record<(typeof engineEnvironmentKeys)[number], string>>;
};
export type NativeGoState = {
  schema_version: 1;
  service: string;
  runtime: "go";
  instance: string;
  boot_id: string;
  data_root_sha256: string;
  version: string;
  pid: number;
  origin: string;
  running: boolean;
  ready: boolean;
};
export class NativeGoError extends Error {
  constructor(
    readonly code: string,
    message: string,
    readonly state?: NativeGoState,
  ) {
    super(message);
  }
}
const fail = (message: string): never => {
  throw new NativeGoError("native_control_invalid", message);
};
function location(value: string) {
  if (!isAbsolute(value) || value.split(sep).includes(".local"))
    fail("原生服务需要正式绝对路径，不能依赖 .local。");
  return value;
}
/** Used by both provider control and setup, including helpers that merge env. */
export function nativeProviderEnvironment(
  overrides: NativeGoOptions["environment"],
): NodeJS.ProcessEnv {
  const environment: NodeJS.ProcessEnv = { ...process.env };
  // A Host's development overrides are not deployment declarations. Undefined
  // explicitly masks them even if runProgram merges the Host environment again.
  for (const key of Object.keys(environment)) {
    if (
      key.startsWith("FPL_") &&
      /(?:^|_)(?:ENGINE|SCRIPT|TOOLS?|ENV(?:IRONMENT)?)(?:_|$)/.test(key)
    )
      environment[key] = undefined;
  }
  for (const [key, value] of Object.entries(overrides || {})) {
    if (
      !engineEnvironmentKeys.some((allowed) => allowed === key) ||
      typeof value !== "string"
    )
      fail("原生引擎环境配置无效。");
    environment[key] = location(value);
  }
  return environment;
}
export class NativeGoService {
  private instance?: string;
  constructor(
    private id: string,
    private endpoint: string,
    private options: NativeGoOptions,
  ) {
    this.instance = options.instance;
  }
  private async paths(starting: boolean) {
    const executable = await realpath(location(this.options.executable));
    location(executable);
    if (!(await lstat(executable)).isFile())
      fail("原生服务入口必须是普通可执行文件。");
    await access(executable, constants.X_OK);
    const dataRoot = await realpath(location(this.options.dataRoot));
    location(dataRoot);
    if (!(await lstat(dataRoot)).isDirectory())
      fail("必须明确指定既有 Go 数据根。");
    const webRoot =
      starting && this.options.webRoot
        ? await realpath(location(this.options.webRoot))
        : undefined;
    if (webRoot && !(await lstat(webRoot)).isDirectory())
      fail("原生页面目录无效。");
    return { executable, dataRoot, webRoot };
  }
  private validate(raw: string, root: string): NativeGoState {
    let state!: NativeGoState;
    try {
      state = JSON.parse(raw);
    } catch {
      fail("原生控制命令必须返回一条 JSON 回执。");
    }
    if (
      !state ||
      state.schema_version !== 1 ||
      state.runtime !== "go" ||
      state.service !== this.id ||
      state.data_root_sha256 !==
        createHash("sha256").update(root).digest("hex") ||
      typeof state.instance !== "string" ||
      !state.instance ||
      state.instance.length > 200 ||
      typeof state.boot_id !== "string" ||
      typeof state.version !== "string" ||
      typeof state.running !== "boolean" ||
      typeof state.ready !== "boolean" ||
      !Number.isSafeInteger(state.pid) ||
      typeof state.origin !== "string"
    )
      fail("原生控制回执的提供方或数据根不匹配。");
    if (this.instance && this.instance !== state.instance)
      fail("原生服务的数据实例发生变化，请重新核对配置。");
    if (state.running) {
      if (
        state.pid <= 0 ||
        !state.version ||
        !state.boot_id ||
        new URL(state.origin).origin !== new URL(this.endpoint).origin ||
        state.origin !== new URL(this.endpoint).origin
      )
        fail("原生服务运行地址或启动标识不匹配。");
    } else if (
      state.pid !== 0 ||
      state.boot_id !== "" ||
      state.origin !== "" ||
      state.ready
    )
      fail("已停止的原生回执仍包含活动状态。");
    this.instance = state.instance;
    return state;
  }
  async command(
    action: "start" | "status" | "stop" | "resume",
  ): Promise<NativeGoState> {
    const paths = await this.paths(action === "start");
    const args = [action, "--data-root", paths.dataRoot];
    if (action === "start") {
      args.push("--port", new URL(this.endpoint).port || "80");
      if (paths.webRoot) args.push("--web-root", paths.webRoot);
    }
    const environment = nativeProviderEnvironment(this.options.environment);
    let stdout: string;
    try {
      ({ stdout } = await execute(paths.executable, args, {
        cwd: dirname(paths.executable),
        env: environment,
        timeout: 50000,
        maxBuffer: 128 * 1024,
        encoding: "utf8",
      }));
    } catch (error: any) {
      // The provider owns diagnostic detail and logs. Do not echo arbitrary process output into DSH.
      throw new NativeGoError(
        error.killed ? "native_control_timeout" : "native_command_failed",
        `原生 ${this.id} ${action} 未确认完成，请检查提供方日志；应用状态不会按 PID 推断。`,
      );
    }
    const state = this.validate(stdout, paths.dataRoot);
    if (action === "start" && (!state.running || !state.ready))
      throw new NativeGoError(
        "native_not_ready",
        "原生实例尚未就绪；保留当前实例，请检查后重试。",
        state,
      );
    if (action === "stop" && state.running)
      throw new NativeGoError(
        "native_stop_incomplete",
        "提供方尚未确认停止，保留应用与保存屏障。",
        state,
      );
    return state;
  }
}
