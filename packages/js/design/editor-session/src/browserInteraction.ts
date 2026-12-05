export type EditorInteraction = {
  prepare(reason: "stop" | "signout"): () => void;
  settled(): Promise<void>;
  verify(): void;
  clean(): boolean;
  dispose(): void;
};
const locks = new WeakMap<HTMLElement, Set<symbol>>();

/** Lock ownership is independent of save registries and account changes. */
export function browserEditorInteraction(): EditorInteraction {
  let composing = false;
  const started = () => {
    composing = true;
  };
  const ended = () => {
    composing = false;
  };
  document.addEventListener("compositionstart", started);
  document.addEventListener("compositionend", ended);
  const unsaved = () => {
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  };
  return {
    prepare(reason) {
      if (composing) throw new Error("输入法正在组合文字，请完成输入后重试。");
      if (
        reason === "stop" &&
        [...document.querySelectorAll('[role="dialog"],dialog[open]')].some(
          (element) =>
            [...element.getClientRects()].some(
              (rect) => rect.width > 0 && rect.height > 0,
            ),
        )
      )
        throw new Error("请先完成当前编辑弹窗，再停止应用。");
      if (document.activeElement instanceof HTMLElement)
        document.activeElement.blur();
      const root = document.getElementById("root") || document.body;
      const token = Symbol();
      const owners = locks.get(root) || new Set<symbol>();
      owners.add(token);
      locks.set(root, owners);
      root.inert = true;
      return () => {
        owners.delete(token);
        if (!owners.size) {
          root.inert = false;
          locks.delete(root);
        }
      };
    },
    async settled() {
      await new Promise<void>((resolve) => {
        let frame = 0;
        const done = () => {
          clearTimeout(timer);
          cancelAnimationFrame(frame);
          resolve();
        };
        const timer = setTimeout(done, 50);
        frame = requestAnimationFrame(done);
      });
    },
    verify() {
      if (composing || unsaved())
        throw new Error("仍有未保存内容或需要恢复的草稿。");
    },
    clean() {
      return !composing && !unsaved();
    },
    dispose() {
      document.removeEventListener("compositionstart", started);
      document.removeEventListener("compositionend", ended);
    },
  };
}
