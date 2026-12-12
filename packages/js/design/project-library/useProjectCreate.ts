import { useLayoutEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  projectHomeKey,
  useProjectScope,
  useScopedAction,
  type ProjectScope,
} from "./useProjectAction";

type Project = { id: string };

class RemovedDuringRead extends Error {}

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

function statusOf(error: unknown) {
  if (
    error &&
    typeof error === "object" &&
    "status" in error &&
    typeof error.status === "number"
  )
    return error.status;
  return 0;
}

/** Only the user can retry. A confirmed POST is never repeated to retry a failed GET. */
export function useProjectCreate<T extends Project, V = void>(
  options: ProjectScope,
  creator: ProjectCreation<T, V> | ((value: V) => Promise<T>),
  callbacks: {
    onSuccess: (project: T, value: V, retried: boolean) => void;
    onError: (error: unknown, value: V) => void;
    /** Only supply for a complete, unfiltered project collection. */
    isListed?: (id: string) => boolean;
    onUnconfirmed?: () => void;
  },
) {
  const scope = useProjectScope(options);
  const attempt = useRef<Attempt<T, V> | null>(null);
  const [review, setReview] = useState<Attempt<T, V> | null>(null);
  const remember = (item: Attempt<T, V> | null) => {
    attempt.current = item;
    setReview(item);
  };
  useLayoutEffect(() => {
    remember(null);
  }, [scope]);

  const action = useScopedAction(scope, {
    mutationFn: async ({ value, retry }: Call<T, V>) => {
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
        // A full list can lose a row in the same cache entry while the
        // details response is in flight (including a provider-specific delete).
        const listed = callbacks.isListed?.(id);
        const latest = await creator.reload(id);
        if (!scope.current()) return;
        if (listed && !callbacks.isListed?.(id)) throw new RemovedDuringRead();
        if (latest?.id !== id) throw new Error("项目详情和创建回执不一致。");
        return latest;
      } catch (error) {
        if (!scope.current()) return;
        const status = statusOf(error);
        if (
          error instanceof RemovedDuringRead ||
          status === 410 ||
          (retry && status === 404)
        ) {
          remember(null);
          throw new Error("创建回执已失效或项目已删除，请刷新列表核对。");
        }
        if (
          !request.confirmedId &&
          status >= 400 &&
          status < 500 &&
          status !== 408 &&
          !(retry && status === 429)
        ) {
          remember(null);
          throw error;
        }
        remember(request);
        callbacks.onUnconfirmed?.();
      }
    },
    onSuccess: (project, { value, retry }) => {
      if (!project) return;
      remember(null);
      callbacks.onSuccess(project, value, !!retry);
    },
    onError: (error, { value }) => callbacks.onError(error, value),
  });
  return {
    isPending: action.isPending,
    running: action.running,
    needsReview: !!review,
    confirmed: !!review?.confirmedId,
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
