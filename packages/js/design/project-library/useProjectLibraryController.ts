import { useLayoutEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  downloadProjectSnapshot,
  upsertProject,
  removeProject,
  type ProjectCollection,
  type ProjectDownload,
} from "./collection";
import {
  useProjectScope,
  useScopedAction,
  type ProjectScope,
} from "./useProjectAction";
import {
  useScopedProjectCreate,
  type ProjectCreation,
} from "./useProjectCreate";
import type { ProjectEditorState } from "./ProjectEditorDialog";

type ProjectRecord = { id: string; title: string; revision: number };
type Imported<T> = { project: T; warnings?: { message: string }[] };
export type ProjectLibraryAdapter<T extends ProjectRecord> = ProjectScope & {
  listProjects: (context: {
    signal: AbortSignal;
  }) => Promise<ProjectCollection<T>>;
  createProject: (() => Promise<T>) | ProjectCreation<T>;
  renameProject: (project: T, title: string) => Promise<T>;
  deleteProject?: (project: T) => Promise<unknown>;
  importSnapshot: (file: File) => Promise<Imported<T>>;
  exportSnapshot: (project: T) => Promise<ProjectDownload>;
  openFolder?: (project: T) => Promise<unknown>;
  onOpenProject: (id: string) => void;
  errorMessage: (error: unknown) => string;
  isConflict: (error: unknown) => boolean;
};

export function useProjectLibraryController<T extends ProjectRecord>(
  adapter: ProjectLibraryAdapter<T>,
) {
  const client = useQueryClient();
  const { queryKey } = adapter;
  const [notice, setNotice] = useState("");
  const projectsQuery = useQuery({
    queryKey,
    queryFn: adapter.listProjects,
    refetchOnMount: "always",
    refetchOnWindowFocus: true,
  });
  // All actions and the editor belong to this exact list entry. A background
  // refetch retains it; replacing it retires even a same-ID, same-revision draft.
  const scope = useProjectScope(adapter);
  const refresh = () => {
    if (scope.current()) void client.invalidateQueries({ queryKey });
  };
  const cachedProject = (id: string) =>
    client
      .getQueryData<ProjectCollection<T>>(queryKey)
      ?.items.find((item) => item.id === id);
  const report = (error: unknown) => setNotice(adapter.errorMessage(error));
  const put = (project: T) => {
    void client.cancelQueries({ queryKey, exact: true });
    client.setQueryData<ProjectCollection<T>>(queryKey, (current) =>
      current?.items.some(
        (item) => item.id === project.id && item.revision > project.revision,
      )
        ? current
        : upsertProject(current, project),
    );
  };
  const open = (project: T) => {
    put(project);
    adapter.onOpenProject(project.id);
  };
  const createMutation = useScopedProjectCreate<T>(
    scope,
    adapter.createProject,
    {
      listedIds: () =>
        client
          .getQueryData<ProjectCollection<T>>(queryKey)
          ?.items.map(({ id }) => id) ?? [],
      onSuccess: (project) => {
        setNotice("");
        open(project);
      },
      onUnconfirmed: () => {
        setNotice("");
        void client.cancelQueries({ queryKey, exact: true });
        refresh();
      },
      onError: report,
    },
  );
  const importMutation = useScopedAction(scope, {
    mutationFn: adapter.importSnapshot,
    onSuccess: ({ project, warnings }) => {
      if (warnings?.length)
        setNotice(warnings.map((item) => item.message).join(" "));
      open(project);
    },
    onError: report,
  });
  const exportMutation = useScopedAction(scope, {
    mutationFn: adapter.exportSnapshot,
    onSuccess: (download) => downloadProjectSnapshot(download),
    onError: report,
  });
  const openFolderMutation = useScopedAction(scope, {
    mutationFn: async (project: T) => adapter.openFolder?.(project),
    onError: report,
  });

  type Editor = ProjectEditorState<T>;
  const [editor, updateEditor] = useState<Editor | null>(null);
  const active = useRef<Editor | null>(null);
  const [conflict, setConflict] = useState(false);
  const [error, setError] = useState("");
  const setEditor = (next: Editor | null) => {
    if (!scope.current()) return;
    active.current = next;
    updateEditor(next);
    setError("");
    setConflict(false);
  };
  useLayoutEffect(() => {
    active.current = null;
    updateEditor(null);
    setNotice("");
    setError("");
    setConflict(false);
  }, [scope]);
  const edit = useScopedAction(scope, {
    mutationFn: async (input: Editor) => {
      if (input.mode === "rename") {
        const result = await adapter.renameProject(input.project, input.title);
        if (result.id !== input.project.id)
          throw new Error("改名回执不属于当前项目，请核对项目列表。");
        return result;
      }
      if (!adapter.deleteProject) throw new Error("请使用项目专属删除流程。");
      await adapter.deleteProject(input.project);
      return null;
    },
    onSuccess: (project, input) => {
      if (project) {
        // Another list update may have already advanced or removed the row.
        const cached = cachedProject(project.id);
        if (cached && cached.revision < project.revision) put(project);
      } else {
        void client.cancelQueries({ queryKey, exact: true });
        client.setQueryData<ProjectCollection<T>>(queryKey, (current) =>
          removeProject(current, input.project.id),
        );
      }
      if (active.current === input) setEditor(null);
    },
    onError: (reason, input) => {
      if (active.current === input) {
        if (adapter.isConflict(reason)) setConflict(true);
        else setError(adapter.errorMessage(reason));
      }
      refresh();
    },
  });
  const latest =
    editor &&
    projectsQuery.data?.items.find((item) => item.id === editor.project.id);
  const changed =
    !!editor &&
    (conflict ||
      (!projectsQuery.isLoading &&
        latest?.revision !== editor.project.revision));
  const editorProps = editor
    ? {
        editor,
        pending: edit.isPending,
        error,
        changed,
        latest:
          latest && latest.revision > editor.project.revision
            ? latest
            : undefined,
        onReload: refresh,
        onAccept: () => {
          if (
            latest &&
            latest.revision > editor.project.revision &&
            active.current === editor
          )
            setEditor({ ...editor, project: latest });
        },
        onTitleChange: (title: string) => {
          if (
            scope.current() &&
            active.current === editor &&
            editor.mode === "rename" &&
            !edit.running()
          ) {
            const next = { ...editor, title };
            active.current = next;
            updateEditor(next);
            setError("");
          }
        },
        onCancel: () => {
          if (!edit.running() && active.current === editor) setEditor(null);
        },
        onSubmit: () => {
          if (
            !scope.current() ||
            active.current !== editor ||
            changed ||
            edit.running() ||
            (editor.mode === "rename" && !editor.title.trim())
          )
            return;
          const cached = cachedProject(editor.project.id);
          if (cached?.revision !== editor.project.revision) {
            setConflict(true);
            refresh();
            return;
          }
          edit.mutate(editor);
        },
      }
    : null;

  return {
    projectsQuery,
    notice,
    setNotice,
    refresh,
    editor,
    setEditor,
    editorProps,
    createMutation,
    importMutation,
    exportMutation,
    openFolderMutation,
  };
}
