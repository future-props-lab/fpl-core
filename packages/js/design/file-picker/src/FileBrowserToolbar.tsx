import type { Dispatch, SetStateAction, RefObject } from "react";
import {
  Upload,
  FolderPlus,
  FileArchive,
  Download,
  Search,
  Grid2X2,
  List,
  FolderInput,
  RefreshCw,
  X,
} from "lucide-react";
import { CustomSelect } from "@fpl/controls/select";
import { FileBrowserLocationField } from "./FileBrowserLocationField";
import { BrowserMenu as Menu } from "./FileBrowserParts";
import { kindNames } from "./fileBrowserPresentation";
import type {
  FileBrowserAdapter,
  FileBrowserItem,
  FileBrowserLocation,
  FileBrowserPage,
  FileBrowserProject,
} from "./fileBrowserTypes";
type Props = {
  adapter: FileBrowserAdapter;
  picker?: boolean;
  compact?: boolean;
  close?: () => void;
  data: FileBrowserPage;
  openFolder: (item?: FileBrowserItem) => void;
  location: FileBrowserLocation;
  busy: boolean;
  projectsLoading: boolean;
  projectError: string;
  refresh: Dispatch<SetStateAction<number>>;
  projects: FileBrowserProject[];
  navigate: (location: FileBrowserLocation) => void;
  onProjectChange?: (id: string) => void;
  loading: boolean;
  files: FileBrowserItem[];
  writable: boolean;
  input: RefObject<HTMLInputElement | null>;
  zip: RefObject<HTMLInputElement | null>;
  directory: RefObject<HTMLInputElement | null>;
  startEdit: (
    action: "create" | "rename" | "move" | "remove",
    item?: FileBrowserItem,
  ) => void;
  downloadFolder: (location: FileBrowserLocation) => void;
  projectId?: string;
  availableProjects: FileBrowserProject[];
  tab: string;
  changeTab: (tab: "library" | "project" | "cross") => void;
  query: string;
  setQuery: Dispatch<SetStateAction<string>>;
  kind: string;
  setKind: Dispatch<SetStateAction<string>>;
  sort: string;
  setSort: Dispatch<SetStateAction<string>>;
  view: string;
  setView: Dispatch<SetStateAction<string>>;
};
export function FileBrowserToolbar({
  adapter,
  picker,
  compact,
  close,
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
}: Props) {
  return (
    <>
      <div className="file-browser-toolbar">
        <div className="file-location">
          <nav className="file-breadcrumb" aria-label="文件夹路径">
            <button type="button" onClick={() => openFolder()}>
              <span role="heading" aria-level={1}>
                {picker ? (compact ? "全部文件" : "选择素材") : "文件管理"}
              </span>
            </button>
            {data.breadcrumbs.map((item) => (
              <span key={item.key}>
                <i aria-hidden>/</i>
                <button onClick={() => openFolder(item)}>{item.name}</button>
              </span>
            ))}
          </nav>
          {!picker && (
            <FileBrowserLocationField
              label="项目范围"
              value={location.projectId || ""}
              disabled={busy}
              loading={projectsLoading}
              error={projectError}
              onRetry={() => refresh((value) => value + 1)}
              options={[
                {
                  value: "",
                  label: "文件库",
                  description: "浏览工坊文件，不限于单个项目",
                },
                ...projects.map((project) => ({
                  value: project.id,
                  label: project.title,
                })),
              ]}
              onChange={(value) => {
                navigate({ projectId: value || undefined });
                onProjectChange?.(value);
              }}
            />
          )}
          {!loading && (
            <small>
              {files.filter((x) => x.type === "folder").length} 个文件夹 ·{" "}
              {files.filter((x) => x.type === "file").length} 个文件
            </small>
          )}
        </div>
        <div className="file-primary-actions">
          {writable && !picker && (
            <>
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={() => input.current?.click()}
              >
                <Upload aria-hidden />
                上传文件
              </button>
              {!location.projectId && adapter.createFolder && (
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => startEdit("create")}
                >
                  <FolderPlus aria-hidden />
                  新建文件夹
                </button>
              )}
              <Menu label="更多操作">
                {adapter.exportFolder && !location.projectId && (
                  <button
                    role="menuitem"
                    disabled={busy}
                    onClick={() => downloadFolder(location)}
                  >
                    <Download size={15} />
                    {location.source || location.folderId
                      ? "导出当前目录"
                      : "导出工坊文件"}
                  </button>
                )}
                {adapter.exportFolder &&
                  !location.projectId &&
                  !location.source &&
                  !location.folderId &&
                  data.items.some((item) => item.source === "core") && (
                    <button
                      role="menuitem"
                      disabled={busy}
                      onClick={() => downloadFolder({ source: "core" })}
                    >
                      <Download size={15} />
                      导出文件与附件
                    </button>
                  )}
                {adapter.importArchive && !location.projectId && (
                  <button
                    role="menuitem"
                    disabled={busy}
                    onClick={() => zip.current?.click()}
                  >
                    <FileArchive size={15} />
                    导入 ZIP
                  </button>
                )}
                {adapter.importDirectory && !location.projectId && (
                  <button
                    role="menuitem"
                    disabled={busy}
                    onClick={() => directory.current?.click()}
                  >
                    <FolderInput size={15} />
                    导入文件夹
                  </button>
                )}
                <button
                  role="menuitem"
                  disabled={busy}
                  onClick={() => refresh((v) => v + 1)}
                >
                  <RefreshCw size={15} />
                  刷新
                </button>
              </Menu>
            </>
          )}
          {picker && close && (
            <button aria-label="关闭素材选择" onClick={close}>
              <X />
            </button>
          )}
        </div>
      </div>
      {picker && (
        <div
          className="browser-source-tabs"
          role="tablist"
          aria-label="素材来源"
        >
          <button
            role="tab"
            aria-selected={tab === "library"}
            disabled={busy}
            onClick={() => changeTab("library")}
          >
            文件库
          </button>
          {projectId && (
            <button
              role="tab"
              aria-selected={tab === "project"}
              disabled={busy}
              onClick={() => changeTab("project")}
            >
              本项目
            </button>
          )}
          <button
            role="tab"
            aria-selected={tab === "cross"}
            disabled={busy || !availableProjects.length}
            onClick={() => changeTab("cross")}
          >
            其他项目
          </button>
          {tab === "cross" && (
            <FileBrowserLocationField
              label="来源项目"
              value={location.projectId || ""}
              disabled={busy}
              loading={projectsLoading}
              error={projectError}
              onRetry={() => refresh((value) => value + 1)}
              options={availableProjects.map((project) => ({
                value: project.id,
                label: project.title,
              }))}
              onChange={(value) => navigate({ projectId: value })}
            />
          )}
        </div>
      )}
      <div className="file-browser-filters">
        <label>
          <Search aria-hidden />
          <input
            aria-label="搜索文件或文件夹"
            placeholder="搜索文件或文件夹"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
        </label>
        <CustomSelect
          ariaLabel="文件类型"
          className="browser-filter-select"
          value={kind}
          onChange={setKind}
          options={[
            { value: "all", label: "全部类型" },
            ...Object.entries(kindNames).map(([value, label]) => ({
              value,
              label,
            })),
          ]}
        />
        <CustomSelect
          ariaLabel="文件排序"
          className="browser-filter-select"
          value={sort}
          onChange={setSort}
          options={[
            { value: "updated", label: "最近更新" },
            { value: "name", label: "按名称" },
            { value: "size", label: "按大小" },
          ]}
        />
        <div className="file-view-toggle" role="group" aria-label="文件视图">
          {(
            [
              ["grid", Grid2X2, "卡片视图"],
              ["list", List, "列表视图"],
            ] as const
          ).map(([value, Icon, label]) => (
            <button
              type="button"
              key={value}
              aria-label={label}
              aria-pressed={view === value}
              className={view === value ? "active" : ""}
              onClick={() => {
                setView(value);
                try {
                  localStorage.setItem(`${adapter.id}:file-view`, value);
                } catch {
                  /* Storage may be unavailable. */
                }
              }}
            >
              <Icon aria-hidden />
            </button>
          ))}
        </div>
      </div>
    </>
  );
}
