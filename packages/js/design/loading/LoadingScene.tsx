/** @jsxRuntime automatic */
import { useEffect, useRef, useState } from "react";
import { LoadingCharacter, type CharacterArt } from "./LoadingCharacter";
export type SceneProps = {
  variant?: "page" | "region" | "inline";
  active?: boolean;
  paused?: boolean;
};
export type LoadingArtwork = CharacterArt & {
  dial: string;
  props?: readonly { name: string; src: string }[];
};

/** The caller selects a local artwork directory, including its trailing slash. */
export function workshopArtwork(root: string): LoadingArtwork {
  return {
    dial: root + "loading-dial.svg",
    poster: root + "kurisu-run.png",
    webpPoster: root + "kurisu-run.webp",
    animation: root + "kurisu-run.webm",
    props: [
      "phonewave",
      "pocket-watch",
      "metal-upa",
      "divergence-meter",
      "flip-phone",
      "gel-banana",
      "dr-pepper",
      "time-machine",
    ].map((name) => ({ name, src: root + name + ".webp" })),
  };
}

/** Decorative only: callers own request state, task progress and announcements. */
function BrandedLoadingScene({
  art,
  onMissing,
  variant = "inline",
  active = true,
  paused = false,
}: SceneProps & { art: LoadingArtwork; onMissing: () => void }) {
  const root = useRef<HTMLSpanElement>(null);
  const [inView, setInView] = useState(
    () => typeof IntersectionObserver === "undefined",
  );
  const [hidden, setHidden] = useState(() => document.hidden);
  useEffect(() => {
    const changed = () => setHidden(document.hidden);
    document.addEventListener("visibilitychange", changed);
    return () => document.removeEventListener("visibilitychange", changed);
  }, []);
  useEffect(() => {
    if (!root.current || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(
      ([entry]) => setInView(entry.isIntersecting),
      { rootMargin: "64px" },
    );
    observer.observe(root.current);
    return () => observer.disconnect();
  }, []);
  const props = variant === "inline" ? [] : (art.props ?? []);
  return (
    <span
      ref={root}
      className={`fpl-loading-scene fpl-loading-scene--${variant}`}
      aria-hidden="true"
      data-paused={!active || paused || hidden || !inView}
    >
      {variant !== "inline" ? (
        <>
          <span className="fpl-loading-halo" />
          <span className="fpl-loading-radar" />
        </>
      ) : null}
      <svg className="fpl-loading-dial" viewBox="0 0 320 320" fill="none">
        <use
          className="fpl-dial-base"
          href={`${art.dial}#${variant === "inline" ? "compact" : "base"}`}
        />
        <g className="fpl-dial-sweep">
          <use href={`${art.dial}#sweep`} />
        </g>
        {variant !== "inline" ? (
          <>
            <g className="fpl-dial-tracers">
              <use href={`${art.dial}#tracers`} />
            </g>
            <g className="fpl-dial-comet">
              <use href={`${art.dial}#comet`} />
            </g>
            <g className="fpl-dial-energy">
              <use href={`${art.dial}#energy`} />
            </g>
            <g className="fpl-dial-particles">
              <use href={`${art.dial}#particles`} />
            </g>
            <use className="fpl-dial-scan" href={`${art.dial}#scan`} />
            <use className="fpl-dial-speed" href={`${art.dial}#speed`} />
          </>
        ) : null}
      </svg>
      <span className="fpl-scene-runner">
        <LoadingCharacter
          art={art}
          onMissing={onMissing}
          active={active}
          paused={paused || !inView}
        />
      </span>
      {props.map(({ name, src }) => (
        <span className={`fpl-scene-prop fpl-scene-prop--${name}`} key={name}>
          <img
            src={src}
            onError={(event) => {
              event.currentTarget.style.visibility = "hidden";
            }}
            alt=""
            width={256}
            height={256}
            decoding="async"
          />
        </span>
      ))}
    </span>
  );
}

export function createLoadingScene({
  getArtwork,
  fallback = "ring",
}: {
  getArtwork?: () => LoadingArtwork | undefined;
  fallback?: "ring" | "double";
} = {}) {
  return function LoadingScene(props: SceneProps) {
    const art = getArtwork?.();
    const [missing, setMissing] = useState<string>();
    if (art && missing !== art.poster)
      return (
        <BrandedLoadingScene
          {...props}
          art={art}
          key={art.poster}
          onMissing={() => setMissing(art.poster)}
        />
      );
    return (
      <span
        className={`fpl-loading-scene fpl-loading-scene--${props.variant ?? "inline"}`}
        aria-hidden="true"
      >
        {fallback === "double" ? (
          <svg viewBox="0 0 100 100" width="100%" height="100%">
            <circle
              cx="50"
              cy="50"
              r="32"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              opacity=".2"
            />
            <circle
              cx="50"
              cy="50"
              r="18"
              fill="none"
              stroke="currentColor"
              strokeWidth="3"
              strokeDasharray="60 54"
            />
          </svg>
        ) : (
          <svg viewBox="0 0 40 40" width="40" height="40">
            <circle
              cx="20"
              cy="20"
              r="15"
              fill="none"
              stroke="currentColor"
              strokeWidth="3"
              strokeDasharray="70 30"
            />
          </svg>
        )}
      </span>
    );
  };
}
