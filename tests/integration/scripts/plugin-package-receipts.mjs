import { readFile } from "node:fs/promises";
import { createHash } from "node:crypto";
export const applications = [
  "visual-workshop",
  "video-editor",
  "presentation-workshop",
  "thought-workshop",
];
/** Require a complete declared combination; a cached profile must never fill missing entries. */
export async function readPluginReceipts(file) {
  const rows = JSON.parse(await readFile(file, "utf8"));
  if (
    !Array.isArray(rows) ||
    rows.length !== applications.length ||
    new Set(rows.map((r) => r.application)).size !== applications.length
  )
    throw Error("Expected exactly four independent plugin receipts");
  for (const application of applications) {
    const row = rows.find((r) => r.application === application);
    if (
      !row ||
      row.package !== "@dsh-plugin-fpl/dsh-" + application ||
      typeof row.version !== "string"
    )
      throw Error("Plugin receipt identity mismatch: " + application);
    const actual =
      "sha512-" +
      createHash("sha512")
        .update(await readFile(row.artifact))
        .digest("base64");
    if (actual !== row.integrity)
      throw Error("Plugin artifact integrity differs: " + application);
  }
  return rows;
}
