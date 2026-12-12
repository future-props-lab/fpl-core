import assert from "node:assert/strict";
import test from "node:test";
import { autodlPresets } from "../web/src/features/models/catalog/autodlPresets.ts";

test("the shared catalog offers the H3 INT8 AutoDL workflow", () => {
  const workflow = autodlPresets.find(
    ({ value }) => value === "minimax_h3_adl_int8",
  );
  assert.equal(workflow?.label, "H3极速生视频(质量高并发高)");
});
