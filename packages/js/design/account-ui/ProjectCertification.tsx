/** @jsxRuntime automatic */
import { useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { BadgeCheck } from "lucide-react";
import { useDrawerFocus } from "@fpl/controls";
import "./project-certification.css";

export type CertificationProject = {
  id: string;
  title: string;
  revision: number;
  is_official: boolean;
};

type Props = {
  project: CertificationProject;
  onSubmit: () => Promise<void>;
};

export function ProjectCertification(props: Props) {
  const { id, revision, is_official } = props.project;
  return (
    <CertificationAction
      key={JSON.stringify([id, revision, is_official])}
      {...props}
    />
  );
}

function CertificationAction({ project, onSubmit }: Props) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submitting = useRef(false);
  const title = project.is_official ? "撤销官方标记" : "标记官方作品";

  async function submit() {
    if (submitting.current) return;
    submitting.current = true;
    setBusy(true);
    setError("");
    try {
      await onSubmit();
      setOpen(false);
    } catch (cause) {
      setError(
        cause instanceof Error && cause.message
          ? cause.message
          : "操作失败，请重试",
      );
    } finally {
      submitting.current = false;
      setBusy(false);
    }
  }

  return (
    <>
      <button
        type="button"
        aria-label={title}
        title={title}
        onClick={() => {
          setError("");
          setOpen(true);
        }}
      >
        <BadgeCheck size={17} />
      </button>
      {open && (
        <CertificationDialog
          title={title}
          close={() => setOpen(false)}
          pending={busy}
        >
          <div className="project-certification-subject">
            <span className="project-certification-icon" aria-hidden="true">
              <BadgeCheck size={22} />
            </span>
            <div>
              <span>作品名称</span>
              <strong>{project.title}</strong>
            </div>
          </div>
          <p>
            {project.is_official
              ? "撤销后，此作品将不再显示官方认证标记。"
              : "确认后，此作品将显示官方认证标记。"}
          </p>
          {error && (
            <p className="inline-alert danger" role="alert">
              {error}
            </p>
          )}
          <footer>
            <button
              type="button"
              className="btn"
              disabled={busy}
              onClick={() => setOpen(false)}
            >
              取消
            </button>
            <button
              type="button"
              className="btn primary"
              disabled={busy}
              onClick={submit}
            >
              {busy
                ? "保存中…"
                : project.is_official
                  ? "撤销标记"
                  : "标记为官方"}
            </button>
          </footer>
        </CertificationDialog>
      )}
    </>
  );
}

function CertificationDialog({
  title,
  close,
  children,
  pending = false,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
  pending?: boolean;
}) {
  useEffect(() => {
    const previous = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      document.body.style.overflow = previous;
    };
  }, []);
  const ref = useDrawerFocus(
    () => {
      if (!pending) close();
    },
    true,
    false,
  );
  return createPortal(
    <div
      className="modal-backdrop project-certification-backdrop"
      onMouseDown={(e) => {
        if (e.target !== e.currentTarget) return;
        // Keep the default mousedown action from blurring the restored opener.
        e.preventDefault();
        if (!pending) close();
      }}
    >
      <section
        className="modal-card project-certification-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={title}
      >
        <header>
          <h2>{title}</h2>
          <button
            type="button"
            className="icon-button"
            aria-label="关闭"
            disabled={pending}
            onClick={close}
          >
            ×
          </button>
        </header>
        {children}
      </section>
    </div>,
    document.body,
  );
}
