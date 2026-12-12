/** @jsxRuntime automatic */
import { useEffect, useMemo, useState } from "react";
import {
  AssistantWindow,
  type AssistantWindowProps,
} from "@fpl/core-ui/assistant-ui";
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

export function createBundledAppearance(url: string, name: string) {
  const appearance = { url, name, notice: "" };
  return function useAppearance(session: { me: { user: { id: string } } }) {
    const owner = session.me.user.id;
    useEffect(() => {
      try {
        localStorage.removeItem(`amadeus-appearance:${owner}:${owner}`);
      } catch {
        // A restricted storage area must not prevent opening the assistant.
      }
    }, [owner]);
    return appearance;
  };
}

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
  /** Return an action only when this session has a supported directory operation. */
  folderFor?: (session: Session) => AssistantWindowProps["openFolder"];
  useController: (
    owner: string,
    initialConversation: string | undefined,
    standalone: boolean,
  ) => AssistantWindowProps["controller"];
};

/** Bind at the lazy window boundary. Changing accounts replaces the entire controller. */
export function createWorkshopWindow<Session>({
  ownerOf,
  canWrite,
  useAppearance,
  folderFor,
  useController,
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
    const openFolder = useMemo(() => {
      const open = folderFor?.(session);
      // A new session invalidates pending feedback even for the same host function.
      return open && ((id: string) => open(id));
    }, [session]);
    return (
      <AssistantWindow
        {...view}
        owner={owner}
        writable={canWrite(session)}
        appearance={appearance}
        controller={controller}
        openFolder={openFolder}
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
