/** @jsxRuntime automatic */
import {
  createContext,
  useContext,
  useLayoutEffect,
  Suspense,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ComponentType,
  type Context,
  type CSSProperties,
  type ReactNode,
} from "react";
import type { AmadeusPageBridge } from "./pageBridge";
import { OPEN_ASSISTANT } from "./events";
import { amadeusTabKey, readTabState, writeTabState } from "./tabState";

const AssistantSplitMinimum = createContext<
  ((width: number | undefined) => void) | null
>(null);

export function useAssistantSplitMinimum(width: number) {
  const setMinimum = useContext(AssistantSplitMinimum);
  useLayoutEffect(() => {
    if (!setMinimum) return;
    setMinimum(width);
    return () => setMinimum(undefined);
  }, [setMinimum, width]);
}

const splitMinWidth = 1100;
const splitSpacing = 6;
const minPageWidth = 600;
const minAssistantWidth = 400;

type PageProps<Session> = {
  session: Session;
  children: ReactNode;
  workspaceOnly?: boolean;
};

type LayoutPorts<Session, Source> = {
  ownerOf: (session: Session) => string;
  service: string;
  AmadeusPageContext: Context<AmadeusPageBridge<Source> | null>;
  createPageBridge: (
    owner: string,
    close: () => void,
  ) => AmadeusPageBridge<Source>;
  AssistantElements: Context<
    AmadeusPageBridge<Source>["registerElementSource"] | null
  >;
  SourceHost: ComponentType;
  Window: ComponentType<{
    session: Session;
    standalone?: boolean;
    splitLayout?: { active: boolean; toggle: () => void };
  }>;
  loading: ReactNode;
  SplitResizeHandle: ComponentType<{
    panelId: string;
    width: number;
    preferredWidth: number | null;
    min: number;
    max: number;
    onResize: (width: number | null) => void;
  }>;
};

