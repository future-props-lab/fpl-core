export function applicationBuild(options: {
  application: string;
}): import("vite").Plugin;
export function applicationBuildFingerprint(
  bundle: Record<
    string,
    | { type: "chunk"; code: string }
    | { type: "asset"; source: string | Uint8Array }
  >,
): string;

export function coreUISource(options: { root: string }): import("vite").Plugin;
