import type { Camera, PosedPart } from "@fpl/live2d-pose";

function affine(source: number[][], target: number[][]) {
  const [[x1, y1], [x2, y2], [x3, y3]] = source;
  const determinant = x1 * (y2 - y3) + x2 * (y3 - y1) + x3 * (y1 - y2);
  if (Math.abs(determinant) < 1e-8) return null;
  const solve = (axis: number) => {
    const [z1, z2, z3] = target.map((point) => point[axis]);
    return [
      (z1 * (y2 - y3) + z2 * (y3 - y1) + z3 * (y1 - y2)) / determinant,
      (z1 * (x3 - x2) + z2 * (x1 - x3) + z3 * (x2 - x1)) / determinant,
      (z1 * (x2 * y3 - x3 * y2) + z2 * (x3 * y1 - x1 * y3)) / determinant,
    ];
  };
  const [a, c, e] = solve(0);
  const [b, d, f] = solve(1);
  return [a, b, c, d, e, f] as const;
}

function drawPart(
  layerCtx: CanvasRenderingContext2D,
  part: PosedPart,
  image: HTMLImageElement,
  camera: Camera,
) {
  const { width, height } = layerCtx.canvas;
  for (let offset = 0; offset < part.triangles.length; offset += 3) {
    const ids = part.triangles.slice(offset, offset + 3);
    const source = ids.map((id) => [
      part.uvs[id].x * image.width,
      part.uvs[id].y * image.height,
    ]);
    const target = ids.map((id) => [
      ((part.worldVertices[id].x - camera.x) * width) / camera.width,
      ((part.worldVertices[id].y - camera.y) * height) / camera.height,
    ]);
    const transform = affine(source, target);
    if (!transform) continue;
    layerCtx.save();
    layerCtx.beginPath();
    layerCtx.moveTo(target[0][0], target[0][1]);
    layerCtx.lineTo(target[1][0], target[1][1]);
    layerCtx.lineTo(target[2][0], target[2][1]);
    layerCtx.closePath();
    layerCtx.clip();
    layerCtx.setTransform(...transform);
    layerCtx.drawImage(image, 0, 0);
    layerCtx.restore();
  }
}
export async function renderStaticPose(
  parts: PosedPart[],
  urls: Map<string, string>,
  camera: Camera,
  width: number,
  height: number,
  signal?: AbortSignal,
): Promise<string> {
  signal?.throwIfAborted();
  const images = new Map<string, HTMLImageElement>();
  const layers = new Map<string, HTMLCanvasElement>();
  const byId = new Map(parts.map((part) => [part.id, part]));
  const masks = new Set(parts.map((part) => part.maskId));
  const canvas = document.createElement("canvas");
  canvas.width = width;
  canvas.height = height;
  const clearImages = () => {
    for (const image of images.values()) image.removeAttribute("src");
    images.clear();
  };
  function layerFor(
    part: PosedPart,
    path = new Set<string>(),
  ): HTMLCanvasElement | undefined {
    if (path.has(part.id)) throw new Error("角色遮罩不能循环引用");
    const cached = layers.get(part.id);
    if (cached) return cached;
    const image = images.get(part.assetId);
    if (!image) return;
    path.add(part.id);
    const source = part.maskId && byId.get(part.maskId);
    const clip = source && layerFor(source, path);
    const layer = document.createElement("canvas");
    layers.set(part.id, layer);
    layer.width = width;
    layer.height = height;
    const ctx = layer.getContext("2d");
    if (!ctx) throw new Error("无法创建备用画布");
    drawPart(ctx, part, image, camera);
    if (clip) {
      ctx.globalCompositeOperation = "destination-in";
      ctx.globalAlpha = source.opacity;
      ctx.drawImage(clip, 0, 0);
    }
    return layer;
  }
  signal?.addEventListener("abort", clearImages, { once: true });
  try {
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("无法创建备用画布");
    await Promise.all(
      [...urls].map(async ([id, url]) => {
        const image = new Image();
        images.set(id, image);
        image.src = url;
        await image.decode();
      }),
    );
    signal?.throwIfAborted();
    for (const part of parts) {
      if (!part.visible || part.opacity <= 0) continue;
      const layer = layerFor(part);
      if (!layer) continue;
      ctx.globalAlpha = part.opacity;
      ctx.drawImage(layer, 0, 0);
      if (!masks.has(part.id)) {
        layer.width = layer.height = 0;
        layers.delete(part.id);
      }
    }
    return canvas.toDataURL("image/png");
  } finally {
    signal?.removeEventListener("abort", clearImages);
    clearImages();
    for (const layer of layers.values()) layer.width = layer.height = 0;
    canvas.width = canvas.height = 0;
  }
}
