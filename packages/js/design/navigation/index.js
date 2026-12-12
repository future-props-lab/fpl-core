import {
  createContext,
  createElement,
  startTransition,
  useState,
  useMemo,
  useCallback,
  useContext,
  useEffect,
  useRef,
} from "react";

const BEFORE_NAVIGATION = "future-props:before-navigation";
export const NAVIGATION_COMMITTED = "future-props:navigation-committed";
const workshopHome = "/core/";

/** Page recovery only navigates. Refresh keeps the current query and fragment. */
export function recoverPage(home = false) {
  guardedNavigation(() => {
    if (home) window.location.assign(workshopHome);
    else window.location.reload();
  }, true);
}

/** Return true when a draft owner deferred the supplied continuation. */
export function guardedNavigation(proceed, documentNavigation = false) {
  const event = Object.assign(
    new CustomEvent(BEFORE_NAVIGATION, {
      cancelable: true,
      detail: proceed,
    }),
    { documentNavigation },
  );
  const immediate = window.dispatchEvent(event);
  if (immediate) proceed();
  return !immediate;
}

export const ProtectionContext = createContext(null);

export function useNavigationProtection() {
  return useContext(ProtectionContext);
}

/** Register an owner's current save/leave rule for the mounted application. */
export function useNavigationGuard(guard) {
  const protection = useNavigationProtection();
  const current = useRef(guard);
  current.current = guard;
  useEffect(
    () => protection?.register((resume) => current.current(resume)),
    [protection],
  );
}

/** Adapter for editors that expose an explicit guard registration port. */
export function useNavigationGuardRegistration() {
  const protection = useNavigationProtection();
  const unregister = useRef(undefined);
  useEffect(() => () => unregister.current?.(), []);
  return useCallback(
    (guard) => {
      unregister.current?.();
      unregister.current = guard ? protection?.register(guard) : undefined;
    },
    [protection],
  );
}

export function NavigationProtection({ children }) {
  const guards = useRef(new Map());
  const approvedUnload = useRef(false);
  const register = useCallback((guard) => {
    const key = Symbol();
    guards.current.set(key, guard);
    return () => {
      guards.current.delete(key);
    };
  }, []);
  const protect = useCallback(
    (proceed, documentNavigation = false) => {
      const pending = [...guards.current.entries()];
      let deferred = false;
      const step = (index) => {
        if (index === pending.length) {
          if (deferred) {
            if (documentNavigation) approvedUnload.current = true;
            proceed();
          }
          return;
        }
        const [key, guard] = pending[index];
        if (!guards.current.has(key)) {
          step(index + 1);
          return;
        }
        // A guard may resume synchronously, or more than once from competing
        // save and dialog callbacks. Advance each step exactly once.
        let resumed = false;
        const resume = () => {
          if (resumed) return;
          resumed = true;
          step(index + 1);
        };
        if (guard(resume)) {
          if (!resumed) deferred = true;
        } else resume();
      };
      step(0);
      return deferred;
    },
    [],
  );
  const value = useMemo(
    () => ({ register, protect, allowsUnload: () => approvedUnload.current }),
    [register, protect],
  );
  useEffect(() => {
    const before = (event) => {
      if (event.defaultPrevented) return;
      const resume = event.detail;
      if (
        typeof resume === "function" &&
        protect(resume, event.documentNavigation ?? true)
      )
        event.preventDefault();
    };
    const unload = () =>
      setTimeout(() => {
        approvedUnload.current = false;
      });
    window.addEventListener("beforeunload", unload);
    window.addEventListener(BEFORE_NAVIGATION, before);
    return () => {
      window.removeEventListener("beforeunload", unload);
      window.removeEventListener(BEFORE_NAVIGATION, before);
    };
  }, [protect]);
  return createElement(ProtectionContext, { value }, children);
}

const historyKey = "fplApplicationNavigation";
const currentPath = () => location.pathname + location.search + location.hash;


