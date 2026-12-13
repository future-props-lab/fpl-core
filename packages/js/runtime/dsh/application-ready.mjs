/** Observe readiness without owning an application's process or capabilities.
 * register(ready) returns the disposer for the host's application registration.
 */
export function watchApplicationReady({ endpoint, application, register }) {
  const lifetime = new AbortController();
  let disposed = false, pending = false, state, unregister;
  const publish = (ready) => {
    if (disposed || state === ready) return;
    const remove = unregister;
    unregister = undefined;
    state = undefined;
    remove?.();
    if (disposed) return;
    const next = register(ready);
    if (disposed) { next?.(); return; }
    unregister = next;
    state = ready;
  };
  const probe = async () => {
    if (disposed || pending) return;
    pending = true;
    try {
      const response = await fetch(new URL("/ready", endpoint), {
        signal: AbortSignal.any([lifetime.signal, AbortSignal.timeout(2000)]),
        redirect: "error",
      });
      const result = response.ok ? await response.json() : null;
      publish(result?.status === "ready" && result?.application === application);
    } catch {
      // A failed host registration must not suppress the next polling attempt.
      // Initial offline registration still throws synchronously to the host.
      try { publish(false); } catch { /* Retry on the next interval. */ }
    } finally {
      pending = false;
    }
  };
  publish(false);
  void probe();
  const timer = setInterval(() => void probe(), 5000);
  return () => {
    if (disposed) return;
    disposed = true;
    clearInterval(timer);
    lifetime.abort();
    const remove = unregister;
    unregister = undefined;
    remove?.();
  };
}
