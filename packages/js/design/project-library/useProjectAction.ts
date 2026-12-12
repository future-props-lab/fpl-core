import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { hashKey, useQueryClient, type QueryKey } from "@tanstack/react-query";

export type ProjectScope = { owner: string | null; queryKey: QueryKey };

/** One operation per action. An issued write may complete, but an expired
 * page, account or cache entry can no longer consume its completion. */
export function useProjectAction<R, V = void>(
  { owner, queryKey }: ProjectScope,
  action: {
    mutationFn: (value: V) => Promise<R>;
    onSuccess?: (result: R, value: V) => void;
    onError: (error: unknown, value: V) => void;
  },
) {
  const client = useQueryClient();
  const key = hashKey(queryKey);
  const scope = useMemo(() => ({ active: false }), [client, owner, key]);
  const lock = useRef<typeof scope | null>(null);
  const [pending, setPending] = useState<{
    scope: typeof scope;
    value: V;
  } | null>(null);
  useLayoutEffect(() => {
    scope.active = true;
    return () => {
      scope.active = false;
    };
  }, [scope]);
  const running = () => lock.current === scope;
  const mutate = (value: V) => {
    if (!scope.active || running()) return;
    const entry = () => client.getQueryCache().find({ queryKey, exact: true });
    const original = entry();
    if (!original) return;
    const current = () => scope.active && original === entry();
    lock.current = scope;
    setPending({ scope, value });
    async function run() {
      try {
        const result = await action.mutationFn(value);
        if (current()) action.onSuccess?.(result, value);
      } catch (error) {
        if (current()) action.onError(error, value);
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
