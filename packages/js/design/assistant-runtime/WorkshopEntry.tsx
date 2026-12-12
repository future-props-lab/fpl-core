/** @jsxRuntime automatic */
import type { ReactNode } from "react";
import { Sparkles } from "lucide-react";
import { NavigationProtection } from "@fpl/navigation";
import type { createAssistantPageLayout } from "./PageLayout";
import { OPEN_ASSISTANT } from "./events";

type Props<Session> = {
  layout: ReturnType<typeof createAssistantPageLayout<Session, unknown>>;
  session: Session;
  update: ReactNode;
  children: ReactNode;
};

/** The layout owns account changes. Both routes keep the workshop's save guards. */
export function WorkshopAssistant<Session>({
  layout,
  session,
  update,
  children,
}: Props<Session>) {
  const standalone = location.pathname.replace(/\/+$/, "") === "/amadeus";
  return (
    <layout.AmadeusPageProvider session={session} workspaceOnly={standalone}>
      <NavigationProtection>
        {update}
        {standalone ? <layout.AmadeusWorkspace session={session} /> : children}
      </NavigationProtection>
    </layout.AmadeusPageProvider>
  );
}

/** Opening the editor pane must not navigate away from an unsaved document. */
export function createAssistantButton(
  usePermission: (permission: "content.read") => boolean,
) {
  return function AmadeusButton({ className }: { className?: string }) {
    if (!usePermission("content.read")) return null;
    return (
      <button
        type="button"
        className={className}
        aria-label="打开 Amadeus 助手"
        onClick={() => window.dispatchEvent(new Event(OPEN_ASSISTANT))}
      >
        <Sparkles size={16} aria-hidden /> AI 助手
      </button>
    );
  };
}
