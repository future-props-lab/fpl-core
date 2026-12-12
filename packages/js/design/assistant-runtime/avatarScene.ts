import type { AssistantAvatarState as AvatarState } from "@fpl/core-ui/assistant-ui";
import type { Application, Container, Texture } from "pixi.js";
import {
  blendParameters,
  evaluate,
  motionPose,
  parameterValues,
  viewCamera,
  type Camera,
  type PosedPart,
} from "@fpl/live2d-pose";
import { boundPose, type AvatarModel } from "./avatarModel";

type View = "avatar" | "stage";
export type AvatarRenderer = {
  createApplication: () => Application;
  loadTexture: (url: string) => Promise<Texture>;
  createPoseMeshes: (
    parts: PosedPart[],
    textures: Map<string, Texture>,
  ) => { container: Container; update: (parts: PosedPart[]) => void };
  renderStaticPose: (
    parts: PosedPart[],
    urls: Map<string, string>,
    crop: Camera,
    width: number,
    height: number,
    signal?: AbortSignal,
  ) => Promise<string>;
};

export async function stillFrame(
  renderer: AvatarRenderer,
  { document: model, urls }: AvatarModel,
  state: AvatarState,
  camera: View,
  signal?: AbortSignal,
) {
  const width = camera === "avatar" ? 256 : 360;
  const height = camera === "avatar" ? 256 : 720;
  const pose = motionPose(model, boundPose(model, state), 0);
  return renderer.renderStaticPose(
    evaluate(model, pose.values).parts,
    urls,
    viewCamera(model, camera, width, height),
    width,
    height,
    signal,
  );
}

/** One surface owns its observers, animation and application. Textures are host-cached. */
export function startAvatarScene(
  renderer: AvatarRenderer,
  { document: model, urls }: AvatarModel,
  element: HTMLSpanElement,
  camera: View,
  readState: () => AvatarState,
  setStatus: (status: "poster" | "model") => void,
) {
  let stopped = false;
  let frame = 0;
  let app: Application | undefined;
  let resize: ResizeObserver | undefined;
  let observer: IntersectionObserver | undefined;
  const stop = () => {
    if (stopped) return;
    stopped = true;
    cancelAnimationFrame(frame);
    observer?.disconnect();
    resize?.disconnect();
    if (app) app.destroy(true, { children: true });
    element.replaceChildren();
  };
  function fail() {
    if (stopped) return;
    stop();
    setStatus("poster");
  }

  async function mount() {
    const application = renderer.createApplication();
    try {
      await application.init({
        backgroundAlpha: 0,
        antialias: true,
        width: 256,
        height: 256,
        preference: "webgl",
        autoStart: false,
      });
    } catch (error) {
      if (application.renderer) application.destroy(true, { children: true });
      throw error;
    }
    // A pending init owns no DOM. Its result belongs to this mount only.
    if (stopped) {
      application.destroy(true, { children: true });
      return;
    }
    app = application;
    application.ticker.stop();
    application.canvas.setAttribute("aria-hidden", "true");
    element.appendChild(application.canvas);
    const textures = new Map<string, Texture>();
    for (const [id, url] of urls) {
      const texture = await renderer.loadTexture(url);
      if (stopped) return;
      textures.set(id, texture);
    }
    const scene = renderer.createPoseMeshes(
      evaluate(model, parameterValues(model)).parts,
      textures,
    );
    application.stage.addChild(scene.container);
    const fit = () => {
      if (stopped) return;
      try {
        const width =
          camera === "avatar" ? 256 : Math.max(1, element.clientWidth);
        const height =
          camera === "avatar" ? 256 : Math.max(1, element.clientHeight);
        application.renderer.resize(width, height);
        const crop = viewCamera(model, camera, width, height);
        scene.container.scale.set(width / crop.width, height / crop.height);
        scene.container.position.set(
          (-crop.x * width) / crop.width,
          (-crop.y * height) / crop.height,
        );
      } catch {
        fail();
      }
    };
    fit();
    if (stopped) return;
    if (typeof ResizeObserver !== "undefined") {
      resize = new ResizeObserver(fit);
      resize.observe(element);
    }
    let visible = true;
    if (typeof IntersectionObserver !== "undefined") {
      observer = new IntersectionObserver(([entry]) => {
        visible = entry.isIntersecting;
      });
      observer.observe(element.parentElement ?? element);
    }
    let lastTick = performance.now(),
      lastRender = 0;
    let state = readState(),
      elapsed = 0;
    let from: Record<string, number> | null = null;
    let values: Record<string, number> | null = null;
    let ready = false;
    const tick = (now: number) => {
      if (stopped) return;
      const delta = Math.min(100, Math.max(0, now - lastTick));
      lastTick = now;
      frame = requestAnimationFrame(tick);
      if (document.hidden || !visible || now - lastRender < 1000 / 30) return;
      lastRender = now;
      try {
        const next = readState();
        if (next !== state) {
          state = next;
          from = values;
          elapsed = 0;
        }
        elapsed += delta;
        const pose = motionPose(
          model,
          boundPose(model, state),
          elapsed,
          performance.now(),
        );
        values = blendParameters(from, pose.values, elapsed / 180);
        scene.update(evaluate(model, values, pose.rotations).parts);
        application.render();
        if (!ready) {
          ready = true;
          setStatus("model");
        }
      } catch {
        fail();
      }
    };
    frame = requestAnimationFrame(tick);
  }
  void mount().catch(fail);
  return stop;
}