function useSplitLayout(preferredWidth: number | null) {
  const [viewportWidth, setViewportWidth] = useState(() => window.innerWidth);
  const [workspaceWidth, setWorkspaceWidth] = useState(viewportWidth);
  const [pageMinimum, setPageMinimum] = useState<number>();
  const workspace = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const resize = () => setViewportWidth(window.innerWidth);
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, []);
  useEffect(() => {
    const element = workspace.current;
    if (!element) return;
    const measure = () => setWorkspaceWidth(element.clientWidth);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const narrow = viewportWidth <= 700;
  const maxAssistantWidth =
    workspaceWidth - (pageMinimum ?? minPageWidth) - 2 * splitSpacing;
  const canSplit =
    viewportWidth >= splitMinWidth && maxAssistantWidth > minAssistantWidth;
  const defaultAssistantWidth =
    Math.min(600, Math.round(viewportWidth * 0.37)) - splitSpacing;
  const assistantWidth = Math.min(
    maxAssistantWidth,
    Math.max(minAssistantWidth, preferredWidth ?? defaultAssistantWidth),
  );
  return {
    workspace,
    setPageMinimum,
    canSplit,
    narrow,
    assistantWidth,
    maxAssistantWidth,
  };
}

function usePaneFocus<Source>(
  bridge: AmadeusPageBridge<Source>,
  workspaceOnly: boolean,
  panelOpen: boolean,
  setOpen: (open: boolean) => void,
) {
  const [picking, setPicking] = useState(false);
  const returnFocus = useRef<HTMLElement | null>(null);
  const pane = useRef<HTMLElement | null>(null);
  const focusComposerAfterPick = useRef(false);
  useEffect(() => {
    if (workspaceOnly) return;
    const show = () => {
      const active = document.activeElement;
      if (active instanceof HTMLElement && !pane.current?.contains(active)) {
        returnFocus.current = active;
      }
      setOpen(true);
      pane.current?.focus();
    };
    window.addEventListener(OPEN_ASSISTANT, show);
    return () => window.removeEventListener(OPEN_ASSISTANT, show);
  }, [workspaceOnly, setOpen]);
  useEffect(() => {
    const pick = bridge.onAmadeusPickCommand(({ enabled }) =>
      setPicking(enabled),
    );
    const finish = bridge.onAmadeusPickFinished(() => {
      focusComposerAfterPick.current = true;
      setPicking(false);
    });
    return () => {
      pick();
      finish();
    };
  }, [bridge]);
  useEffect(() => {
    if (!panelOpen) {
      focusComposerAfterPick.current = false;
      returnFocus.current?.focus();
      returnFocus.current = null;
      return;
    }
    if (picking) return;
    if (focusComposerAfterPick.current) {
      focusComposerAfterPick.current = false;
      pane.current
        ?.querySelector<HTMLTextAreaElement>(
          'textarea[aria-label="向 Amadeus 提问"]',
        )
        ?.focus({ preventScroll: true });
    } else {
      pane.current?.focus();
    }
    const escape = (event: KeyboardEvent) => {
      if (
        !event.defaultPrevented &&
        event.key === "Escape" &&
        !document.querySelector('[data-state="open"][role="dialog"]')
      ) {
        void bridge.hideAmadeus();
      }
    };
    window.addEventListener("keydown", escape);
    return () => window.removeEventListener("keydown", escape);
  }, [panelOpen, picking, bridge]);
  return { pane, picking };
}

/** Assemble once per workshop. Only the layout knows about pane preferences. */
export function createAssistantPageLayout<Session, Source>({
  ownerOf,
  service,
  AmadeusPageContext,
  createPageBridge,
  AssistantElements,
  SourceHost,
  Window: Assistant,
  loading,
  SplitResizeHandle,
}: LayoutPorts<Session, Source>) {
  function AmadeusWorkspace({ session }: { session: Session }) {
    return (
      <section className="amadeus-workspace" aria-label="Amadeus">
        <Suspense fallback={loading}>
          <Assistant session={session} standalone />
        </Suspense>
      </section>
    );
  }

  function AmadeusPageProvider(props: PageProps<Session>) {
    const owner = ownerOf(props.session);
    const tabKey = amadeusTabKey(owner, "pane", service);
    // Remount before reading or persisting another account's preferences.
    return (
      <AccountPage key={tabKey} {...props} owner={owner} tabKey={tabKey} />
    );
  }

  function AccountPage({
    owner,
    tabKey,
    session,
    children,
    workspaceOnly = false,
  }: PageProps<Session> & { owner: string; tabKey: string }) {
    const [saved] = useState(() =>
      readTabState<{
        open: boolean;
        split: boolean;
        width: number | null;
      }>(tabKey),
    );
    const [open, setOpen] = useState(saved?.open === true);
    const panelOpen = open && !workspaceOnly;
    const [preferredWidth, setPreferredWidth] = useState<number | null>(
      typeof saved?.width === "number" && Number.isFinite(saved.width)
        ? saved.width
        : null,
    );
    const [split, setSplit] = useState(saved?.split !== false);
    useEffect(() => {
      writeTabState(tabKey, { open, split, width: preferredWidth });
    }, [tabKey, open, split, preferredWidth]);
    const bridge = useMemo(
      () =>
        createPageBridge(owner, () => {
          setOpen(false);
        }),
      [owner],
    );
    const { pane, picking } = usePaneFocus(
      bridge,
      workspaceOnly,
      panelOpen,
      setOpen,
    );
    const {
      workspace,
      setPageMinimum,
      canSplit,
      narrow,
      assistantWidth,
      maxAssistantWidth,
    } = useSplitLayout(preferredWidth);
    const showSplit = panelOpen && split && canSplit && !picking;
    const panelId = useId();
    return (
      <AmadeusPageContext value={bridge}>
        <div
          ref={workspace}
          className="website-workspace"
          data-assistant-layout={showSplit ? "split" : undefined}
          style={
            showSplit
              ? ({
                  "--assistant-split-spacing": `${splitSpacing}px`,
                  "--assistant-split-width": `${assistantWidth}px`,
                } as CSSProperties)
              : undefined
          }
        >
          <div className="website-page" inert={panelOpen && narrow && !picking}>
            <AssistantSplitMinimum value={setPageMinimum}>
              <AssistantElements value={bridge.registerElementSource}>
                {children}
              </AssistantElements>
            </AssistantSplitMinimum>
          </div>
          <SourceHost />
          {showSplit && (
            <SplitResizeHandle
              panelId={panelId}
              width={assistantWidth}
              preferredWidth={preferredWidth}
              min={minAssistantWidth}
              max={maxAssistantWidth}
              onResize={setPreferredWidth}
            />
          )}
          {panelOpen && (
            <aside
              id={panelId}
              ref={pane}
              tabIndex={-1}
              className="website-assistant"
              aria-label="Amadeus 助手"
              hidden={picking}
            >
              <Suspense fallback={loading}>
                <Assistant
                  session={session}
                  splitLayout={
                    canSplit
                      ? {
                          active: showSplit,
                          toggle: () => setSplit((value) => !value),
                        }
                      : undefined
                  }
                />
              </Suspense>
            </aside>
          )}
        </div>
      </AmadeusPageContext>
    );
  }

  return { AmadeusPageProvider, AmadeusWorkspace };
}
