import type { Reference } from "./protocol";
export const referenceLimit = 20;

export function referenceKey({ target, source, id }: Reference) {
  return target
    ? JSON.stringify([
        target.project_resource,
        target.project_id,
        target.element_kind,
        target.element_id,
        target.parent_id ?? null,
      ])
    : JSON.stringify([source, id]);
}

export function mergeReferences(
  previous: Reference[],
  incoming: readonly Reference[],
) {
  const items = new Map(previous.map((ref) => [referenceKey(ref), ref]));
  for (const ref of incoming) {
    const key = referenceKey(ref);
    if (items.has(key) || items.size < referenceLimit) items.set(key, ref);
  }
  return [...items.values()];
}
