import {
  Application,
  Assets,
  AlphaMask,
  Container,
  Mesh,
  MeshGeometry,
  type Texture,
} from "pixi.js";
import type { PosedPart } from "@fpl/live2d-pose";
import type { AvatarRenderer } from "./avatarScene";
import { renderStaticPose } from "./avatarStatic";

function positions(part: PosedPart) {
  return new Float32Array(part.worldVertices.flatMap(({ x, y }) => [x, y]));
}

function createPoseMeshes(parts: PosedPart[], textures: Map<string, Texture>) {
  const container = new Container();
  const byId = new Map(parts.map((part) => [part.id, part]));
  // Each clipping effect owns a separate copy. A part can also appear independently.
  const meshes = new Map<
    string,
    { mesh: Mesh<MeshGeometry>; mask: boolean }[]
  >();
  function add(
    part: PosedPart,
    mask = false,
    path = new Set<string>(),
  ): Mesh<MeshGeometry> | undefined {
    const texture = textures.get(part.assetId);
    if (!texture) return;
    if (path.has(part.id)) throw new Error("角色遮罩不能循环引用");
    path.add(part.id);
    const source = part.maskId && byId.get(part.maskId);
    const clip = source && add(source, true, path);
    const geometry = new MeshGeometry({
      positions: positions(part),
      uvs: new Float32Array(part.uvs.flatMap(({ x, y }) => [x, y])),
      indices: new Uint32Array(part.triangles),
    });
    const mesh = new Mesh({ geometry, texture });
    // Mesh.destroy detaches the geometry. These buffers belong to this mesh,
    // while the texture belongs to the shared Pixi Assets cache.
    mesh.once("destroyed", () => geometry.destroy(true));
    container.addChild(mesh);
    mesh.alpha = part.opacity;
    mesh.visible = mask || part.visible;
    const copies = meshes.get(part.id) ?? [];
    copies.push({ mesh, mask });
    meshes.set(part.id, copies);
    if (clip) {
      mesh.addEffect(new AlphaMask({ mask: clip }));
      mesh.setMask({ channel: "alpha", inverse: false });
    }
    return mesh;
  }
  try {
    for (const part of parts) add(part);
  } catch (error) {
    container.destroy({ children: true });
    throw error;
  }
  return {
    container,
    update(next: PosedPart[]) {
      for (const part of next) {
        const copies = meshes.get(part.id);
        if (!copies) continue;
        const vertices = positions(part);
        for (const { mesh, mask } of copies) {
          mesh.geometry.positions = vertices;
          mesh.alpha = part.opacity;
          mesh.visible = mask || part.visible;
        }
      }
    },
  };
}

export const pixiAvatarRenderer = {
  createApplication: () => new Application(),
  loadTexture: (src) => Assets.load<Texture>({ src, parser: "texture" }),
  createPoseMeshes,
  renderStaticPose,
} satisfies AvatarRenderer;
