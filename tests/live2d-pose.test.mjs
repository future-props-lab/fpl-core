import assert from "node:assert/strict";
import test from "node:test";
import {
  blendParameters,
  evaluate,
  idlePose,
  motionPose,
  parameterValues,
  viewCamera,
} from "../packages/js/design/live2d-pose/index.ts";

const model = () => ({
  width: 200,
  height: 100,
  cameras: {},
  parameters: [{ id: "x", minimum: 0, maximum: 10, default: 2, bindings: [] }],
  expressions: [{ id: "smile", values: { x: 3 } }],
  motions: [
    {
      id: "move",
      fps: 10,
      duration: 10,
      loopEnd: 10,
      tracks: [
        {
          parameterId: "x",
          keys: [
            { frame: 10, value: 10 },
            { frame: 0, value: 0, interpolation: "linear" },
          ],
        },
      ],
    },
  ],
  parts: [],
  bones: [],
  deformers: [],
  idleBehavior: null,
});
const part = (id, order) => ({
  id,
  order,
  x: 1,
  y: 2,
  vertices: [{ x: 1, y: 0 }],
  opacity: 0.8,
});
const bone = (id, offsetX) => ({
  id,
  x: 0,
  y: 0,
  offsetX,
  offsetY: 0,
  rotation: 0,
  scale: 1,
  spring: 1,
});

test("motion tracks override expressions, overrides clamp, and sampling does not sort the source", () => {
  const doc = model();
  const values = (frame) => parameterValues(doc, frame, "move", "smile").x;
  assert.equal(parameterValues(doc).x, 2);
  assert.equal(parameterValues(doc, 0, undefined, "smile").x, 3);
  assert.deepEqual([-1, 2.5, 11].map(values), [0, 2.5, 10]);
  assert.equal(parameterValues(doc, 1, "move", "smile", { x: 98 }).x, 10);
  assert.equal(parameterValues(doc, 1, "move", "smile", { x: -1 }).x, 0);
  const track = doc.motions[0].tracks[0];
  assert.equal(track.keys[0].frame, 10);
  track.keys[1].interpolation = "hold";
  assert.equal(values(9), 0);
  track.keys[1].interpolation = "smooth";
  assert.equal(values(2.5), 1.5625);
  track.keys = [];
  assert.equal(values(9), 3);
});

test("loop and onceHold use separate still frames and clamp at the end", () => {
  const doc = model();
  const loop = { motion: doc.motions[0], expressionId: "smile" };
  const once = { ...loop, playback: "onceHold" };
  assert.equal(motionPose(doc, loop, 1250, 0).values.x, 2.5);
  assert.equal(motionPose(doc, once, 1250, 0).values.x, 10);
  assert.equal(motionPose(doc, loop, 1250).values.x, 0);
  assert.equal(motionPose(doc, once, 0).values.x, 10);
  loop.motion.loopEnd = 0;
  assert.equal(motionPose(doc, loop, 1250, 42).values.x, 0);
});

test("a transition blends shared keys without losing newly introduced parameters", () => {
  const initial = { x: 0, removed: 5 },
    target = { x: 10, y: 3 };
  assert.deepEqual(blendParameters(initial, target, 0.25), { x: 2.5, y: 3 });
  assert.deepEqual(blendParameters(initial, target, -1), { x: 0, y: 3 });
  assert.deepEqual(blendParameters(initial, target, 2), target);
  assert.deepEqual(blendParameters(null, target, 0.25), target);
  assert.deepEqual(initial, { x: 0, removed: 5 });
  assert.deepEqual(target, { x: 10, y: 3 });
});

