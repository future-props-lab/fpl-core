import type { Context, Reference } from "@fpl/core-ui/assistant-model";

type AmadeusMutation = {
  resource: string;
  projectId?: string;
  elementId?: string;
};
export type ReferenceLocation =
  "found" | "wrong-project" | "missing" | "failed";

export type AmadeusPageBridge<Source> = {
  hideAmadeus: () => Promise<void>;
  amadeusContexts: () => Promise<Context[]>;
  publishAmadeusContext: (value: Partial<Context>) => Promise<void>;
  onAmadeusContexts: (callback: (value: Context[]) => void) => () => void;
  registerElementSource: (read: () => Source) => () => void;
  currentElementSource: () => Source | undefined;
  captureElementSource: () => () => boolean;
  selectedAmadeusElements: () => Reference[];
  addAmadeusReference: (value: Reference) => Promise<void>;
  onAmadeusReference: (callback: (value: Reference) => void) => () => void;
  setAmadeusPickMode: (enabled: boolean, index?: number) => Promise<boolean>;
  onAmadeusPickCommand: (
    callback: (value: { enabled: boolean; index: number }) => void,
  ) => () => void;
  finishAmadeusPick: () => Promise<void>;
  onAmadeusPickFinished: (callback: () => void) => () => void;
  locateAmadeusReference: (value: Reference) => Promise<ReferenceLocation>;
  onAmadeusLocate: (
    callback: (value: Reference) => Promise<ReferenceLocation>,
  ) => () => void;
  publishAmadeusMutation: (value: AmadeusMutation) => Promise<void>;
  onAmadeusMutation: (callback: (value: AmadeusMutation) => void) => () => void;
};

/** Every signed-in account owns its own bus. No browser or module-global mutable state. */
export function createPageBridge<
  Item,
  Source extends { selected: () => readonly Item[] },
>(
  userId: string,
  close: () => void,
  elementReference: (source: Source, item: Item) => Reference,
): AmadeusPageBridge<Source> {
  const bus = new EventTarget();
  // Registration identity matters even when the same reader is installed twice.
  let source: { read: () => Source } | undefined;
  let locate:
    { run: (value: Reference) => Promise<ReferenceLocation> } | undefined;
  let picking = false;
  let context: Context = {
    windowId: 1,
    userId,
    accountId: userId,
    focused: true,
    path: globalThis.location?.pathname,
    title: globalThis.document?.title,
    application: "应用首页",
  };
  const emit = (name: string, detail?: unknown) =>
    bus.dispatchEvent(new CustomEvent(name, { detail }));
  function on<T>(name: string, callback: (value: T) => void) {
    const handler = (event: Event) =>
      callback((event as CustomEvent<T>).detail);
    bus.addEventListener(name, handler);
    return () => bus.removeEventListener(name, handler);
  }
  function finishPick() {
    if (!picking) return;
    picking = false;
    emit("pick", { enabled: false, index: 1 });
    emit("finished");
  }
  return {
    hideAmadeus: async () => {
      finishPick();
      close();
    },
    amadeusContexts: async () => [{ ...context }],
    publishAmadeusContext: async (value) => {
      context = {
        ...context,
        ...value,
        windowId: 1,
        userId,
        accountId: userId,
        focused: true,
      };
      emit("contexts", [{ ...context }]);
    },
    onAmadeusContexts: (callback) => on<Context[]>("contexts", callback),
    registerElementSource: (read) => {
      finishPick();
      const registration = { read };
      source = registration;
      return () => {
        if (source === registration) {
          source = undefined;
          finishPick();
        }
      };
    },
    currentElementSource: () => source?.read(),
    captureElementSource: () => {
      const registration = source;
      return () => source === registration;
    },
    selectedAmadeusElements: () => {
      const current = source?.read();
      return current
        ? current.selected().map((element) => ({
            ...elementReference(current, element),
            windowId: 1,
          }))
        : [];
    },
    addAmadeusReference: async (value) => {
      emit("reference", { ...value, windowId: 1 });
    },
    onAmadeusReference: (callback) => on<Reference>("reference", callback),
    setAmadeusPickMode: async (enabled, index = 1) => {
      if (enabled) {
        picking = true;
        emit("pick", { enabled, index });
      } else finishPick();
      return enabled;
    },
    onAmadeusPickCommand: (callback) => on("pick", callback),
    finishAmadeusPick: async () => finishPick(),
    onAmadeusPickFinished: (callback) => on("finished", callback),
    locateAmadeusReference: async (value) => {
      const handler = locate;
      const editor = source;
      if (!handler) return "wrong-project";
      const result = await handler.run(value);
      return locate === handler && source === editor ? result : "wrong-project";
    },
    onAmadeusLocate: (callback) => {
      const registration = { run: callback };
      locate = registration;
      return () => {
        if (locate === registration) locate = undefined;
      };
    },
    publishAmadeusMutation: async (value) => {
      emit("mutation", value);
    },
    onAmadeusMutation: (callback) => on("mutation", callback),
  };
}
