import type { EditorSessionPort, EditorSessionState } from "./sessionPort";
import type { EditorInteraction } from "./browserInteraction";
import { EditorSaveRegistry } from "./saveRegistry.ts";
import { bindEditorSessionIdentity } from "./sessionIdentity.ts";
import type { EditorSessionResume } from "./closeSession";

export type EditorConnectionState = {
  connected: boolean;
  phase: EditorSessionState["phase"];
  error: string;
};
export type EditorSessionControllerOptions = {
  application: string;
  port: EditorSessionPort;
  identity(service: string, renew: boolean): string;
  retire?(service: string, id: string): void;
  pendingCloses?(service: string): string[];
  confirmClose?(service: string, id: string): void;
  registry: EditorSaveRegistry;
  interaction: EditorInteraction;
  /** Wait until React effects have observed the completed persistence queue. */
  committed?(signal: AbortSignal): Promise<void>;
  changed(state: EditorConnectionState): void;
  interval?: number;
  saveTimeoutMs?: number;
  /** List/settings pages have no persistent lease; writes register for their duration. */
  releaseIdleLeases?: boolean;
};
/** Owns one window lease. Stale scopes may finish I/O but never send a save acknowledgement. */
export class EditorSessionController {
  private abort = new AbortController();
  private active = true;
  private closed = false;
  private hidden = false;
  private renew = false;
  private supported = false;
  private connected = false;
  private sawIdle = false;
  private acknowledged = "";
  private timer?: ReturnType<typeof setInterval>;
  private flight?: Promise<void>;
  private unbind?: () => void;
  private release?: () => void;
  private state: EditorSessionState = { phase: "idle", operation: "" };
  private id = "";
  private service = "";
  private dormant = false;
  private requests = 0;
  private pendingClose = "";
  private verifiedRegistry = -1;
  private readonly options: EditorSessionControllerOptions;
  constructor(options: EditorSessionControllerOptions) {
    this.options = options;
  }
  start() {
    void this.tick();
    this.timer = setInterval(
      () => void this.tick(),
      this.options.interval || 400,
    );
  }
  private publish(error = "") {
    if (this.active)
      this.options.changed({
        connected: this.connected,
        phase: this.state.phase,
        error,
      });
  }
  private unlock() {
    this.release?.();
    this.release = undefined;
  }
  private async save(reason: "stop" | "signout") {
    this.abort.signal.throwIfAborted();
    this.release ||= this.options.interaction.prepare(reason);
    const timeout = new AbortController();
    const signal = AbortSignal.any([this.abort.signal, timeout.signal]);
    const timer = setTimeout(
      () =>
        timeout.abort(
          new Error("保存响应超时，草稿仍保留；请核对连接后重试。"),
        ),
      this.options.saveTimeoutMs ?? 12000,
    );
    let rejectAborted: (() => void) | undefined;
    try {
      await Promise.race([
        (async () => {
          await this.options.interaction.settled();
          await this.options.registry.flush(signal);
          do {
            while (this.requests) {
              signal.throwIfAborted();
              await new Promise((resolve) => setTimeout(resolve, 10));
            }
            await this.options.interaction.settled();
            signal.throwIfAborted();
            if (!this.requests && this.options.committed) {
              await this.options.committed(signal);
            }
          } while (this.requests);
          signal.throwIfAborted();
          this.options.interaction.verify();
        })(),
        new Promise<never>((_, reject) => {
          rejectAborted = () => reject(signal.reason);
          signal.addEventListener("abort", rejectAborted, { once: true });
          if (signal.aborted) rejectAborted();
        }),
      ]);
    } finally {
      clearTimeout(timer);
      if (rejectAborted) signal.removeEventListener("abort", rejectAborted);
    }
  }
  tick(): Promise<void> {
    if (!this.active || this.closed || this.hidden) return Promise.resolve();
    if (this.flight) return this.flight;
    if (
      this.dormant &&
      !this.pendingClose &&
      this.verifiedRegistry === this.options.registry.version &&
      !this.requests &&
      this.options.interaction.clean()
    )
      return Promise.resolve();
    this.flight = this.once()
      .catch((error) => {
        if (this.active)
          this.publish(error instanceof Error ? error.message : String(error));
      })
      .finally(() => {
        this.flight = undefined;
      });
    return this.flight;
  }
  private async once() {
    const { port } = this.options;
    if (this.pendingClose) {
      await port.poll(
        { id: this.pendingClose, close: true, saved: true, idle: true },
        { signal: this.abort.signal },
      );
      this.options.confirmClose?.(this.service, this.pendingClose);
      this.pendingClose = "";
      this.publish();
      if (
        this.dormant &&
        this.verifiedRegistry === this.options.registry.version &&
        !this.requests &&
        this.options.interaction.clean()
      )
        return;
    }
    const alreadyConnected = this.connected;
    if (!this.connected || this.dormant) {
      const capability = await port.inspect(this.abort.signal);
      this.abort.signal.throwIfAborted();
      this.supported = capability.supported;
      this.service = capability.serviceScope;
      this.id = this.options.identity(this.service, this.renew);
      this.renew = false;
      if (!this.supported) {
        this.dormant = false;
        this.connected = true;
        this.publish();
        return;
      }
      for (const id of this.options.pendingCloses?.(this.service) || []) {
        await port.poll({ id, close: true, saved: true, idle: true }, { signal: this.abort.signal });
        this.options.confirmClose?.(this.service, id);
      }
    }
    if (!this.supported) return;
    const state = await port.poll(
      { id: this.id },
      { signal: this.abort.signal },
    );
    this.abort.signal.throwIfAborted();
    this.state = state;
    this.connected = true;
    this.dormant = false;
    this.bind();
    if (state.phase === "blocked") this.unlock();
    if (state.phase === "idle" || state.phase === "failed") {
      this.sawIdle = true;
      this.acknowledged = "";
      this.unlock();
    }
    this.publish();
    if (
      alreadyConnected &&
      this.options.releaseIdleLeases &&
      !this.requests &&
      ["idle", "failed"].includes(state.phase) &&
      this.options.interaction.clean() &&
      await this.verifyIdle()
    ) {
      // Retire before I/O: a concurrent write must await this close, then acquire a fresh ID.
      this.dormant = true;
      this.pendingClose = this.id;
      this.retire();
      await port.poll(
        { id: this.id, close: true, saved: true, idle: true },
        { signal: this.abort.signal },
      );
      this.options.confirmClose?.(this.service, this.id);
      this.pendingClose = "";
      return;
    }
    if (
      state.phase !== "saving" ||
      !state.operation ||
      this.acknowledged === state.operation
    )
      return;
    try {
      if (!this.sawIdle)
        throw new Error("窗口仍在恢复编辑状态，请恢复运行后再停止应用。");
      await this.save("stop");
      this.abort.signal.throwIfAborted();
      await port.poll(
        { id: this.id, operation: state.operation, saved: true },
        { signal: this.abort.signal },
      );
      this.abort.signal.throwIfAborted();
      this.acknowledged = state.operation;
    } catch (error) {
      if (!this.active || this.abort.signal.aborted) return;
      const message = Array.from(
        error instanceof Error ? error.message : String(error),
      )
        .slice(0, 300)
        .join("");
      this.unlock();
      await port.poll(
        {
          id: this.id,
          operation: state.operation,
          saved: false,
          error: message,
        },
        { signal: this.abort.signal },
      );
      this.publish(message);
    }
  }
  /** A mounted save callback is not itself an unsaved draft. Drain the actual
   * queues before releasing an idle window, without blurring or locking it. */
  private async verifyIdle() {
    const verified = this.options.registry.version;
    const timeout = new AbortController();
    const signal = AbortSignal.any([this.abort.signal, timeout.signal]);
    const timer = setTimeout(() => timeout.abort(), this.options.saveTimeoutMs ?? 12000);
    let rejectAborted: (() => void) | undefined;
    try {
      await Promise.race([
        this.options.registry.flush(signal),
        new Promise<never>((_, reject) => {
          rejectAborted = () => reject(signal.reason);
          signal.addEventListener("abort", rejectAborted, { once: true });
          if (signal.aborted) rejectAborted();
        }),
      ]);
      await this.options.interaction.settled();
      signal.throwIfAborted();
      if (this.requests || verified !== this.options.registry.version ||
        !this.options.interaction.clean()) return false;
      this.verifiedRegistry = verified;
      return true;
    } catch {
      // Loading, recovery and failed saves retain the lease. Only an explicit
      // close/stop reports the error; background verification never discards it.
      return false;
    } finally {
      clearTimeout(timer);
      if (rejectAborted) signal.removeEventListener("abort", rejectAborted);
    }
  }
  private bind() {
    this.unbind ||= bindEditorSessionIdentity(
      this.options.application,
      this.id,
    );
  }
  private retire() {
    this.options.retire?.(this.service, this.id);
    this.unbind?.();
    this.unbind = undefined;
    this.renew = true;
  }
  private async reopen() {
    this.id = this.options.identity(this.service, true);
    const current = await this.options.port.poll(
      { id: this.id },
      { signal: this.abort.signal },
    );
    this.abort.signal.throwIfAborted();
    this.renew = false;
    this.bind();
    this.state = current;
    this.closed = false;
    this.dormant = false;
    if (current.phase === "idle" || current.phase === "failed") this.unlock();
    this.publish();
  }
  async close(discard = false): Promise<EditorSessionResume> {
    await this.flight;
    this.abort.signal.throwIfAborted();
    try {
      // Save callbacks perform ordinary editor writes. Keep request registration
      // available until persistence completes, then seal the lease.
      if (!discard) await this.save("signout");
      this.closed = true;
      if (this.pendingClose) {
        await this.options.port.poll(
          { id: this.pendingClose, close: true, saved: true, idle: true },
          { signal: this.abort.signal, keepalive: true },
        );
        this.options.confirmClose?.(this.service, this.pendingClose);
        this.pendingClose = "";
      }
      if (this.supported && !this.dormant) {
        await this.options.port.poll(
          { id: this.id },
          { signal: this.abort.signal },
        );
        this.abort.signal.throwIfAborted();
        // Even an unknown close result may have sealed the old ID server-side.
        this.pendingClose = this.id;
        this.retire();
        await this.options.port.poll(
          {
            id: this.id,
            close: true,
            saved: true,
          },
          { signal: this.abort.signal, keepalive: true },
        );
        this.options.confirmClose?.(this.service, this.id);
        this.pendingClose = "";
      }
    } catch (error) {
      if (!this.supported) {
        this.closed = false;
        this.unlock();
      } else {
        // Registration can be refused while the service is paused. Keep the
        // controller retryable so a later resume can reconnect and unlock it.
        this.closed = false;
        try {
          if (this.renew) await this.reopen();
          else {
            this.closed = false;
            await this.tick();
          }
        } catch {
          /* Keep the editor locked until registration is verified. */
        }
      }
      throw error;
    }
    return async () => {
      if (!this.active) return;
      if (this.supported && !this.dormant) await this.reopen();
      else {
        this.closed = false;
        this.unlock();
      }
    };
  }
  pageHide() {
    if (!this.active || this.closed || this.hidden) return;
    this.hidden = true;
    // Cancel before sending close: a queued heartbeat must not revive the lease.
    this.abort.abort();
    if (this.pendingClose) {
      const pending = this.pendingClose, service = this.service;
      void this.options.port
        .poll({ id: pending, close: true, saved: true, idle: true }, { keepalive: true })
        .then(() => this.options.confirmClose?.(service, pending))
        .catch(() => {});
    }
    if (
      !this.supported ||
      this.dormant ||
      !this.id ||
      this.requests ||
      (this.state.phase === "saving" && this.acknowledged !== this.state.operation) ||
      (this.options.releaseIdleLeases && this.options.registry.size > 0 &&
        this.verifiedRegistry !== this.options.registry.version) ||
      !this.options.interaction.clean()
    )
      return;
    this.retire();
    const id = this.id, service = this.service;
    void this.options.port
      .poll({ id, close: true, saved: true }, { keepalive: true })
      .then(() => this.options.confirmClose?.(service, id))
      .catch(() => {});
  }
  async pageShow() {
    if (!this.active || !this.hidden) return;
    await this.flight;
    if (!this.active) return;
    this.abort = new AbortController();
    this.hidden = false;
    this.connected = false;
    this.dormant = false;
    this.publish();
    await this.tick();
  }
  /** Never wait for an active save flight: save callbacks themselves perform writes. */
  async beginRequest(): Promise<() => void> {
    if (!this.active || this.hidden || this.closed)
      throw new Error("编辑窗口已关闭，请重新连接。");
    this.requests++;
    this.verifiedRegistry = -1;
    try {
      if (!this.connected || this.dormant) {
        await this.flight;
        await this.tick();
      }
      this.abort.signal.throwIfAborted();
      if (this.supported && (!this.connected || this.dormant))
        throw new Error("编辑连接尚未确认，请重试。");
      let released = false;
      return () => {
        if (!released) {
          released = true;
          this.requests--;
        }
      };
    } catch (error) {
      this.requests--;
      throw error;
    }
  }
  dispose() {
    this.pageHide();
    this.active = false;
    this.abort.abort();
    clearInterval(this.timer);
    this.unbind?.();
    this.unlock();
    this.options.interaction.dispose();
  }
}
