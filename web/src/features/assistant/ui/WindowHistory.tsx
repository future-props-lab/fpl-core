import { ChevronDown, ChevronUp, Plus, Search } from "lucide-react";
import {
  useEffect,
  useId,
  useRef,
  useState,
  type Dispatch,
  type SetStateAction,
} from "react";
import { ResponsiveImage } from "../../../shared/ui/ResponsiveImage";
import { ContextPanel } from "./ContextPanel";
import { ConversationHistoryRow } from "./ConversationHistoryRow";
import type {
  AssistantWindowProps,
  AssistantWindowController,
} from "./windowPorts";
type Controls = Pick<
  AssistantWindowController,
  | "scopedContexts"
  | "historyOpen"
  | "setHistoryOpen"
  | "search"
  | "setSearch"
  | "groups"
  | "detail"
  | "activeRun"
  | "busy"
  | "open"
  | "create"
  | "error"
  | "setError"
  | "renameItem"
  | "setRenameItem"
  | "renameTitle"
  | "setRenameTitle"
  | "setDeleteItem"
  | "rename"
>;
export function AssistantWindowHistory({
  controller,
  railOpen,
  setRailOpen,
  workshopImage,
}: {
  controller: Controls;
  railOpen: boolean;
  setRailOpen: Dispatch<SetStateAction<boolean>>;
  workshopImage: AssistantWindowProps["workshopImage"];
}) {
  const {
    scopedContexts,
    historyOpen,
    setHistoryOpen,
    search,
    setSearch,
    groups,
    detail,
    activeRun,
    busy,
    open,
    create,
    error,
    setError,
    renameItem,
    setRenameItem,
    renameTitle,
    setRenameTitle,
    setDeleteItem,
    rename,
  } = controller;
  const [renaming, setRenaming] = useState(false);
  const renameInputRef = useRef<HTMLInputElement>(null);
  const historyListRef = useRef<HTMLDivElement>(null);
  const historyRegionId = useId();
  const renameId = renameItem?.id;
  useEffect(() => {
    if (!renameId) return;
    renameInputRef.current?.focus();
    renameInputRef.current?.select();
  }, [renameId]);
  const focusHistoryTitle = (id: string) => {
    const row = Array.from(
      historyListRef.current?.querySelectorAll<HTMLElement>(
        ".amadeus-history-row",
      ) ?? [],
    ).find((item) => item.dataset.conversationId === id);
    const target =
      row?.querySelector<HTMLButtonElement>(".amadeus-history-title") ??
      historyListRef.current?.parentElement?.querySelector<HTMLInputElement>(
        ".amadeus-search input",
      );
    target?.focus();
  };
  const cancelRename = () => {
    if (!renameItem || renaming) return;
    const id = renameItem.id;
    setRenameItem(null);
    requestAnimationFrame(() => focusHistoryTitle(id));
  };
  const saveRename = async () => {
    if (!renameItem || renaming || !renameTitle.trim()) return;
    const id = renameItem.id;
    setRenaming(true);
    setError("");
    try {
      await rename(renameItem, renameTitle.trim());
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setRenaming(false);
      requestAnimationFrame(() => {
        if (renameInputRef.current) renameInputRef.current.focus();
        else focusHistoryTitle(id);
      });
    }
  };
  return (
    <aside
      className={`amadeus-side-rail${railOpen ? " is-open" : ""}`}
      aria-label="对话侧栏"
    >
      <button
        className="amadeus-rail-close"
        type="button"
        aria-label="收起对话侧栏"
        onClick={() => setRailOpen(false)}
      >
        ×
      </button>
      <ContextPanel items={scopedContexts} />
      <section
        className={`amadeus-history${historyOpen ? " is-open" : ""}`}
        aria-label="对话历史"
      >
        <div className="amadeus-history-head">
          <button
            type="button"
            className="amadeus-history-toggle"
            aria-label={historyOpen ? "收起对话历史" : "展开对话历史"}
            aria-expanded={historyOpen}
            aria-controls={historyRegionId}
            onClick={() => setHistoryOpen(!historyOpen)}
          >
            <strong>对话历史</strong>
            {historyOpen ? <ChevronUp size={15} /> : <ChevronDown size={15} />}
          </button>
          <button onClick={() => void create()}>
            <Plus size={15} />
            新建
          </button>
        </div>
        <div
          id={historyRegionId}
          className="amadeus-history-content"
          hidden={!historyOpen}
        >
          <label className="amadeus-search">
            <Search size={15} />
            <input
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="搜索对话或项目"
            />
          </label>
          <div className="amadeus-history-list" ref={historyListRef}>
            {groups.map((group) => (
              <section key={group.id}>
                <h3
                  title={
                    group.workshop
                      ? `${group.workshop.name} · ${group.name}`
                      : group.name
                  }
                >
                  {group.workshop && (
                    <ResponsiveImage
                      className="amadeus-history-workshop-avatar"
                      src={workshopImage(group.workshop.brandImage)}
                      alt=""
                      width={18}
                      height={18}
                      loading="lazy"
                    />
                  )}
                  <span>
                    {group.name}
                    {group.workshop && <small>{group.workshop.name}</small>}
                  </span>
                </h3>
                {group.items.map((item) => (
                  <ConversationHistoryRow
                    key={item.id}
                    item={item}
                    current={detail?.conversation.id === item.id}
                    status={
                      activeRun?.conversation_id === item.id
                        ? activeRun.status
                        : item.latest_run_status
                    }
                    busy={busy}
                    saving={renaming}
                    onOpen={() => void open(item.id)}
                    onRename={() => {
                      setError("");
                      setRenameItem(item);
                      setRenameTitle(item.title);
                    }}
                    onDelete={() => {
                      setError("");
                      setDeleteItem(item);
                    }}
                    rename={
                      renameItem?.id === item.id
                        ? {
                            input: renameInputRef,
                            title: renameTitle,
                            error,
                            setTitle: setRenameTitle,
                            save: () => void saveRename(),
                            cancel: cancelRename,
                          }
                        : undefined
                    }
                  />
                ))}
              </section>
            ))}
          </div>
        </div>
      </section>
    </aside>
  );
}
