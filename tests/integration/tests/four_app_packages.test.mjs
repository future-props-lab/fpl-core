import { test } from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtemp, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  applications,
  readPluginReceipts,
} from "../scripts/plugin-package-receipts.mjs";
test("rejects missing identities and changed archive bytes before loading the Harness", async () => {
  const directory = await mkdtemp(join(tmpdir(), "fpl-package-integrity-"));
  try {
    const rows = [];
    for (const application of applications) {
      const bytes = Buffer.from(application),
        artifact = join(directory, application + ".tgz");
      await writeFile(artifact, bytes);
      rows.push({
        application,
        package: "@dsh-plugin-fpl/dsh-" + application,
        version: "0.1.0",
        artifact,
        integrity:
          "sha512-" + createHash("sha512").update(bytes).digest("base64"),
      });
    }
    const receipt = join(directory, "receipts.json");
    await writeFile(receipt, JSON.stringify(rows));
    assert.deepEqual(await readPluginReceipts(receipt), rows);
    await writeFile(receipt, JSON.stringify(rows.slice(1)));
    await assert.rejects(readPluginReceipts(receipt), /exactly four/);
    await writeFile(
      receipt,
      JSON.stringify([rows[0], rows[0], ...rows.slice(2)]),
    );
    await assert.rejects(readPluginReceipts(receipt), /exactly four/);
    await writeFile(receipt, JSON.stringify(rows));
    await writeFile(rows[0].artifact, "changed");
    await assert.rejects(readPluginReceipts(receipt), /integrity differs/);
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});