/** Keep navigation inside one independently loaded application in its current document. */
export function useApplicationNavigation(
  scope,
  ownsPath,
) {
  const protection = useNavigationProtection();
  const [path, setPath] = useState(currentPath);
  const current = useRef({ path, index: 0 });
  const readIndex = useCallback(() => {
    const state = history.state?.[historyKey];
    return state?.scope === scope && Number.isInteger(state.index)
      ? state.index
      : undefined;
  }, [scope]);
  const stateFor = useCallback(
    (index) => ({
      ...history.state,
      [historyKey]: { scope, index },
    }),
    [scope],
  );
  const publish = useCallback((entry, transition = true) => {
    current.current = entry;
    // A confirmed departure must unmount the old draft owner immediately;
    // otherwise an immediate Back can be intercepted by its retiring guard.
    if (transition) startTransition(() => setPath(entry.path));
    else setPath(entry.path);
    window.dispatchEvent(new Event(NAVIGATION_COMMITTED));
  }, []);
  const navigate = useCallback(
    (target) => {
      const url = new URL(target, location.href);
      const local = url.origin === location.origin && ownsPath(url.pathname);
      const next = url.pathname + url.search + url.hash;
      if (url.origin === location.origin && next === current.current.path)
        return;
      let deferred = false;
      const proceed = () => {
        if (!local) {
          location.assign(url.href);
          return;
        }
        const index = current.current.index + 1;
        history.pushState(stateFor(index), "", next);
        publish({ path: next, index }, !deferred);
      };
      deferred = guardedNavigation(proceed, !local);
    },
    [ownsPath, publish, stateFor],
  );

  useEffect(() => {
    current.current = { path: currentPath(), index: readIndex() ?? 0 };
    history.replaceState(stateFor(current.current.index), "");
    let restoring;
    let approved;
    const pop = () => {
      const next = { path: currentPath(), index: readIndex() };
      const previous = current.current;
      if (restoring) {
        // Rewind the browser's cursor while the draft owner decides. No new
        // entries are added, so cancelling Back also preserves Forward.
        if (next.index !== previous.index) {
          if (next.index !== undefined) history.go(previous.index - next.index);
          return;
        }
        const attempt = restoring;
        restoring = undefined;
        attempt.restored = true;
        if (attempt.approved) {
          approved = attempt.next;
          history.go(attempt.next.index - previous.index);
        }
        return;
      }
      if (approved?.path === next.path && approved.index === next.index) {
        approved = undefined;
        publish(next, false);
        return;
      }
      if (next.path === previous.path) return;
      if (next.index === undefined || next.index === previous.index) {
        // An entry created outside this controller has no cursor metadata.
        // Restore the mounted page before applying the ordinary guarded route.
        history.replaceState(stateFor(previous.index), "", previous.path);
        navigate(next.path);
        return;
      }
      const attempt = {
        next: next,
        restored: false,
        approved: false,
      };
      const resume = () => {
        attempt.approved = true;
        if (attempt.restored) {
          approved = attempt.next;
          history.go(attempt.next.index - current.current.index);
        }
      };
      if (protection?.protect(resume)) {
        restoring = attempt;
        history.go(previous.index - next.index);
      } else publish(next);
    };
    const follow = (event) => {
      if (
        event.defaultPrevented ||
        event.button !== 0 ||
        event.metaKey ||
        event.ctrlKey ||
        event.shiftKey ||
        event.altKey
      )
        return;
      const anchor =
        event.target instanceof Element
          ? event.target.closest("a[href]")
          : null;
      if (
        !(anchor instanceof HTMLAnchorElement) ||
        (anchor.target && anchor.target !== "_self") ||
        anchor.hasAttribute("download")
      )
        return;
      const url = new URL(anchor.href);
      if (url.origin !== location.origin || !ownsPath(url.pathname)) return;
      event.preventDefault();
      navigate(url.href);
    };
    window.addEventListener("popstate", pop);
    document.addEventListener("click", follow);
    return () => {
      window.removeEventListener("popstate", pop);
      document.removeEventListener("click", follow);
    };
  }, [navigate, ownsPath, protection, publish, readIndex, stateFor]);

  return { path, navigate };
}

/** Adapt a workshop's route catalog without taking ownership of its pages or access rules. */
export function useWorkshopNavigation(module, appsPath = workshopHome) {
  const ownsPath = useCallback(
    (path) =>
      (path === module.definition.path ||
        path.startsWith(module.definition.path + "/")) &&
      Boolean(module.matchPath(path)),
    [module],
  );
  const { path, navigate: go } = useApplicationNavigation(
    module.definition.id,
    ownsPath,
  );
  const navigate = useCallback(
    (page, projectId, documentId) => {
      const target =
        page === "apps" ? appsPath : module.pathFor(page, projectId, documentId);
      if (target) go(target);
    },
    [appsPath, go, module],
  );
  return {
    route: module.matchPath(new URL(path, location.origin).pathname),
    navigate,
    go,
  };
}
