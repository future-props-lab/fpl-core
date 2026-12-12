/** @jsxRuntime automatic */
import { useState } from "react";
import {
  AssistantWindow,
  type AssistantWindowProps,
} from "@fpl/core-ui/assistant-ui";
import type { AssistantTransport } from "./ports";
import "@fpl/core-ui/assistant-styles/window.css";
import "@fpl/core-ui/assistant-styles/window-theme.css";
import "@fpl/core-ui/assistant-styles/context-panel.css";
import "@fpl/core-ui/assistant-styles/side-rail.css";
import "@fpl/core-ui/assistant-styles/activity-feed.css";
import "@fpl/core-ui/assistant-styles/conversation-layout.css";
import "@fpl/core-ui/assistant-styles/capability-dialog.css";
import "@fpl/core-ui/assistant-styles/transcript.css";
import "@fpl/core-ui/assistant-styles/message-controls.css";
import "@fpl/core-ui/assistant-styles/composer.css";

type WindowProps<Session> = Pick<
  AssistantWindowProps,
  "standalone" | "splitLayout"
> & {
  session: Session;
};
type WindowPorts<Session> = Pick<
  AssistantWindowProps,
  "Avatar" | "ProjectPicker" | "workshopImage" | "media"
> & {
  ownerOf: (session: Session) => string;
  canWrite: (session: Session) => boolean;
  useAppearance: (session: Session) => AssistantWindowProps["appearance"];
  useRuntimeAccess: () => boolean;
  useController: (
    owner: string,
    initialConversation: string | undefined,
    standalone: boolean,
  ) => AssistantWindowProps["controller"];
  fetchApiJson: AssistantTransport["fetchApiJson"];
};

/** Bind at the lazy window boundary. Changing accounts replaces the entire controller. */
export function createWorkshopWindow<Session>({
  ownerOf,
  canWrite,
  useAppearance,
  useRuntimeAccess,
  useController,
  fetchApiJson,
  ...view
}: WindowPorts<Session>) {
  function AccountWindow({
    owner,
    session,
    standalone = false,
    splitLayout,
  }: WindowProps<Session> & { owner: string }) {
    const [initialConversation] = useState(() =>
      standalone
        ? new URLSearchParams(location.search).get("conversation") || undefined
        : undefined,
    );
    const controller = useController(owner, initialConversation, standalone);
    const appearance = useAppearance(session);
    const localBrowser = useRuntimeAccess();
    return (
      <AssistantWindow
        {...view}
        owner={owner}
        writable={canWrite(session)}
        localBrowser={localBrowser}
        appearance={appearance}
        controller={controller}
        openFolder={(id) =>
          fetchApiJson(
            `/v1/amadeus/conversations/${encodeURIComponent(id)}/files/open-folder`,
            { method: "POST" },
          )
        }
        standalone={standalone}
        splitLayout={splitLayout}
      />
    );
  }
  return function WorkshopWindow(props: WindowProps<Session>) {
    const owner = ownerOf(props.session);
    return <AccountWindow key={owner} owner={owner} {...props} />;
  };
}
