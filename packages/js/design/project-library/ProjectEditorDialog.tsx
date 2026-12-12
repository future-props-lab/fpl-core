/** @jsxRuntime automatic */
import { useId, useLayoutEffect, useRef } from "react";
import { Pencil, Trash2, X } from "lucide-react";
import { useDrawerFocus } from "@fpl/controls/dialog-focus";
export type ProjectEditorState<T> =
  | { mode: "rename"; project: T; title: string }
  | { mode: "delete"; project: T };

export function ProjectEditorActions<T extends { title: string }>({
  project,
  onEdit,
}: {
  project: T;
  onEdit: (next: ProjectEditorState<T>) => void;
}) {
  return (
    <>
      <button
        type="button"
        aria-label={`重命名“${project.title}”`}
        title="重命名"
        onClick={() =>
          onEdit({ mode: "rename", project, title: project.title })
        }
      >
        <Pencil aria-hidden />
      </button>
      <button
        type="button"
        className="danger"
        aria-label={`删除“${project.title}”`}
        title="删除"
        onClick={() => onEdit({ mode: "delete", project })}
      >
        <Trash2 aria-hidden />
      </button>
    </>
  );
}

export function ProjectEditorDialog<
  T extends { title: string; revision: number },
>({
  editor,
  noun,
  pending,
  deleteDescription,
  onTitleChange,
  onCancel,
  onSubmit,
  error,
  changed,
  latest,
  onReload,
  onAccept,
}: {
  editor: ProjectEditorState<T>;
  noun: string;
  pending: boolean;
  deleteDescription?: string;
  onTitleChange: (title: string) => void;
  onCancel: () => void;
  onSubmit: () => void;
  error: string;
  changed: boolean;
  latest?: T;
  onReload: () => void;
  onAccept: () => void;
}) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const dialog = useDrawerFocus<HTMLDivElement>(onCancel, true, false);
  useLayoutEffect(() => {
    if (pending) dialog.current?.focus();
    else (input.current ?? cancel.current)?.focus();
  }, [pending, changed, dialog]);
  const blocked = pending || changed;
  return (
    <div
      className="workshop-dialog-backdrop"
      role="presentation"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) event.preventDefault();
      }}
    >
      <div
        ref={dialog}
        tabIndex={-1}
        className="workshop-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby={id}
        aria-describedby={editor.mode === "delete" ? id + "-desc" : undefined}
        onKeyDown={(event) => {
          if (pending && event.key === "Tab") event.preventDefault();
        }}
      >
        <header>
          <div>
            <span>
              {editor.mode === "rename" ? "编辑" : "删除"}
              {noun}
            </span>
            <h2 id={id}>
              {editor.mode === "rename"
                ? "重命名" + noun
                : `删除“${editor.project.title}”？`}
            </h2>
          </div>
          <button
            type="button"
            disabled={pending}
            aria-label="关闭"
            onClick={onCancel}
          >
            <X aria-hidden />
          </button>
        </header>
        {changed && !pending ? (
          <div role="alert">
            {latest ? (
              <>
                <p>
                  项目已更新为“{latest.title}”（版本 {latest.revision}
                  ）。请核对后重新确认。
                </p>
                <button type="button" onClick={onAccept}>
                  使用最新版本
                </button>
              </>
            ) : (
              <>
                <p>项目版本已变化或不可用，请重新加载列表。</p>
                <button type="button" onClick={onReload}>
                  重新加载
                </button>
              </>
            )}
          </div>
        ) : error ? (
          <p role="alert">{error}</p>
        ) : null}
        {editor.mode === "rename" ? (
          <form
            onSubmit={(event) => {
              event.preventDefault();
              if (!blocked && editor.title.trim()) onSubmit();
            }}
          >
            <label>
              {noun}名称
              <input
                ref={input}
                required
                maxLength={120}
                disabled={pending}
                value={editor.title}
                onChange={(event) => onTitleChange(event.target.value)}
              />
            </label>
            <div className="workshop-dialog-actions">
              <button
                type="button"
                ref={cancel}
                disabled={pending}
                onClick={onCancel}
              >
                取消
              </button>
              <button
                className="workshop-primary"
                disabled={blocked || !editor.title.trim()}
              >
                保存名称
              </button>
            </div>
          </form>
        ) : (
          <div className="workshop-delete-copy">
            <p id={id + "-desc"}>{deleteDescription}</p>
            <div className="workshop-dialog-actions">
              <button
                ref={cancel}
                type="button"
                disabled={pending}
                onClick={onCancel}
              >
                取消
              </button>
              <button
                type="button"
                className="danger"
                disabled={blocked || !deleteDescription}
                onClick={onSubmit}
              >
                <Trash2 aria-hidden />
                {pending ? "删除中…" : "确认删除"}
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
