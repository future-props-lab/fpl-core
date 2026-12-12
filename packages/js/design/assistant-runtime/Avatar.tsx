/** @jsxRuntime automatic */
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentType,
} from "react";
import {
  AssistantAvatarPlaceholder,
  type AssistantAvatarState as AvatarState,
} from "@fpl/core-ui/assistant-ui";
import {
  startAvatarScene,
  stillFrame,
  type AvatarRenderer,
} from "./avatarScene";
import {
  createAvatarLoader,
  type AvatarModel,
  type ReadAvatarPackage,
} from "./avatarModel";

const labels: Record<AvatarState, string> = {
  idle: "待命",
  listening: "聆听中",
  thinking: "思考中",
  tool: "执行中",
  success: "已完成",
  error: "需要关注",
  paused: "已暂停",
};

type Camera = "avatar" | "stage";
type Poster = ComponentType<{
  src: string;
  alt: string;
  className: string;
  onError: () => void;
}>;

const preference = "(prefers-reduced-motion: reduce)";
function useReducedMotion() {
  const [reduced, setReduced] = useState(
    () => window.matchMedia(preference).matches,
  );
  useEffect(() => {
    const media = window.matchMedia(preference);
    const update = () => setReduced(media.matches);
    media.addEventListener("change", update);
    update();
    return () => media.removeEventListener("change", update);
  }, []);
  return reduced;
}

/** Bind once at module scope. The host owns asset resolution and renderer selection. */
export function createAssistantAvatar({
  packageUrl,
  poster,
  stagePoster,
  Image,
  readPackage,
  renderer,
}: {
  packageUrl: string;
  poster: string;
  stagePoster: string;
  Image: Poster;
  readPackage: ReadAvatarPackage;
  renderer: AvatarRenderer;
}) {
  const load = createAvatarLoader(readPackage);
  function Portrait({
    state,
    camera,
    sourceUrl,
    reduced,
  }: {
    state: AvatarState;
    camera: Camera;
    sourceUrl: string;
    reduced: boolean;
  }) {
    const host = useRef<HTMLSpanElement>(null);
    const active = useRef(state);
    const [status, setStatus] = useState<"loading" | "model" | "poster">(
      reduced ? "poster" : "loading",
    );
    const [model, setModel] = useState<AvatarModel>();
    const [still, setStill] = useState<{ state: AvatarState; url: string }>();
    const [broken, setBroken] = useState<string>();
    const bundled = camera === "avatar" && sourceUrl === packageUrl;
    const defaultPoster = camera === "avatar" ? poster : stagePoster;
    const needsModel = !(reduced && bundled && state === "idle");
    useLayoutEffect(() => {
      active.current = state;
    }, [state]);

    useEffect(() => {
      if (!needsModel) return;
      const request = new AbortController();
      load(sourceUrl, request.signal)
        .then((asset) => {
          if (!request.signal.aborted) setModel(asset);
        })
        .catch(() => {
          if (!request.signal.aborted) setStatus("poster");
        });
      return () => request.abort();
    }, [sourceUrl, needsModel]);

    useEffect(() => {
      if (!model || reduced || !host.current) return;
      return startAvatarScene(
        renderer,
        model,
        host.current,
        camera,
        () => active.current,
        setStatus,
      );
    }, [model, camera, reduced]);

    const visible = status === "model";
    useEffect(() => {
      if (!model || visible || (bundled && state === "idle")) return;
      const request = new AbortController();
      stillFrame(renderer, model, state, camera, request.signal)
        .then((url) => {
          if (!request.signal.aborted) setStill({ state, url });
        })
        .catch(() => {
          /* The host poster remains available. */
        });
      return () => request.abort();
    }, [model, state, camera, bundled, visible]);

    const source = still?.state === state ? still.url : defaultPoster;
    return (
      <span
        className={`amadeus-avatar${visible ? " amadeus-avatar-ready" : ""}`}
        role="img"
        aria-label={`Amadeus：${labels[state]}`}
        data-avatar-state={state}
        data-avatar-camera={camera}
        data-avatar-renderer={
          !visible && broken === source ? "placeholder" : status
        }
      >
        {broken === source ? (
          <AssistantAvatarPlaceholder />
        ) : (
          <Image
            key={source}
            src={source}
            alt=""
            className="amadeus-avatar-poster"
            onError={() => setBroken(source)}
          />
        )}
        <span ref={host} className="amadeus-avatar-canvas" aria-hidden="true" />
      </span>
    );
  }

  return function AssistantAvatar({
    state,
    camera = "avatar",
    sourceUrl = packageUrl,
  }: {
    state: AvatarState;
    camera?: Camera;
    sourceUrl?: string;
  }) {
    const reduced = useReducedMotion();
    // Resource changes discard stale frames and error state. A pose change keeps the scene alive.
    return (
      <Portrait
        key={`${camera}:${reduced}:${sourceUrl}`}
        state={state}
        camera={camera}
        sourceUrl={sourceUrl}
        reduced={reduced}
      />
    );
  };
}
