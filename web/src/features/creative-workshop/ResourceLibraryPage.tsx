import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  ArrowLeft,
  ArrowUpRight,
  Box,
  Check,
  Download,
  FolderGit2,
  GitBranch,
  Layers,
  LayoutTemplate,
  Package,
  RefreshCw,
  Search,
  Settings2,
  Sparkles,
  Workflow,
  X,
  type LucideIcon,
} from "lucide-react";
import ReactMarkdown from "react-markdown";
import { CustomSelect } from "@shared/ui/CustomSelect";
import { fetchApiJson } from "@platform/api/client";
import { coreApiUrl, coreUrl, coreProduct } from "@platform/embedded";
import {
  currentWorkshop,
  relatedToWorkshop,
} from "@features/integrations/workshopScope";
import { getSkills } from "@features/integrations/api";
import { useAccountPermission } from "@platform/auth/AccountAccess";
import "./resource-library.css";

type Source = { id: string; name: string; url: string; ref: string };
type Resource = {
  key: string;
  id: string;
  name: string;
  description: string;
  type: string;
  version: string;
  origin: string;
  license: string;
  status: string;
  format: string;
  tags: string[];
  targets: string[];
  digest: string;
  installable: boolean;
  installed?: boolean;
  update_available?: boolean;
  previews: { path: string; kind: string; label?: string }[];
};
type Catalog = {
  source: Source;
  revision: string;
  items: Resource[];
  errors: { path: string; message: string }[];
  refresh_error: unknown;
  refreshed_at: number;
};
type Detail = Resource & {
  content: string;
  source_url: string;
  revision: string;
  dependencies_resolved: Resource[];
  preview_status: string;
};
type Receipt = {
  id: string;
  source_id: string;
  repository: string;
  revision: string;
  created_at: string;
  resources: {
    name: string;
    kind: string;
    integration_id: string;
    version: string;
  }[];
};
const labels: Record<string, string> = {
  skill: "Skill",
  integration: "集成配方",
  template: "模板",
  workflow: "工作流",
  preset: "预设",
  asset: "素材",
  bundle: "方案包",
};
const icons: Record<string, LucideIcon> = {
  skill: Sparkles,
  integration: Box,
  template: LayoutTemplate,
  workflow: Workflow,
  preset: Settings2,
  asset: Layers,
  bundle: Package,
};
function ResourceIcon({ type }: { type: string }) {
  const Icon = icons[type] ?? Package;
  return (
    <span className={`resource-kind-icon resource-kind-icon--${type}`}>
      <Icon size={20} aria-hidden="true" />
    </span>
  );
}
function EmptyState({
  title,
  description,
  action,
  onAction,
}: {
  title: string;
  description: string;
  action?: string;
  onAction?: () => void;
}) {
  return (
    <div className="resource-empty">
      <Package size={28} aria-hidden="true" />
      <h3>{title}</h3>
      <p>{description}</p>
      {action && (
        <button className="creative-secondary" onClick={onAction}>
          {action}
        </button>
      )}
    </div>
  );
}
function Skeletons() {
  return (
    <div
      role="status"
      aria-label="正在读取资源目录"
      className="resource-grid resource-skeletons"
    >
      {Array.from({ length: 8 }, (_, index) => (
        <div
          key={index}
          className="resource-card resource-skeleton"
          aria-hidden="true"
        >
          <span />
          <strong />
          <p />
          <small />
        </div>
      ))}
    </div>
  );
}
const message = (value: unknown): string => {
  if (value instanceof Error) return value.message;
  if (typeof value === "string") return value;
  if (value && typeof value === "object" && "message" in value)
    return String(value.message);
  return "操作失败，请稍后重试";
};
const post = <T,>(path: string, body?: unknown) =>
  fetchApiJson<T>(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body ?? {}),
  });

