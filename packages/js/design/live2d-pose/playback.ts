import { idlePose } from "./idle.ts";
import { parameterValues } from "./pose.ts";
import type { CharacterDocument, Camera, Motion } from "./types.ts";

export function viewCamera(
  model: CharacterDocument,
  name: "avatar" | "stage",
  width: number,
  height: number,
): Camera {
  const camera = model.cameras?.[name] ?? {
    x: 0,
    y: 0,
    width: model.width,
    height: model.height,
  };
  if (name === "avatar" || !(width > 0 && height > 0)) return camera;
  const ratio = width / height;
  if (ratio < camera.width / camera.height) {
    const cropWidth = camera.height * ratio;
    return {
      ...camera,
      x: camera.x + (camera.width - cropWidth) / 2,
      width: cropWidth,
    };
  }
  const cropHeight = camera.width / ratio;
  return {
    ...camera,
    y: camera.y + camera.height - cropHeight,
    height: cropHeight,
  };
}

/** Omit idleElapsedMs for a still frame. Motion and idle clocks are independent. */
export function motionPose(
  model: CharacterDocument,
  binding: {
    motion: Motion;
    expressionId: string;
    playback?: "loop" | "onceHold";
  },
  elapsedMs: number,
  idleElapsedMs?: number,
) {
  const { motion, expressionId, playback } = binding;
  const once = playback === "onceHold";
  const still = idleElapsedMs === undefined;
  const elapsedFrames = (elapsedMs * motion.fps) / 1000;
  const frame = once
    ? still
      ? motion.duration
      : Math.min(motion.duration, elapsedFrames)
    : still || motion.loopEnd <= 0
      ? 0
      : elapsedFrames % motion.loopEnd;
  const base = parameterValues(model, frame, motion.id, expressionId);
  return still
    ? { values: base, rotations: {} as Record<string, number> }
    : idlePose(model, base, idleElapsedMs, motion.id, expressionId);
}

export function blendParameters(
  from: Record<string, number> | null,
  target: Record<string, number>,
  ratio: number,
) {
  if (!from || ratio >= 1) return target;
  const blend = Math.max(0, ratio);
  return Object.fromEntries(
    Object.entries(target).map(([key, value]) => [
      key,
      (from[key] ?? value) * (1 - blend) + value * blend,
    ]),
  );
}
