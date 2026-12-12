import { createLoadingScene, workshopArtwork } from "@fpl/loading";
import { programAsset, brandMotionEnabled } from "@platform/programAsset";
import "@fpl/loading/styles.css";

export const LoadingScene = createLoadingScene({
  fallback: "double",
  getArtwork() {
    if (!brandMotionEnabled()) return;
    return workshopArtwork(programAsset("/brand/loading/"));
  },
});
