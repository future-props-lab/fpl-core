/** @jsxRuntime automatic */
import { useState, type ComponentType, type ReactNode } from "react";
import "./read-only-page.css";
export { createReadOnlyMedia } from "./ReadOnlyMedia";

type Bindings = {
  WorkshopAppChrome: ComponentType<{
    title: string;
    utilities: ReactNode;
    actions?: ReactNode;
  }>;
  WorkshopSearch: ComponentType<{
    label: string;
    placeholder?: string;
    value: string;
    onChange: (value: string) => void;
  }>;
  LoadingState: ComponentType<{ label: string; variant: "region" }>;
};

export function createReadOnlyPages({
  LoadingState,
  WorkshopAppChrome,
  WorkshopSearch,
}: Bindings) {
  function ReadOnlyPage({
    title,
    children,
    error,
    loading = false,
    onBack,
    utilities,
  }: {
    title?: string;
    children?: ReactNode;
    error?: unknown;
    loading?: boolean;
    onBack?: () => void;
    utilities?: ReactNode;
  }) {
    return (
      <section className="readonly-page">
        {title && (
          <header>
            {onBack ? (
              <button type="button" className="btn small" onClick={onBack}>
                返回列表
              </button>
            ) : null}
            <div>
              <h1>{title}</h1>
              <p className="readonly-badge">
                只读成员 · 可浏览、播放和下载已有内容
              </p>
            </div>
            {utilities}
          </header>
        )}
        {loading ? <LoadingState label="正在加载…" variant="region" /> : null}
        {error ? (
          <p role="alert">
            {error instanceof Error ? error.message : "内容无法读取"}
          </p>
        ) : (
          children
        )}
      </section>
    );
  }
  type ReadOnlyCollectionProps = {
    items: readonly { id: string; title: string; description?: string }[];
    onOpen: (id: string) => void;
  };

  function ReadOnlyWorkshopLibrary({
    title,
    utilities,
    actions,
    error,
    loading,
    ...collection
  }: ReadOnlyCollectionProps & {
    title: string;
    utilities: ReactNode;
    actions?: ReactNode;
    error?: Error | null;
    loading: boolean;
  }) {
    return (
      <section className="workshop-page">
        <ReadOnlyCollection
          {...collection}
          renderSearch={(search) => (
            <WorkshopAppChrome
              title={title}
              utilities={utilities}
              actions={
                <>
                  {search}
                  {actions}
                  <span className="readonly-badge">只读</span>
                </>
              }
            />
          )}
          feedback={
            error ? (
              <p role="alert">{error.message}</p>
            ) : loading ? (
              <LoadingState label="正在加载…" variant="region" />
            ) : null
          }
        />
      </section>
    );
  }

  function ReadOnlyCollection({
    items,
    onOpen,
    renderSearch,
    feedback,
  }: ReadOnlyCollectionProps & {
    renderSearch?: (search: ReactNode) => ReactNode;
    feedback?: ReactNode;
  }) {
    const [query, setQuery] = useState("");
    const term = query.toLocaleLowerCase();
    const filtered = items.filter((i) =>
      i.title.toLocaleLowerCase().includes(term),
    );
    return (
      <>
        {renderSearch ? (
          renderSearch(
            <WorkshopSearch
              label="搜索内容"
              placeholder="搜索名称…"
              value={query}
              onChange={setQuery}
            />,
          )
        ) : (
          <input
            className="readonly-search"
            aria-label="搜索内容"
            placeholder="搜索名称…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        )}
        {feedback ?? (
          <>
            <div className="readonly-collection">
              {filtered.map((i) => (
                <button
                  type="button"
                  className="readonly-card"
                  key={i.id}
                  onClick={() => onOpen(i.id)}
                >
                  <strong>{i.title || "未命名"}</strong>
                  {i.description ? <span>{i.description}</span> : null}
                  <small>查看内容 →</small>
                </button>
              ))}
            </div>
            {!filtered.length ? <p>暂无匹配的内容。</p> : null}
          </>
        )}
      </>
    );
  }
  return { ReadOnlyPage, ReadOnlyCollection, ReadOnlyWorkshopLibrary };
}
