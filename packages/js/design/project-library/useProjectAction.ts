import {
  useCallback,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import {
  notifyManager,
  useQueryClient,
  type QueryKey,
} from "@tanstack/react-query";

export type ProjectScope = {
  owner: string | null;
  queryKey: QueryKey;
  enabled?: boolean;
};

export function projectHomeKey(queryKey: QueryKey, owner: string | null) {
  return [...queryKey, "home", owner] as const;
}

type Action<R, V> = {
  mutationFn: (value: V) => Promise<R>;
  onSuccess?: (result: R, value: V) => void;
  onError: (error: unknown, value: V) => void;
};

/** The lifetime is shared by a write and any follow-up reads it starts. */
export function useProjectScope({
  owner,
  queryKey,
  enabled = true,
}: ProjectScope) {
  const client = useQueryClient();
  const cache = client.getQueryCache();
  const key = client.defaultQueryOptions({ queryKey }).queryHash;
  const entry = () => cache.get(key);
  // A refetch updates the same query. Clearing the cache and creating a new
  // query for the same key must retire both the old callbacks and their lock.
  // A query can be added during another component's render. Defer the React
  // notification, but keep the identity check in current() synchronous.
  const subscribe = useCallback(
    (update: () => void) => {
      const notify = notifyManager.batchCalls(update);
      return cache.subscribe(({ query, type }) => {
        if (query.queryHash === key && (type === "added" || type === "removed"))
          notify();
      });
    },
    [cache, key],
  );
  const original = useSyncExternalStore(subscribe, entry, entry);
  const scope = useMemo(
    () => ({
      active: false,
      queryHash: key,
      current() {
        return this.active && enabled && !!original && original === entry();
      },
    }),
    [client, owner, key, enabled, original],
  );
  useLayoutEffect(() => {
    scope.active = true;
    return () => {
      scope.active = false;
    };
  }, [scope]);
  return scope;
}

/** One operation per action. An issued write may complete, but an expired
 * page, account or cache entry can no longer consume its completion. */
export function useProjectAction<R, V = void>(
  options: ProjectScope,
  action: Action<R, V>,
) {
  return useScopedAction(useProjectScope(options), action);
}

export function useScopedAction<R, V>(
  scope: ReturnType<typeof useProjectScope>,
  action: Action<R, V>,
) {
  const lock = useRef<typeof scope | null>(null);
  const [pending, setPending] = useState<{
    scope: typeof scope;
    value: V;
  } | null>(null);
  useLayoutEffect(() => {
    // Release retained drafts when the list or identity is replaced.
    setPending((prior) => (prior?.scope === scope ? prior : null));
  }, [scope]);
  const running = () => lock.current === scope;
  const mutate = (value: V) => {
    if (!scope.current() || running()) return;
    lock.current = scope;
    setPending({ scope, value });
    async function run() {
      try {
        const result = await action.mutationFn(value);
        if (scope.current()) action.onSuccess?.(result, value);
      } catch (error) {
        if (scope.current()) action.onError(error, value);
      } finally {
        if (running()) {
          lock.current = null;
          if (scope.active) setPending(null);
        }
      }
    }
    void run();
  };
  return {
    mutate,
    running,
    isPending: pending?.scope === scope,
    variables: pending?.scope === scope ? pending.value : undefined,
  };
}
