import { useMemo, type ReactNode } from "react";
import { coreProduct } from "./embedded";
import { requestApi } from "./api/client";
import {
  createEditorSessionPort,
  EditorSessionProvider,
  editorSessionScope,
} from "../shared/lifecycle";

/** The public-settings HTML entry is an independent window, with its own lease. */
export function CoreWindowSession({
  owner,
  children,
}: {
  owner: string;
  children: ReactNode;
}) {
  const application = coreProduct()?.application;
  const port = useMemo(
    () =>
      application
        ? createEditorSessionPort({ application, request: requestApi })
        : null,
    [application],
  );
  if (!application || !port) return children;
  return (
    <EditorSessionProvider
      application={application}
      scope={editorSessionScope(application, owner)}
      port={port}
    >
      {children}
    </EditorSessionProvider>
  );
}
