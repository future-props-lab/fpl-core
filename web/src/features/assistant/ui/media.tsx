import { useVisibleBlobUrl } from "@fpl/transfer/react";
import { createContext, useContext, type ReactNode } from "react";
/** The application owns authentication and transport; the UI owns only disposable object URLs. */
export type AssistantMediaPort = {
  readBlob: (path: string, options: { signal: AbortSignal }) => Promise<Blob>;
};
const Media = createContext<AssistantMediaPort | null>(null);
export function AssistantMediaProvider({
  port,
  children,
}: {
  port: AssistantMediaPort;
  children: ReactNode;
}) {
  return <Media.Provider value={port}>{children}</Media.Provider>;
}

export function useVisibleApiBlobUrl(
  path: string | null,
  {
    active = false,
    fallbackMimeType,
  }: { active?: boolean; fallbackMimeType?: string } = {},
) {
  const port = useContext(Media);
  const { ref, visible, url, error } = useVisibleBlobUrl(port, path, {
    active,
    fallbackMimeType,
  });
  if (path && (active || visible) && !port) {
    throw new Error(
      "AssistantMediaProvider is required for authenticated media",
    );
  }
  return { ref, visible, url, error };
}
