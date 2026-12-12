export function applicationBuild(options: {application: string}): import("vite").Plugin;
export function applicationBuildFingerprint(bundle: Record<string, {type: "chunk";code:string} | {type:"asset";source:string|Uint8Array}>): string;
export const designSources: Readonly<Record<"@fpl/file-picker" | "@fpl/editor-session", string>>;
