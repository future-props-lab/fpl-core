/** @jsxRuntime automatic */
import { useRef, type ReactNode, type ChangeEvent } from "react";
import { Download, FolderOpen, Upload } from "lucide-react";

export function ProjectSnapshotImportButton({
  pending,
  loading,
  onImport,
}: {
  pending: boolean;
  loading: ReactNode;
  onImport: (file: File) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const selected = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (file && !pending) onImport(file);
  };
  return (
    <>
      <button
        type="button"
        className="workshop-secondary"
        disabled={pending}
        onClick={() => input.current?.click()}
      >
        {pending ? loading : <Upload aria-hidden />}
        {pending ? "正在导入…" : "导入快照"}
      </button>
      <input
        ref={input}
        disabled={pending}
        className="project-snapshot-file-input"
        type="file"
        accept=".zip,application/zip"
        aria-label="选择项目快照压缩包"
        onChange={selected}
      />
    </>
  );
}

type ProjectAction<T> = {
  isPending: boolean;
  variables?: T;
  mutate: (project: T) => void;
};
export function ProjectSnapshotCardActions<
  T extends { title: string; id: string },
>({
  project,
  loading,
  exportSnapshot,
  openFolder,
}: {
  project: T;
  loading: ReactNode;
  exportSnapshot: ProjectAction<T>;
  openFolder?: ProjectAction<T>;
}) {
  return (
    <>
      <button
        type="button"
        aria-label={`导出“${project.title}”项目快照`}
        title="导出项目快照"
        disabled={exportSnapshot.isPending}
        onClick={() => exportSnapshot.mutate(project)}
      >
        {exportSnapshot.variables?.id === project.id ? (
          loading
        ) : (
          <Download aria-hidden />
        )}
      </button>
      {openFolder && (
        <button
          type="button"
          aria-label={`打开“${project.title}”项目文件夹`}
          title="打开项目文件夹"
          disabled={openFolder.isPending}
          onClick={() => openFolder.mutate(project)}
        >
          {openFolder.variables?.id === project.id ? (
            loading
          ) : (
            <FolderOpen aria-hidden />
          )}
        </button>
      )}
    </>
  );
}
