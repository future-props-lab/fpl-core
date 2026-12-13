import test from "node:test";
import assert from "node:assert/strict";
import { describeOperation } from "../packages/js/runtime/dsh/operation-description.mjs";

function freeze(value) {
  if (value && typeof value === "object") {
    for (const child of Object.values(value)) freeze(child);
    Object.freeze(value);
  }
  return value;
}

test("recursive and repeated component refs close once and omit unrelated schemas", () => {
  const node = { type: "object", properties: { next: { $ref: "#/components/schemas/Node" }, label: { $ref: "#/components/schemas/Label" } } };
  const label = { type: "string" };
  const schemas = { Node: node, Label: label, Unused: { type: "number" } };
  const operation = { responses: { 200: { schema: { $ref: "#/components/schemas/Node" } }, 201: { schema: { $ref: "#/components/schemas/Node" } } } };
  const result = describeOperation(operation, schemas);
  assert.equal(result.operation, operation);
  assert.deepEqual(Object.keys(result.schemas), ["Node", "Label"]);
  assert.equal(result.schemas.Node, node);
  assert.equal(result.schemas.Label, label);
});

test("missing components stay unresolved without introducing invented definitions", () => {
  const operation = { schema: { $ref: "#/components/schemas/Missing" } };
  assert.deepEqual(describeOperation(operation, {}), { operation, schemas: {} });
  assert.equal(operation.schema.$ref, "#/components/schemas/Missing");
});

test("empty, null and absent operations retain their original value", () => {
  for (const operation of [undefined, null, {}, [], false, "literal"]) {
    assert.deepEqual(describeOperation(operation, { Unused: {} }), { operation, schemas: {} });
  }
});

test("the existing last-in-first-out traversal and reference object order remain stable", () => {
  const schemas = { First: { type: "string" }, Last: { $ref: "#/components/schemas/Child" }, Child: { type: "integer" } };
  const operation = { parameters: [{ $ref: "#/components/schemas/First" }, { $ref: "#/components/schemas/Last" }] };
  assert.deepEqual(Object.keys(describeOperation(operation, schemas).schemas), ["Last", "Child", "First"]);
});

test("deep-frozen host specifications are not mutated and successive calls remain independent", () => {
  const schemas = freeze({ One: { properties: { value: { type: "string" } } }, Two: { type: "number" } });
  const operation = freeze({ requestBody: { schema: { $ref: "#/components/schemas/One" } } });
  const before = JSON.stringify({ operation, schemas });
  const first = describeOperation(operation, schemas);
  first.schemas.extra = "caller-owned output";
  const second = describeOperation(operation, schemas);
  assert.notEqual(first.schemas, second.schemas);
  assert.deepEqual(Object.keys(second.schemas), ["One"]);
  assert.equal(JSON.stringify({ operation, schemas }), before);
});