test("idle respects motion and expression ownership, blinks and protects the animation clock", () => {
  const doc = model();
  doc.parameters[0].default = 1;
  doc.idleBehavior = {
    intensity: 1,
    blinkParameter: "x",
    springBones: ["hair", "missing"],
  };
  doc.bones = [bone("hair", 0)];
  const base = { x: 0.4 };
  const closed = idlePose(doc, base, 1700);
  assert.equal(closed.values.x, 0);
  assert.equal(idlePose(doc, base, 1825).values.x, 1);
  assert.equal(idlePose(doc, base, 1700, "move").values.x, 0.4);
  assert.equal(idlePose(doc, base, 1700, undefined, "smile").values.x, 0.4);
  assert.ok(Number.isFinite(closed.rotations.hair));
  assert.equal(closed.rotations.missing, undefined);
  assert.deepEqual(idlePose(doc, base, Infinity), {
    values: base,
    rotations: {},
  });
  doc.idleBehavior.intensity = 0;
  assert.deepEqual(idlePose(doc, base, 1700), { values: base, rotations: {} });
  assert.deepEqual(base, { x: 0.4 });
});

test("pose evaluation applies binding deltas, sorts layers and leaves the document unchanged", () => {
  const doc = model();
  doc.parts = [part("front", 2), part("back", 1)];
  doc.parameters[0].bindings = [
    {
      targetId: "front",
      keys: [
        { value: 0, opacity: 0, points: [{ x: 0, y: 1 }] },
        { value: 10, opacity: 1, points: [{ x: 10, y: 1 }] },
      ],
    },
    { targetId: "back", keys: [] },
  ];
  const before = structuredClone(doc);
  const result = evaluate(doc, { x: 7 });
  assert.deepEqual(
    result.parts.map((p) => p.id),
    ["back", "front"],
  );
  assert.equal(result.parts[1].opacity, 1);
  assert.deepEqual(result.parts[1].worldVertices, [{ x: 7, y: 2 }]);
  assert.deepEqual(doc, before);
});

test("bilinear deformation feeds its rotation parent and cycles visit each node once", () => {
  const doc = model();
  doc.parts = [{ ...part("layer", 1), parentId: "grid" }];
  doc.deformers = [
    {
      id: "grid",
      parentId: "rotate",
      kind: "warp",
      x: 0,
      y: 0,
      columns: 1,
      rows: 1,
      width: 4,
      height: 4,
      scale: 1,
      points: [
        { x: 0, y: 0 },
        { x: 4, y: 0 },
        { x: 0, y: 4 },
        { x: 8, y: 8 },
      ],
    },
    {
      id: "rotate",
      parentId: "grid",
      kind: "rotation",
      x: 0,
      y: 0,
      rotation: 90,
      scale: 1,
    },
  ];
  const point = evaluate(doc, {}).parts[0].worldVertices[0];
  assert.ok(Math.abs(point.x + 3) < 1e-10);
  assert.ok(Math.abs(point.y - 3) < 1e-10);
});

test("weighted bones use hierarchical transforms, including supplied idle rotations", () => {
  const doc = model();
  doc.parts = [
    {
      ...part("layer", 1),
      skinWeights: [
        [
          { boneId: "a", weight: 0.25 },
          { boneId: "b", weight: 0.75 },
        ],
      ],
    },
  ];
  doc.bones = [{ ...bone("a", 4), parentId: "b" }, bone("b", 2)];
  const posed = evaluate(doc, {}, { a: 90 });
  assert.deepEqual(posed.parts[0].worldVertices, [{ x: 4, y: 2 }]);
  assert.equal(doc.bones[0].rotation, 0);
  doc.bones[1].parentId = "a";
  assert.deepEqual(evaluate(doc, {}).parts[0].worldVertices, [{ x: 8, y: 2 }]);
});

test("stage crop is centered horizontally and bottom-aligned vertically", () => {
  const doc = model();
  doc.cameras.stage = { x: 10, y: 5, width: 100, height: 100 };
  assert.deepEqual(viewCamera(doc, "stage", 1, 2), {
    x: 35,
    y: 5,
    width: 50,
    height: 100,
  });
  assert.deepEqual(viewCamera(doc, "stage", 2, 1), {
    x: 10,
    y: 55,
    width: 100,
    height: 50,
  });
  assert.deepEqual(viewCamera(doc, "stage", 0, 0), doc.cameras.stage);
  assert.deepEqual(viewCamera(doc, "avatar", 1, 1), {
    x: 0,
    y: 0,
    width: 200,
    height: 100,
  });
});
