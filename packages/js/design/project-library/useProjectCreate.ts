import { useLayoutEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  projectHomeKey,
  useProjectScope,
  useScopedAction,
  type ProjectScope,
} from "./useProjectAction";

type Project = { id: string };

const expired = () => new Error("创建回执已失效或项目已删除，请刷新列表核对。");

/** Capture the provider's input once, including generated slide or element IDs. */
export type ProjectCreation<T extends Project, V = void> = {
  prepare: (value: V, operationId: string) => () => Promise<T>;
  reload: (id: string) => Promise<T>;
};

type Attempt<T, V> = {
  value: V;
  submit: () => Promise<T>;
  confirmedId?: string;
};
type Call<T, V> = { value: V; retry?: Attempt<T, V> };

function failureOf(error: unknown) {
  const response = error as {
    status?: unknown;
    problem?: { code?: unknown };
  } | null;
  const status = typeof response?.status === "number" ? response.status : 0;
  // A host rejecting a replay before dispatch cannot say whether the
  // original request succeeded. A business conflict is still definitive.
  const blocked =
    status === 429 ||
    (status === 409 && response?.problem?.code === "application_stopping");
  return { status, blocked };
}

type CreationCallbacks<T, V> = {
  onSuccess: (project: T, value: V, retried: boolean) => void;
  onError: (error: unknown, value: V) => void;
  /** Only supply for a complete, unfiltered project collection. */
  listedIds?: () => readonly string[];
  onUnconfirmed?: () => void;
};

/** Only the user can retry. A confirmed POST is never repeated to retry a failed GET. */
export function useProjectCreate<T extends Project, V = void>(
  options: ProjectScope,
  creator: ProjectCreation<T, V> | ((value: V) => Promise<T>),
  callbacks: CreationCallbacks<T, V>,
) {
  return useScopedProjectCreate(useProjectScope(options), creator, callbacks);
}

export function useScopedProjectCreate<T extends Project, V = void>(
  scope: ReturnType<typeof useProjectScope>,
  creator: ProjectCreation<T, V> | ((value: V) => Promise<T>),
  callbacks: CreationCallbacks<T, V>,
) {
  const client = useQueryClient();
  const seen = useRef<Set<string> | null>(null);
  const removed = useRef(new Set<string>());
  const attempt = useRef<Attempt<T, V> | null>(null);
  const [review, setReview] = useState<Attempt<T, V> | null>(null);
  const remember = (item: Attempt<T, V> | null) => {
    if (!item) seen.current = null;
    removed.current.clear();
    attempt.current = item;
    setReview(item);
  };
  useLayoutEffect(() => {
    remember(null);
    const { listedIds } = callbacks;
    if (!listedIds) return;
    // A refresh can expose a new row before we even know its ID. Observe
    // cache writes synchronously so a batched add/delete is not missed.
    return client.getQueryCache().subscribe((event) => {
      if (
        seen.current &&
        event.query.queryHash === scope.queryHash &&
        event.type === "updated" &&
        event.action.type === "success"
      ) {
        for (const id of listedIds()) seen.current.add(id);
      }
    });
  }, [scope]);

  const action = useScopedAction(scope, {
    mutationFn: async ({ value, retry }: Call<T, V>) => {
      if (!retry && callbacks.listedIds)
        seen.current = new Set(callbacks.listedIds());
      // Existing adapters without server-side operation IDs stay single-shot.
      if (typeof creator === "function") return creator(value);
      let request: Attempt<T, V> = retry ?? {
        value,
        submit: creator.prepare(value, crypto.randomUUID()),
      };
      try {
        let id = request.confirmedId;
        if (!id) {
          const result = await request.submit();
          if (typeof result?.id !== "string" || !result.id.trim())
            throw new Error("创建回执缺少项目编号。");
          if (!retry) return result;
          // The original receipt can predate a rename or a permanent deletion.
          id = result.id;
          request = { ...request, confirmedId: id };
        }
        if (!scope.current()) return;
        const latest = await creator.reload(id);
        if (!scope.current()) return;
        if (latest?.id !== id) throw new Error("项目详情和创建回执不一致。");
        return latest;
      } catch (error) {
        if (!scope.current()) return;
        const { status, blocked } = failureOf(error);
        if (status === 410 || (retry && status === 404)) throw expired();
        if (
          !request.confirmedId &&
          status >= 400 &&
          status < 500 &&
          status !== 408 &&
          !(retry && blocked)
        ) {
          throw error;
        }
        remember(request);
        callbacks.onUnconfirmed?.();
      }
    },
    onSuccess: (project, { value, retry }) => {
      if (!project) return;
      if (
        removed.current.has(project.id) ||
        (seen.current?.has(project.id) &&
          !callbacks.listedIds?.().includes(project.id))
      )
        throw expired();
      remember(null);
      callbacks.onSuccess(project, value, !!retry);
    },
    onError: (error, { value }) => {
      remember(null);
      callbacks.onError(error, value);
    },
  });
  return {
    isPending: action.isPending,
    running: action.running,
    needsReview: !!review,
    confirmed: !!review?.confirmedId,
    // Filtered or paginated collections cannot use absence as deletion proof.
    markRemoved: (id: string) => {
      if (scope.current() && action.running()) removed.current.add(id);
    },
    mutate: (value: V) => {
      if (!attempt.current) action.mutate({ value });
    },
    retry: () => {
      if (review && attempt.current === review)
        action.mutate({ value: review.value, retry: review });
    },
    abandon: () => {
      if (scope.current() && !action.running() && attempt.current === review)
        remember(null);
    },
  };
}

export function useProjectHome<T extends Project, List, V = void>(
  options: ProjectScope &
    ProjectCreation<T, V> & {
      listProjects: (signal: AbortSignal) => Promise<List>;
      onOpen: (id: string) => void;
      onError: (error: unknown) => void;
      onUnconfirmed?: () => void;
    },
) {
  const client = useQueryClient();
  const queryKey = projectHomeKey(options.queryKey, options.owner);
  const projects = useQuery({
    queryKey,
    queryFn: ({ signal }) => options.listProjects(signal),
    refetchOnMount: "always",
  });
  const refresh = () => {
    void client.cancelQueries({ queryKey, exact: true });
    void client.invalidateQueries({ queryKey: options.queryKey });
  };
  const create = useProjectCreate({ ...options, queryKey }, options, {
    onSuccess: (project) => {
      refresh();
      options.onOpen(project.id);
    },
    onUnconfirmed: () => {
      refresh();
      options.onUnconfirmed?.();
    },
    onError: options.onError,
  });
  return { projects, create, queryKey };
}
