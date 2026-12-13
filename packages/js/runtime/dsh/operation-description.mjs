/** Describe a host-owned OpenAPI operation and its reachable schema components.
 * No IO, authorization or service startup is performed. Component objects and
 * traversal order are preserved; unresolved references remain in the operation.
 */
export function describeOperation(operation, schemas) {
  const selected = {}, pending = [operation];
  while (pending.length) {
    const value = pending.pop();
    if (Array.isArray(value)) {
      pending.push(...value);
      continue;
    }
    if (!value || typeof value !== "object") continue;
    const name = value.$ref?.split("/").at(-1);
    if (name && schemas[name] && !selected[name]) {
      selected[name] = schemas[name];
      pending.push(schemas[name]);
    }
    pending.push(...Object.values(value).filter((v) => v && typeof v === "object"));
  }
  return { operation, schemas: selected };
}
