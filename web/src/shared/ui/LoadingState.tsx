import { createLoadingState } from "@fpl/loading";
import { formatFileSize } from "@shared/lib/fileSize";
import { LoadingScene } from "./LoadingScene";

export { ProgressBar } from "@fpl/loading";
export const LoadingState = createLoadingState({ LoadingScene, formatFileSize });
