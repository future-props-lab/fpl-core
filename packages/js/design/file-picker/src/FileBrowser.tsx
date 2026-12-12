import { useEditorSave } from "@fpl/editor-session";
import { useFileBrowserQueries } from "./useFileBrowserQueries";
import { FileBrowserLocationField } from "./FileBrowserLocationField";
import { FileBrowserToolbar } from "./FileBrowserToolbar";
import { FileBrowserItemCard } from "./FileBrowserItemCard";
import { useEffect, useLayoutEffect, useRef, useState, useMemo } from "react";
import { CustomSelect } from "@fpl/controls/select";
import selectStyles from "@fpl/controls/custom-select.css?inline";
import { Folder, Upload } from "lucide-react";
import { readBrowserFile } from "./fileBrowserTypes";
import type {
  FileBrowserAdapter,
  FileBrowserItem,
  FileBrowserLocation,
  FileBrowserPage,
  FileBrowserProject,
} from "./fileBrowserTypes";
import foundation from "./styles/asset-browser-foundation.css?inline";
import components from "./styles/asset-browser-components.css?inline";
import library from "./styles/file-library.css?inline";
import styles from "./file-browser.css?inline";

import { fileAccepted } from "./fileBrowserPresentation";
export { fileAccepted } from "./fileBrowserPresentation";
import {
  BrowserModal as Modal,
  BrowserPreview as Preview,
} from "./FileBrowserParts";
type Editor = {
  action: "create" | "rename" | "move" | "remove";
  item?: FileBrowserItem;
};
export type SharedFileBrowserProps = {
  adapter: FileBrowserAdapter;
  /** Account/application scope; changing it discards previews, selection and pending transfers. */
  scopeKey?: string;
  projectId?: string;
  onProjectChange?: (id: string) => void;
  writable?: boolean;
  picker?: boolean;
  compact?: boolean;
  accept?: string;
  multiple?: boolean;
  disabled?: boolean;
  onSelect?: (
    items: FileBrowserItem[],
    signal: AbortSignal,
  ) => Promise<unknown> | void;
  onChoose?: (file: File, signal: AbortSignal) => Promise<unknown> | void;
  close?: () => void;
  initialSource?: "library" | "project" | "cross";
};
export function SharedFileBrowser(props: SharedFileBrowserProps) {
  const adapter = useMemo(
    () =>
      props.scopeKey && props.adapter.forScope
        ? props.adapter.forScope({
            accountId: props.scopeKey,
            serviceOrigin: window.location.origin,
          })
        : props.adapter,
    [props.adapter, props.scopeKey],
  );
  const boundary = useMemo(
    () => crypto.randomUUID(),
    [
      props.adapter,
      props.scopeKey,
      props.projectId,
      props.writable,
      props.accept,
      props.multiple,
      props.picker,
      props.initialSource,
    ],
  );
  return <FileBrowserSession key={boundary} {...props} adapter={adapter} />;
}
function FileBrowserSession({
  adapter,
  projectId,
  onProjectChange,
  writable = true,
  picker,
  compact,
  accept,
  multiple,
  disabled,
  onSelect,
  onChoose,
  close,
  initialSource,
}: SharedFileBrowserProps) {
  const [location, setLocation] = useState<FileBrowserLocation>({
    projectId: picker && initialSource !== "project" ? undefined : projectId,
  });
  const [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [version, refresh] = useState(0);
  const { data, projects, loading, loadError, projectError, projectsLoading } =
    useFileBrowserQueries(adapter, location, version);
  const [query, setQuery] = useState(""),
    [kind, setKind] = useState("all"),
    [sort, setSort] = useState("updated");
  const [view, setView] = useState(() => {
    try {
      return localStorage.getItem(`${adapter.id}:file-view`) === "list"
        ? "list"
        : "grid";
    } catch {
      return "grid";
    }
  });
  const [preview, setPreview] = useState<FileBrowserItem>(),
    [editor, setEditor] = useState<Editor>(),
    [editorName, setEditorName] = useState(""),
    [moveFolders, setMoveFolders] = useState<FileBrowserItem[]>([]),
    [moveTarget, setMoveTarget] = useState("");
  const [busy, setBusy] = useState(false),
    [progress, setProgress] = useState(""),
    [selected, setSelected] = useState<string[]>([]),
    [tab, setTab] = useState(
      initialSource || (picker ? "library" : projectId ? "project" : "library"),
    ),
    [page, setPage] = useState(0);
  const locked = useRef(false),
    transfer = useRef<AbortController | null>(null),
    mounted = useRef(true);
  useEditorSave(async () => {
    if (locked.current) throw new Error("文件仍在传输或处理中，请完成后重试。");
  });

  const input = useRef<HTMLInputElement>(null),
    zip = useRef<HTMLInputElement>(null),
    directory = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      transfer.current?.abort();
    };
  }, []);
  useEffect(() => {
    setPage(0);
  }, [query, kind, sort, location]);
  useEffect(() => setSelected([]), [adapter, location, version]);
  useEffect(() => {
    if (editor?.action !== "move" || !adapter.folders) return;
    const controller = new AbortController();
    setMoveFolders([]);
    void adapter
      .folders(
        { source: editor.item?.source === "core" ? "core" : "application" },
        controller.signal,
      )
      .then((folders) => {
        if (!controller.signal.aborted) setMoveFolders(folders);
      })
      .catch((error) => {
        if (!controller.signal.aborted) setError(String(error));
      });
    return () => controller.abort();
  }, [adapter, editor]);
  async function run(
    action: (signal: AbortSignal) => Promise<unknown>,
    success: string,
    reload = true,
  ) {
    if (!mounted.current || !writable || locked.current || disabled) return;
    locked.current = true;
    setBusy(true);
    setError("");
    setNotice("");
    const controller = new AbortController();
    transfer.current = controller;
    try {
      await action(controller.signal);
      controller.signal.throwIfAborted();
      if (mounted.current) {
        setNotice(success);
        setEditor(undefined);
      }
    } catch (error) {
      if (mounted.current)
        setError(
          controller.signal.aborted
            ? "操作已取消，已完成的文件会保留。"
            : String(error),
        );
    } finally {
      transfer.current = null;
      locked.current = false;
      if (mounted.current) {
        setBusy(false);
        setProgress("");
        if (reload) refresh((v) => v + 1);
      }
    }
  }
  const navigate = (next: FileBrowserLocation) => {
    if (locked.current) return;
    setLocation(next);
    setQuery("");
    setError("");
    setNotice("");
    setSelected([]);
  };
  const openFolder = (item?: FileBrowserItem) =>
    navigate({
      projectId: location.projectId,
      ...(item
        ? {
            folderId: item.id,
            source: item.source === "core" ? "core" : "application",
          }
        : {}),
    });
  const files = data.items.filter(
    (item) =>
      item.name.toLocaleLowerCase().includes(query.toLocaleLowerCase()) &&
      (item.type === "folder" ||
        ((kind === "all" || item.kind === kind) && fileAccepted(item, accept))),
  );
  files.sort((a, b) =>
    a.type !== b.type
      ? a.type === "folder"
        ? -1
        : 1
      : sort === "name"
        ? a.name.localeCompare(b.name, "zh-CN")
        : sort === "size"
          ? b.size - a.size || a.key.localeCompare(b.key)
          : (b.updatedAt || "").localeCompare(a.updatedAt || "") ||
            a.name.localeCompare(b.name, "zh-CN"),
  );
  const pages = Math.max(1, Math.ceil(files.length / 100)),
    currentPage = Math.min(page, pages - 1),
    shown = files.slice(currentPage * 100, (currentPage + 1) * 100);
  const selectedItems = data.items.filter((item) =>
    selected.includes(item.key),
  );
  const availableProjects = projects.filter(
    (project) => project.id !== projectId,
  );
  const changeTab = (value: "library" | "project" | "cross") => {
    setTab(value);
    navigate({
      projectId:
        value === "project"
          ? projectId
          : value === "cross"
            ? availableProjects[0]?.id
            : undefined,
    });
  };
  const startEdit = (action: Editor["action"], item?: FileBrowserItem) => {
    setError("");
    setEditorName(item?.name || "");
    setMoveTarget("");
    setEditor({ action, item });
  };
  const choose = () =>
    void run(
      async (signal) => {
        if (onSelect) await onSelect(selectedItems, signal);
        else if (onChoose)
          for (const item of selectedItems) {
            const file = await readBrowserFile(adapter.request, item, signal);
            signal.throwIfAborted();
            await onChoose(file, signal);
            signal.throwIfAborted();
            if (mounted.current)
              setSelected((keys) => keys.filter((key) => key !== item.key));
          }
        signal.throwIfAborted();
        close?.();
      },
      "素材已选用。",
      false,
    );
  const downloadFolder = (target: FileBrowserLocation) =>
    void run(async (signal) => {
      const blob = await adapter.exportFolder!(target, signal);
      signal.throwIfAborted();
      const link = document.createElement("a");
      const url = URL.createObjectURL(blob);
      try {
        link.href = url;
        link.download = target.folderId
          ? "files.zip"
          : target.source === "core"
            ? "files-and-attachments.zip"
            : "workshop-files.zip";
        link.click();
      } finally {
        setTimeout(() => URL.revokeObjectURL(url), 0);
      }
    }, "目录已导出。");
  const toolbar = (
    <FileBrowserToolbar
      {...{
        adapter,
        picker,
        compact,
        data,
        openFolder,
        location,
        busy,
        projectsLoading,
        projectError,
        refresh,
        projects,
        navigate,
        onProjectChange,
        loading,
        files,
        writable,
        input,
        startEdit,
        downloadFolder,
        zip,
        directory,
        projectId,
        availableProjects,
        tab,
        changeTab,
        query,
        setQuery,
        kind,
        setKind,
        sort,
        setSort,
        view,
        setView,
      }}
    />
  );
  const itemCard = (item: FileBrowserItem) => (
    <FileBrowserItemCard
      key={item.key}
      {...{
        item,
        adapter,
        selected,
        picker,
        multiple,
        writable,
        busy,
        disabled,
        openFolder,
        setSelected,
        setPreview,
        startEdit,
      }}
    />
  );
  const excludedFolders = (item: FileBrowserItem) => {
    if (!editor?.item || item.source !== editor.item.source) return true;
    const seen = new Set<string>();
    let current: FileBrowserItem | undefined = item;
    while (current) {
      if (current.id === editor.item.id || seen.has(current.id)) return true;
      seen.add(current.id);
      current = moveFolders.find((folder) => folder.id === current!.parentId);
    }
    return false;
  };
  return (
    <section
      className={`file-management-page shared-file-browser${picker ? " browser-picker" : ""}${compact ? " browser-compact" : ""}`}
      aria-label={picker ? "选择文件素材" : "文件管理"}
    >
      <style>{foundation + components + library + selectStyles + styles}</style>
      <section className={`file-browser${compact ? " is-compact" : ""}`}>
        <div className="file-browser-controls">{toolbar}</div>
        <input
          ref={input}
          type="file"
          disabled={!writable || picker || disabled || busy}
          hidden
          multiple
          aria-label="选择要上传的文件"
          onChange={(event) => {
            const files = Array.from(event.target.files || []);
            event.target.value = "";
            if (files.length)
              void run(
                (signal) =>
                  adapter.upload(files, location, signal, setProgress),
                `已上传 ${files.length} 个文件。`,
              );
          }}
        />
        <input
          ref={zip}
          type="file"
          disabled={!writable || picker || disabled || busy}
          hidden
          accept=".zip"
          aria-label="选择 ZIP 归档"
          onChange={(event) => {
            const file = event.target.files?.[0];
            event.target.value = "";
            if (file)
              void run(
                (signal) => adapter.importArchive!(file, location, signal),
                "归档已导入。",
              );
          }}
        />
        <input
          ref={directory}
          type="file"
          disabled={!writable || picker || disabled || busy}
          hidden
          multiple
          {...{ webkitdirectory: "" }}
          aria-label="选择要导入的文件夹"
          onChange={(event) => {
            const files = Array.from(event.target.files || []);
            event.target.value = "";
            if (files.length)
              void run(
                (signal) => adapter.importDirectory!(files, location, signal),
                "文件夹已导入。",
              );
          }}
        />
        {Boolean(
          error || loadError || projectError || data.warnings?.length,
        ) && (
          <div className="browser-feedback is-error" role="alert">
            <span>
              {[error, loadError, projectError, ...(data.warnings || [])]
                .filter(Boolean)
                .join("；")}
            </span>
            <button
              onClick={() => {
                setError("");
                refresh((v) => v + 1);
              }}
              disabled={busy}
            >
              重试
            </button>
          </div>
        )}
        {notice && (
          <p className="browser-feedback" role="status">
            {notice}
          </p>
        )}
        {busy && (
          <div className="browser-feedback" role="status">
            <span>
              {progress || (picker ? "正在导入素材…" : "正在处理文件…")}
            </span>
            <button onClick={() => transfer.current?.abort()}>取消</button>
          </div>
        )}
        {loading ? (
          <div
            className="browser-skeletons"
            aria-label="正在读取文件"
            role="status"
          >
            {Array.from({ length: 12 }, (_, i) => (
              <div key={i} />
            ))}
          </div>
        ) : shown.length ? (
          <div className={`file-items ${view}`}>
            <div className="file-folder-collection">
              {shown.filter((item) => item.type === "folder").map(itemCard)}
            </div>
            <div className="file-asset-collection">
              {shown.filter((item) => item.type === "file").map(itemCard)}
            </div>
          </div>
        ) : !loadError && !projectError && !data.warnings?.length ? (
          <div className="file-empty">
            <Folder size={36} aria-hidden />
            <strong>
              {query || kind !== "all"
                ? "没有找到匹配的文件"
                : "这里还没有文件"}
            </strong>
            <p>
              {query || kind !== "all"
                ? "试试其他关键词，或清除筛选条件。"
                : picker
                  ? "可以切换到其他来源选择素材。"
                  : "上传文件，或新建文件夹整理素材。"}
            </p>
            {query || kind !== "all" ? (
              <button
                onClick={() => {
                  setQuery("");
                  setKind("all");
                }}
              >
                清除筛选
              </button>
            ) : (
              writable &&
              !picker && (
                <button onClick={() => input.current?.click()}>
                  <Upload size={15} />
                  上传文件
                </button>
              )
            )}
          </div>
        ) : null}
        {pages > 1 && (
          <nav className="browser-pagination" aria-label="文件分页">
            <button
              disabled={currentPage === 0}
              onClick={() => setPage((value) => value - 1)}
            >
              上一页
            </button>
            <span>
              {currentPage + 1} / {pages}
            </span>
            <button
              disabled={currentPage === pages - 1}
              onClick={() => setPage((value) => value + 1)}
            >
              下一页
            </button>
          </nav>
        )}
        {picker && (
          <footer className="browser-picker-footer">
            <span>
              {selected.length
                ? `已选择 ${selected.length} 项`
                : "选择要使用的文件"}
            </span>
            {close && (
              <button type="button" onClick={close}>
                取消
              </button>
            )}
            <button
              type="button"
              className="primary"
              disabled={!writable || !selectedItems.length || busy || disabled}
              onClick={choose}
            >
              {busy ? "正在导入…" : "使用所选素材"}
            </button>
          </footer>
        )}
      </section>
      {preview && (
        <Preview
          key={preview.key}
          adapter={adapter}
          item={preview}
          close={() => setPreview(undefined)}
        />
      )}
      {editor && (
        <Modal
          title={
            editor.action === "create"
              ? "新建文件夹"
              : editor.action === "rename"
                ? "重命名"
                : editor.action === "move"
                  ? "移动到文件夹"
                  : "移除文件"
          }
          close={() => {
            if (!busy) setEditor(undefined);
          }}
        >
          <form
            className="browser-editor"
            onSubmit={(event) => {
              event.preventDefault();
              if (
                (editor.action === "create" || editor.action === "rename") &&
                !editorName.trim()
              )
                return;
              void run(async () => {
                if (editor.action === "create")
                  await adapter.createFolder!(editorName.trim(), location);
                else if (editor.action === "rename")
                  await adapter.rename!(editor.item!, editorName.trim());
                else if (editor.action === "move")
                  await adapter.move!(
                    editor.item!,
                    moveFolders.find((folder) => folder.key === moveTarget) ||
                      null,
                  );
                else await adapter.remove!(editor.item!);
              }, "操作已完成。");
            }}
          >
            {editor.action === "create" || editor.action === "rename" ? (
              <label>
                名称
                <input
                  aria-label="名称"
                  autoFocus
                  required
                  maxLength={240}
                  value={editorName}
                  onChange={(event) => setEditorName(event.target.value)}
                  disabled={busy}
                />
              </label>
            ) : editor.action === "move" ? (
              <div className="browser-editor-field">
                <span>目标文件夹</span>
                <FileBrowserLocationField
                  label="目标文件夹"
                  title="选择目标文件夹"
                  placeholder="选择目标文件夹"
                  value={moveTarget}
                  onChange={setMoveTarget}
                  disabled={busy}
                  options={[
                    { value: "", label: "根目录" },
                    ...moveFolders
                      .filter((folder) => !excludedFolders(folder))
                      .map((folder) => ({
                        value: folder.key,
                        label: folder.name,
                      })),
                  ]}
                />
              </div>
            ) : (
              <>
                <p>{editor.item?.name}</p>
                <p>
                  {editor.item?.type === "folder"
                    ? "只能删除空文件夹。"
                    : editor.item?.source === "core"
                      ? "从文件管理中移除，已被项目引用的原件会保留。"
                      : "将调用工坊的文件移除操作；正在使用的素材会由工坊检查保护。"}
                </p>
              </>
            )}
            {error && <p role="alert">{error}</p>}
            <footer>
              <button
                type="button"
                disabled={busy}
                onClick={() => setEditor(undefined)}
              >
                取消
              </button>
              <button type="submit" disabled={busy}>
                {busy ? "正在处理…" : "确认"}
              </button>
            </footer>
          </form>
        </Modal>
      )}
    </section>
  );
}
export function FileBrowserPicker(props: SharedFileBrowserProps) {
  return (
    <Modal
      title="选择素材"
      close={() => props.close?.()}
      className="fpl-browser-picker"
    >
      <SharedFileBrowser {...props} picker />
    </Modal>
  );
}
