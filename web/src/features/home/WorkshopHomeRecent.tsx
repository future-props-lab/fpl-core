import { ArrowRight, FolderOpen } from "lucide-react";
import type { ReactElement } from "react";

export type WorkshopHomeRecentProps = {
  label: string;
  href: string;
  status: "pending" | "error" | "success";
  onRetry: () => void;
  emptyTitle: string;
  emptyDescription: string;
  children: readonly ReactElement[];
};

/** Render the app's ordered cards even if a background refresh failed. */
export function WorkshopHomeRecent({
  label,
  href,
  status,
  onRetry,
  emptyTitle,
  emptyDescription,
  children,
}: WorkshopHomeRecentProps) {
  return (
    <section
      className="workshop-home-frame__recent"
      aria-labelledby="home-recent-heading"
    >
      <div className="workshop-home-frame__section-heading">
        <h2 id="home-recent-heading">最近{label}</h2>
        <a href={href}>
          全部{label}
          <ArrowRight aria-hidden />
        </a>
      </div>
      {status === "error" && (
        <div className="workshop-home-frame__notice" role="alert">
          <span>暂时无法读取最近{label}</span>
          <button type="button" onClick={onRetry}>
            重新加载
          </button>
        </div>
      )}
      {children.length ? (
        <div className="workshop-home-frame__grid">{children}</div>
      ) : status === "pending" ? (
        <div
          className="workshop-home-frame__grid"
          aria-label={`正在读取${label}`}
          aria-busy="true"
        >
          {[0, 1, 2].map((i) => (
            <div className="workshop-home-frame__skeleton" key={i} />
          ))}
        </div>
      ) : status === "success" ? (
        <div className="workshop-home-frame__empty">
          <FolderOpen aria-hidden />
          <h3>{emptyTitle}</h3>
          <p>{emptyDescription}</p>
        </div>
      ) : null}
    </section>
  );
}
