/** Application process control delegates to the provider Go CLI and save barrier. */
import {NativeGoService, type NativeGoOptions, type NativeGoState} from './native-go-service.js';
import {SetupError} from './runtime-files.js';
const pending = new Map<string, Promise<void>>();
function serial(key: string, action: () => Promise<void>) {
  const next = (pending.get(key) || Promise.resolve()).catch(() => {}).then(action);
  pending.set(key, next);
  void next.finally(() => {if (pending.get(key) === next) pending.delete(key);}).catch(() => {});
  return next;
}
export interface LocalServiceOptions {
  id: string; endpoint: string; nativeGo?: NativeGoOptions; manageService?: boolean;
  /** Detachment never stops the application. */
  keepRunningOnDispose?: boolean;
}
export class LocalService {
  private native?: NativeGoService;
  private readonly key: string;
  constructor(private options: LocalServiceOptions) {
    const endpoint = new URL(options.endpoint);
    if (!/^dsh-[a-z][a-z0-9-]{0,79}$/.test(options.id)) throw new Error('服务标识无效');
    if (['serviceDirectory','installation','stateRoot','lockPython'].some(key => key in options)) throw new Error('只能使用 Go 应用；不能混用旧服务目录或 Python 状态配置。');
    if (endpoint.protocol !== 'http:' || endpoint.hostname !== '127.0.0.1' || endpoint.username || endpoint.password || endpoint.search || endpoint.hash || endpoint.pathname !== '/') throw new Error('工坊连接必须是明确的本机 HTTP 地址。');
    if (options.nativeGo) this.native = new NativeGoService(options.id,endpoint.href,options.nativeGo);
    this.key=options.id+':'+endpoint.origin;
  }
  private control(action: 'start'|'stop'|'resume') {
    if(this.options.manageService===false)return Promise.resolve();
    if(!this.native)return Promise.reject(new SetupError('native_control_required','启停需要明确的 Go 应用程序和既有数据目录。'));
    return serial(this.key,async()=>{await this.native!.command(action);});
  }
  async nativeStatus(): Promise<NativeGoState|undefined> {return this.native?.command('status');}
  start(){return this.control('start');}
  stop(){return this.control('stop');}
  resume(){return this.control('resume');}
}
