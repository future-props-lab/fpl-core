/** @jsxRuntime automatic */
import { useEffect, useRef, useState } from "react";

export type CharacterArt = {
  poster: string;
  webpPoster?: string;
  animation?: string;
};

type PosterProps = { art: CharacterArt; onMissing: () => void };
const MOTION_PREFERENCE = "(prefers-reduced-motion: reduce)";

function CharacterPoster({ art, onMissing }: PosterProps) {
  const [fallback, setFallback] = useState(false);
  const webp = fallback ? undefined : art.webpPoster;
  return (
    <picture>
      {webp && <source srcSet={webp} type="image/webp" />}
      <img
        src={art.poster}
        onError={() => (webp ? setFallback(true) : onMissing())}
        alt=""
        width={150}
        height={192}
      />
    </picture>
  );
}

function AnimatedCharacter({
  art,
  onMissing,
  onFailure,
  paused,
}: PosterProps & {
  onFailure: (failed: boolean) => void;
  paused: boolean;
}) {
  const videoRef = useRef<HTMLVideoElement>(null);
  const [playing, setPlaying] = useState(false);

  useEffect(() => {
    const video = videoRef.current;
    if (!video) return;
    video.defaultMuted = true;
    let current = true;
    const sync = () => {
      if (document.hidden || paused) {
        if (!video.paused) video.pause();
      } else {
        void video.play().catch((error: unknown) => {
          const interrupted =
            error instanceof DOMException && error.name === "AbortError";
          if (current && !document.hidden && !paused && !interrupted)
            onFailure(true);
        });
      }
    };
    sync();
    document.addEventListener("visibilitychange", sync);
    return () => {
      current = false;
      document.removeEventListener("visibilitychange", sync);
      if (!video.paused) video.pause();
    };
  }, [onFailure, paused]);

  return (
    <span
      className="fpl-loading-character"
      aria-hidden="true"
      data-playing={playing}
    >
      <CharacterPoster art={art} onMissing={onMissing} />
      <video
        ref={videoRef}
        src={art.animation}
        poster={art.webpPoster ?? art.poster}
        width={150}
        height={192}
        muted
        autoPlay={!paused}
        loop
        playsInline
        preload="auto"
        onPlaying={() => setPlaying(true)}
        onWaiting={() => setPlaying(false)}
        onError={() => onFailure(true)}
      />
    </span>
  );
}

/** Decorative loading art; request and task state remain with the caller. */
export function LoadingCharacter({
  art,
  onMissing,
  active,
  paused = false,
}: PosterProps & {
  active: boolean;
  paused?: boolean;
}) {
  const [reduced, setReduced] = useState(
    () => window.matchMedia(MOTION_PREFERENCE).matches,
  );
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    const preference = window.matchMedia(MOTION_PREFERENCE);
    const changed = () => setReduced(preference.matches);
    preference.addEventListener("change", changed);
    return () => preference.removeEventListener("change", changed);
  }, []);

  return active && art.animation && !reduced && !failed ? (
    <AnimatedCharacter
      art={art}
      onMissing={onMissing}
      onFailure={setFailed}
      paused={paused}
    />
  ) : (
    <span className="fpl-loading-character" aria-hidden="true">
      <CharacterPoster art={art} onMissing={onMissing} />
    </span>
  );
}