export function ResourceLibraryPage({ view = "" }: { view?: string }) {
  const workshop = currentWorkshop(coreProduct());
  const canManage = useAccountPermission("configuration.manage");
  const [tab, setTab] = useState(view === "sources" ? "sources" : "library");
  const [sources, setSources] = useState<Source[]>([]);
  const [sourceId, setSourceId] = useState("");
  const [catalog, setCatalog] = useState<Catalog | null>(null);
  const [detail, setDetail] = useState<Detail | null>(null);
  const [receipts, setReceipts] = useState<Receipt[]>([]);
  const [query, setQuery] = useState("");
  const [type, setType] = useState("");
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(false);
  const [sourcesLoading, setSourcesLoading] = useState(true);
  const [importsLoading, setImportsLoading] = useState(false);
  const [sourcesRetry, setSourcesRetry] = useState(0);
  const [catalogRetry, setCatalogRetry] = useState(0);
  const [importsRetry, setImportsRetry] = useState(0);
  const [retryTarget, setRetryTarget] = useState("");
  const pageRef = useRef<HTMLElement>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const listPosition = useRef<{ element: HTMLElement; top: number }[]>([]);
  const openedKey = useRef("");
  const restoreList = useRef(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [importKind, setImportKind] = useState("skills");
  const [url, setUrl] = useState("");
  const [ref, setRef] = useState("");
  const [sourceName, setSourceName] = useState("");
  const [names, setNames] = useState<Record<string, string>>({});
  const [configuration, setConfiguration] = useState<
    Record<string, { command?: string; arguments?: string[]; url?: string }>
  >({});

  useEffect(() => {
    if (view === "sources") setTab("sources");
  }, [view]);
  useEffect(() => {
    let active = true;
    setSourcesLoading(true);
    fetchApiJson<{ items: Source[] }>("/v1/resource-sources")
      .then((result) => {
        if (active) {
          setSources(result.items);
          setSourceId((previous) =>
            result.items.some((source) => source.id === previous)
              ? previous
              : (result.items[0]?.id ?? ""),
          );
        }
      })
      .catch((cause) => {
        if (active) {
          setError(message(cause));
          setRetryTarget("sources");
        }
      })
      .finally(() => active && setSourcesLoading(false));
    return () => {
      active = false;
    };
  }, [sourcesRetry]);
  useEffect(() => {
    if (!sourceId) {
      setCatalog(null);
      setLoading(false);
      return;
    }
    let active = true;
    setLoading(true);
    setError("");
    setRetryTarget("");
    setDetail(null);
    setCatalog((previous) =>
      previous?.source.id === sourceId ? previous : null,
    );
    fetchApiJson<Catalog>(`/v1/resource-sources/${sourceId}/catalog`)
      .then(async (result) => {
        if (!active) return;
        setCatalog(result);
        if (canManage && Date.now() / 1000 - result.refreshed_at > 300) {
          const refreshed = await post<Catalog>(
            `/v1/resource-sources/${sourceId}/refresh`,
          );
          if (active) setCatalog(refreshed);
        }
      })
      .catch((cause) => {
        if (active) {
          setError(message(cause));
          setRetryTarget("catalog");
        }
      })
      .finally(() => active && setLoading(false));
    return () => {
      active = false;
    };
  }, [sourceId, canManage, catalogRetry]);
  useEffect(() => {
    if (tab !== "imports") {
      setImportsLoading(false);
      return;
    }
    let active = true;
    setImportsLoading(true);
    Promise.all([
      fetchApiJson<{ items: Receipt[] }>("/v1/resource-library/imports"),
      workshop ? getSkills() : Promise.resolve(null),
    ])
      .then(([result, skills]) => {
        if (!active) return;
        const ids = new Set(skills?.items.map((skill) => skill.id));
        setReceipts(
          result.items
            .map((receipt) => ({
              ...receipt,
              resources: receipt.resources.filter(
                (resource) =>
                  !workshop ||
                  resource.kind !== "skills" ||
                  ids.has(resource.integration_id),
              ),
            }))
            .filter((receipt) => receipt.resources.length),
        );
      })
      .catch((cause) => {
        if (active) {
          setError(message(cause));
          setRetryTarget("imports");
        }
      })
      .finally(() => active && setImportsLoading(false));
    return () => {
      active = false;
    };
  }, [tab, importsRetry, workshop]);

  useLayoutEffect(() => {
    if (detail) {
      for (
        let element: HTMLElement | null = pageRef.current;
        element;
        element = element.parentElement
      )
        element.scrollTop = 0;
      headingRef.current?.focus({ preventScroll: true });
    } else if (restoreList.current) {
      for (const { element, top } of listPosition.current)
        element.scrollTop = top;
      pageRef.current
        ?.querySelector<HTMLButtonElement>(
          `[data-resource-key="${CSS.escape(openedKey.current)}"]`,
        )
        ?.focus({ preventScroll: true });
      restoreList.current = false;
    }
  }, [detail]);
  const changeTab = (value: string) => {
    setTab(value);
    setDetail(null);
    setError("");
    setRetryTarget("");
    setNotice("");
  };
  const backToList = () => {
    restoreList.current = true;
    setDetail(null);
  };
  const retryRead = () => {
    if (retryTarget === "sources") setSourcesRetry((value) => value + 1);
    if (retryTarget === "catalog") setCatalogRetry((value) => value + 1);
    if (retryTarget === "imports") setImportsRetry((value) => value + 1);
    setError("");
    setRetryTarget("");
  };

  async function action(work: () => Promise<void>) {
    setBusy(true);
    setError("");
    setRetryTarget("");
    setNotice("");
    try {
      await work();
    } catch (cause) {
      setError(message(cause));
    } finally {
      setBusy(false);
    }
  }
  const refresh = () =>
    action(async () => {
      const result = await post<Catalog>(
        `/v1/resource-sources/${sourceId}/refresh`,
      );
      setCatalog(result);
      setDetail(null);
    });
  const open = (item: Resource) =>
    action(async () => {
      if (!catalog) return;
      const result = await fetchApiJson<Detail>(
        `/v1/resource-sources/${sourceId}/items/${item.key}?revision=${catalog.revision}`,
      );
      listPosition.current = [];
      for (
        let element: HTMLElement | null = pageRef.current;
        element;
        element = element.parentElement
      )
        listPosition.current.push({ element, top: element.scrollTop });
      openedKey.current = item.key;
      setDetail(result);
      setNames({});
      setConfiguration({});
    });
  const install = () =>
    action(async () => {
      if (!detail) return;
      const receipt = await post<Receipt>("/v1/resource-library/imports", {
        source_id: sourceId,
        revision: detail.revision,
        resource_key: detail.key,
        digest: detail.digest,
        names,
        configuration,
      });
      setImportKind(
        receipt.resources[receipt.resources.length - 1]?.kind || "skills",
      );
      setNotice(
        `已导入 ${receipt.resources.length} 项能力。新建能力默认停用，已有副本保留当前配置。`,
      );
      setCatalog(
        await fetchApiJson<Catalog>(`/v1/resource-sources/${sourceId}/catalog`),
      );
    });
  const associated =
    catalog?.items.filter((item) => relatedToWorkshop(item, workshop)) ?? [];
  const visible =
    associated.filter(
      (item) =>
        (!type || item.type === type) &&
        [item.name, item.description, ...item.tags]
          .join(" ")
          .toLowerCase()
          .includes(query.toLowerCase()),
    ) ?? [];
  const fileUrl = (path: string) =>
    detail
      ? coreApiUrl(
          `/v1/resource-sources/${sourceId}/items/${detail.key}/file?` +
            new URLSearchParams({ revision: detail.revision, path }),
        )
      : "";

  return (
    <main ref={pageRef} className="page resource-library">
      <header className="resource-header">
        <div className="resource-title">
          <span className="resource-title-icon">
            <Sparkles size={22} aria-hidden="true" />
          </span>
          <div>
            <h1>创意工坊</h1>
            <p>
              {workshop
                ? `发现适用于${coreProduct()!.name}的工具与创作方案。`
                : "发现好工具，让创意更进一步。"}
            </p>
          </div>
        </div>
      </header>
      <div className="resource-navigation">
        <nav aria-label="资源库导航">
          {(
            [
              ["library", "资源库"],
              ["imports", "已导入"],
              ["sources", "来源管理"],
            ] as const
          ).map(([value, label]) => (
            <button
              key={value}
              className={`resource-tab ${tab === value ? "active" : ""}`}
              aria-pressed={tab === value}
              disabled={busy}
              onClick={() => changeTab(value)}
            >
              {label}
            </button>
          ))}
        </nav>
        <button
          className="creative-primary resource-add-source"
          disabled={busy || !canManage}
          onClick={() => {
            changeTab("sources");
            requestAnimationFrame(() =>
              pageRef.current
                ?.querySelector<HTMLInputElement>('[aria-label="GitHub 链接"]')
                ?.focus(),
            );
          }}
        >
          <GitBranch size={16} aria-hidden="true" />从 GitHub 导入
        </button>
      </div>
      {!canManage && (
        <p className="resource-muted resource-permission">
          当前权限可浏览资源；添加来源和导入需要配置管理权限。
        </p>
      )}
      {error && (
        <div role="alert" className="resource-error">
          <span>
            {error}
            {catalog && retryTarget === "catalog"
              ? " 当前仍展示已缓存的资源。"
              : ""}
          </span>
          {retryTarget && (
            <button
              disabled={sourcesLoading || loading || importsLoading}
              onClick={retryRead}
            >
              重试
            </button>
          )}
        </div>
      )}
      {notice && !detail && (
        <p role="status" className="resource-notice">
          {notice}{" "}
          <a href={coreUrl("/integrations?kind=" + importKind)}>打开集成中心</a>
        </p>
      )}
      {tab === "sources" ? (
        <section className="resource-sources">
          <div className="resource-section-heading">
            <h2>GitHub 资源来源</h2>
            <p>
              添加公开仓库、Skill 目录或 SKILL.md 链接，浏览其中的可复用资源。
            </p>
          </div>
          <form
            onSubmit={(event) => {
              event.preventDefault();
              void action(async () => {
                const source = await post<Source>("/v1/resource-sources", {
                  url,
                  ref,
                  name: sourceName,
                });
                const result = await fetchApiJson<{ items: Source[] }>(
                  "/v1/resource-sources",
                );
                setSources(result.items);
                setSourceId(source.id);
                setUrl("");
                setRef("");
                setSourceName("");
                setTab("library");
              });
            }}
          >
            <label>
              GitHub 链接
              <input
                aria-label="GitHub 链接"
                placeholder="https://github.com/owner/repository/tree/main/skills/example"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                required
                type="url"
                maxLength={2048}
                disabled={!canManage || busy}
              />
            </label>
            <div className="resource-source-options">
              <label>
                分支或标签（可选）
                <input
                  value={ref}
                  onChange={(e) => setRef(e.target.value)}
                  placeholder="默认分支；含 / 时填写完整名称"
                  maxLength={240}
                  disabled={!canManage || busy}
                />
              </label>
              <label>
                来源名称（可选）
                <input
                  value={sourceName}
                  onChange={(e) => setSourceName(e.target.value)}
                  maxLength={120}
                  disabled={!canManage || busy}
                />
              </label>
            </div>
            <button className="creative-primary" disabled={!canManage || busy}>
              {busy ? "正在读取 GitHub…" : "添加并浏览"}
            </button>
          </form>
          <div className="resource-section-label">
            <h3>已添加的来源</h3>
            <span>{sources.length} 个来源</span>
          </div>
          {sourcesLoading && (
            <p role="status" className="resource-muted">
              正在读取来源…
            </p>
          )}
          {!sourcesLoading && !sources.length && !error && (
            <EmptyState
              title="还没有资源来源"
              description="在上方添加一个公开 GitHub 链接。"
            />
          )}
          <ul className="resource-source-list">
            {sources.map((source) => (
              <li key={source.id}>
                <span className="resource-list-icon">
                  <FolderGit2 size={20} aria-hidden="true" />
                </span>
                <div>
                  <strong>{source.name}</strong>
                  <a href={source.url} target="_blank" rel="noreferrer">
                    {source.url}
                  </a>
                  {source.ref && <small>{source.ref}</small>}
                </div>
                <div className="resource-row-actions">
                  <button
                    className="creative-secondary"
                    disabled={busy}
                    onClick={() => {
                      setSourceId(source.id);
                      changeTab("library");
                    }}
                  >
                    浏览
                  </button>
                  <button
                    className="creative-text-button"
                    disabled={busy || !canManage}
                    onClick={() =>
                      void action(async () => {
                        await fetchApiJson(
                          `/v1/resource-sources/${source.id}`,
                          { method: "DELETE" },
                        );
                        const result = await fetchApiJson<{ items: Source[] }>(
                          "/v1/resource-sources",
                        );
                        setSources(result.items);
                        if (sourceId === source.id)
                          setSourceId(result.items[0]?.id ?? "");
                      })
                    }
                  >
                    移除来源
                  </button>
                </div>
              </li>
            ))}
          </ul>
          <p className="resource-muted">
            移除来源会保留已经导入的本地能力和回执。私有仓库暂不支持。
          </p>
        </section>
      ) : tab === "imports" ? (
        <section className="resource-imports">
          <div className="resource-section-heading">
            <h2>已导入到当前应用</h2>
            <p>从资源库带回的工具与能力，在这里找到它们。</p>
          </div>
          {importsLoading && (
            <p role="status" className="resource-muted">
              正在读取导入记录…
            </p>
          )}
          {!importsLoading && !receipts.length && !error && (
            <EmptyState
              title="还没有导入资源"
              description="挑选一个 Skill 或集成配方，开始扩展你的工坊。"
              action="浏览资源库"
              onAction={() => changeTab("library")}
            />
          )}
          <ul className="resource-source-list">
            {[...receipts].reverse().map((receipt) => (
              <li key={receipt.id}>
                <span className="resource-list-icon">
                  <Download size={20} aria-hidden="true" />
                </span>
                <div>
                  <strong>
                    {receipt.resources.map((r) => r.name).join("、")}
                  </strong>
                  <small>
                    {receipt.repository} · {receipt.revision.slice(0, 12)}
                  </small>
                  <p>
                    {receipt.resources
                      .map((r) => `${r.name} · ${r.version.slice(0, 16)}`)
                      .join(" / ")}
                  </p>
                </div>
                <a
                  className="creative-secondary"
                  href={coreUrl(
                    "/integrations?kind=" + receipt.resources[0]?.kind,
                  )}
                >
                  查看本地能力
                </a>
              </li>
            ))}
          </ul>
        </section>
      ) : (
        <>
          {!detail && (
            <div className="resource-toolbar">
              <div className="resource-search">
                <Search size={17} aria-hidden="true" />
                <input
                  aria-label="搜索资源"
                  placeholder="搜索名称、用途或关键词"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
                {query && (
                  <button aria-label="清空搜索" onClick={() => setQuery("")}>
                    <X size={15} aria-hidden="true" />
                  </button>
                )}
              </div>
              <CustomSelect
                className="resource-source-select"
                ariaLabel="资源来源"
                value={sourceId}
                disabled={busy || sourcesLoading || !sources.length}
                placeholder="选择资源来源"
                leadingIcon={<FolderGit2 aria-hidden="true" />}
                options={sources.map((source) => ({
                  value: source.id,
                  label: source.name,
                }))}
                onChange={setSourceId}
              />
              <CustomSelect
                className="resource-type-select"
                ariaLabel="资源类型"
                value={type}
                options={[
                  { value: "", label: "全部类型" },
                  ...Object.entries(labels).map(([value, label]) => ({
                    value,
                    label,
                  })),
                ]}
                onChange={setType}
              />
              <button
                className="creative-secondary resource-refresh"
                aria-label="刷新来源"
                title="刷新来源"
                disabled={busy || loading || !sourceId || !canManage}
                onClick={() => void refresh()}
              >
                <RefreshCw
                  size={16}
                  className={loading || busy ? "resource-spinning" : ""}
                  aria-hidden="true"
                />
                <span>刷新</span>
              </button>
            </div>
          )}
          {catalog?.refresh_error != null && (
            <p role="status" className="resource-notice">
              {message(catalog.refresh_error)} 当前展示已缓存版本。
            </p>
          )}
          {catalog?.errors.length ? (
            <details className="resource-notice">
              <summary>{catalog.errors.length} 项资源未通过校验</summary>
              <ul>
                {catalog.errors.map((e) => (
                  <li key={e.path}>
                    {e.path}：{e.message}
                  </li>
                ))}
              </ul>
            </details>
          ) : null}
          {detail ? (
            <article className="resource-detail">
              <button
                className="creative-text-button resource-back"
                disabled={busy}
                onClick={backToList}
              >
                <ArrowLeft size={16} aria-hidden="true" />
                返回资源列表
              </button>
              <div className="resource-detail-layout">
                <div className="resource-detail-content">
                  <div className="resource-detail-title">
                    <ResourceIcon type={detail.type} />
                    <h2 ref={headingRef} tabIndex={-1}>
                      {detail.name}
                    </h2>
                  </div>
                  <p className="resource-detail-description">
                    {detail.description}
                  </p>
                  <div className="resource-metadata">
                    <span>{labels[detail.type]}</span>
                    <span>版本 {detail.version.slice(0, 16)}</span>
                    <span>
                      {detail.license === "LicenseRef-Unknown"
                        ? "许可未注明"
                        : detail.license}
                    </span>
                    <span title={detail.revision}>
                      <GitBranch size={13} aria-hidden="true" />
                      {detail.revision.slice(0, 12)}
                    </span>
                    <span>
                      {detail.status === "draft"
                        ? "草稿 · 仅本地导入"
                        : "已发布"}
                    </span>
                    <a
                      href={detail.source_url}
                      target="_blank"
                      rel="noreferrer"
                    >
                      查看 GitHub 来源
                    </a>
                  </div>
                  {detail.license === "LicenseRef-Unknown" && (
                    <p className="resource-muted">
                      来源未注明完整许可，保留原始来源信息；此导入不会发布或上传内容。
                    </p>
                  )}
                  <p className="resource-muted">
                    {detail.preview_status === "stale"
                      ? "预览与当前内容不一致，暂不展示。"
                      : detail.preview_status === "unverified"
                        ? "来源尚未提供预览内容摘要。"
                        : detail.preview_status === "current"
                          ? "预览已关联当前内容摘要。"
                          : "此资源暂未提供预览。"}
                  </p>
                  <p className="resource-muted">
                    {detail.origin && `来源说明：${detail.origin} · `}适用范围：
                    {detail.targets.join("、") || "来源未声明"}
                    （来源声明，业务导入兼容性按实际支持范围校验）
                  </p>
                  <div className="resource-previews">
                    {(detail.preview_status === "stale"
                      ? []
                      : detail.previews
                    ).map((preview) => (
                      <figure key={preview.path}>
                        {preview.kind === "image" ? (
                          <img
                            src={fileUrl(preview.path)}
                            alt={preview.label || detail.name}
                            loading="lazy"
                          />
                        ) : preview.kind === "video" ? (
                          <video src={fileUrl(preview.path)} controls />
                        ) : preview.kind === "audio" ? (
                          <audio src={fileUrl(preview.path)} controls />
                        ) : (
                          <a href={fileUrl(preview.path)} download>
                            下载 PDF 预览
                          </a>
                        )}
                        <figcaption>{preview.label}</figcaption>
                      </figure>
                    ))}
                  </div>
                  <div className="resource-markdown">
                    <ReactMarkdown
                      components={{
                        img: ({ src, alt }) => {
                          const path = (src || "").replace(/^\.\//, "");
                          const allowed = detail.previews.some(
                            (p) => p.path === path,
                          );
                          return allowed &&
                            detail.preview_status !== "stale" ? (
                            <img src={fileUrl(path)} alt={alt || detail.name} />
                          ) : (
                            <span>{alt || "图片"}（请查看来源预览）</span>
                          );
                        },
                      }}
                    >
                      {detail.content.replace(
                        /^\uFEFF?---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/,
                        "",
                      )}
                    </ReactMarkdown>
                  </div>
                </div>
                <aside className="resource-detail-aside">
                  {detail.installable ? (
                    <section className="resource-install">
                      <h3>导入到本应用</h3>
                      <p>
                        导入后保持停用，不会执行脚本、连接 MCP
                        或调用模型；在集成中心配置后可启用。
                      </p>
                      {detail.dependencies_resolved.map((part) => (
                        <div className="resource-install-part" key={part.key}>
                          <label>
                            {part.key === detail.key
                              ? "导入名称（可选）"
                              : `依赖 ${part.name} 的导入名称（可选）`}
                            <input
                              aria-label={`导入名称 ${part.name}`}
                              maxLength={120}
                              placeholder="留空使用资源原名；版本冲突时填写新名称"
                              value={names[part.key] || ""}
                              disabled={busy || !canManage}
                              onChange={(e) =>
                                setNames({
                                  ...names,
                                  [part.key]: e.target.value,
                                })
                              }
                            />
                          </label>
                          {part.type === "integration" && (
                            <details>
                              <summary>
                                本机配置（配方缺少地址或命令时填写）
                              </summary>
                              <label>
                                服务地址
                                <input
                                  type="url"
                                  value={configuration[part.key]?.url ?? ""}
                                  disabled={busy || !canManage}
                                  onChange={(e) =>
                                    setConfiguration({
                                      ...configuration,
                                      [part.key]: {
                                        ...configuration[part.key],
                                        url: e.target.value,
                                      },
                                    })
                                  }
                                />
                              </label>
                              <label>
                                stdio 命令
                                <input
                                  value={configuration[part.key]?.command ?? ""}
                                  disabled={busy || !canManage}
                                  onChange={(e) =>
                                    setConfiguration({
                                      ...configuration,
                                      [part.key]: {
                                        ...configuration[part.key],
                                        command: e.target.value,
                                      },
                                    })
                                  }
                                />
                              </label>
                              <label>
                                命令参数（每行一个）
                                <textarea
                                  disabled={busy || !canManage}
                                  onChange={(e) =>
                                    setConfiguration({
                                      ...configuration,
                                      [part.key]: {
                                        ...configuration[part.key],
                                        arguments: e.target.value
                                          .split("\n")
                                          .filter(Boolean),
                                      },
                                    })
                                  }
                                />
                              </label>
                            </details>
                          )}
                        </div>
                      ))}
                      <button
                        className="creative-primary"
                        disabled={busy || !canManage}
                        onClick={() => void install()}
                      >
                        {busy ? "正在导入…" : "一键导入"}
                      </button>
                      {notice && (
                        <p role="status" className="resource-notice">
                          {notice}{" "}
                          <a href={coreUrl("/integrations?kind=" + importKind)}>
                            打开集成中心
                          </a>
                        </p>
                      )}
                    </section>
                  ) : (
                    <p className="resource-notice">
                      此类型暂不支持导入。当前仅支持 Skills、工具 API 和 MCP
                      配方。
                    </p>
                  )}
                </aside>
              </div>
            </article>
          ) : (
            <>
              {catalog && (
                <div className="resource-results">
                  <span>
                    <strong>{visible.length}</strong> 项资源
                    {query || type ? "符合筛选条件" : "可供探索"}
                  </span>
                  {loading ? (
                    <span role="status">正在刷新目录…</span>
                  ) : (
                    <span>
                      {sources.find((source) => source.id === sourceId)?.name}
                    </span>
                  )}
                </div>
              )}
              {(sourcesLoading || loading) && !catalog ? (
                <Skeletons />
              ) : (
                <>
                  {!sourceId && !error && (
                    <EmptyState
                      title="从一个资源来源开始"
                      description="添加公开 GitHub 仓库，发现可以带入当前工坊的工具。"
                      action={canManage ? "添加 GitHub 来源" : undefined}
                      onAction={() => changeTab("sources")}
                    />
                  )}
                  <div className="resource-grid">
                    {visible.map((item) => (
                      <button
                        className="resource-card"
                        data-resource-key={item.key}
                        key={item.key}
                        disabled={busy || loading}
                        onClick={() => void open(item)}
                      >
                        <div className="resource-card-top">
                          <ResourceIcon type={item.type} />
                          <span className="resource-type-label">
                            {labels[item.type] ?? item.type}
                          </span>
                          {(item.update_available || item.installed) && (
                            <span
                              className={`resource-status ${item.update_available ? "resource-status--update" : ""}`}
                            >
                              {item.update_available ? (
                                <RefreshCw size={12} aria-hidden="true" />
                              ) : (
                                <Check size={12} aria-hidden="true" />
                              )}
                              {item.update_available ? "有新版本" : "已导入"}
                            </span>
                          )}
                        </div>
                        <strong title={item.name}>{item.name}</strong>
                        <p>
                          {item.description ||
                            "暂无用途说明，查看详情了解更多。"}
                        </p>
                        <div className="resource-card-footer">
                          <span title={item.version}>
                            v{item.version.slice(0, 16)}
                            {item.status === "draft" ? " · 草稿" : ""}
                          </span>
                          <span>
                            {item.installable ? "查看并导入" : "查看详情"}
                            <ArrowUpRight size={14} aria-hidden="true" />
                          </span>
                        </div>
                      </button>
                    ))}
                  </div>
                  {catalog && !visible.length && !error && (
                    <EmptyState
                      title={
                        associated.length
                          ? "没有找到匹配的资源"
                          : workshop
                            ? "这个来源还没有关联当前工坊的资源"
                            : "这个来源还没有可用资源"
                      }
                      description={
                        associated.length
                          ? "试试其他关键词，或清除筛选条件。"
                          : "可以刷新目录，或添加其他 GitHub 来源。"
                      }
                      action={
                        associated.length
                          ? "清除筛选"
                          : canManage
                            ? "刷新来源"
                            : undefined
                      }
                      onAction={() => {
                        if (associated.length) {
                          setQuery("");
                          setType("");
                        } else void refresh();
                      }}
                    />
                  )}
                </>
              )}
            </>
          )}
        </>
      )}
    </main>
  );
}
