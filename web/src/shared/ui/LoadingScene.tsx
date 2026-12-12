import { createLoadingScene } from "@fpl/loading";
import { programAsset, brandMotionEnabled } from "@platform/programAsset";
import "@fpl/loading/styles.css";

const PROPS = [
  "phonewave",
  "pocket-watch",
  "metal-upa",
  "divergence-meter",
  "flip-phone",
  "gel-banana",
  "dr-pepper",
  "time-machine",
];

export const LoadingScene = createLoadingScene({
  fallback: "double",
  getArtwork() {
    if (!brandMotionEnabled()) return;
    const root = programAsset("/brand/loading/");
    return {
      dial: `${root}loading-dial.svg`,
      poster: `${root}kurisu-run.png`,
      webpPoster: `${root}kurisu-run.webp`,
      animation: `${root}kurisu-run.webm`,
      props: PROPS.map((name) => ({ name, src: `${root}${name}.webp` })),
    };
  },
});
