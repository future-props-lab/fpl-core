import { Bot } from "lucide-react";
/** Offline/default builds may omit the optional character pack. */
export function AssistantAvatarPlaceholder() {
  return (
    <Bot
      className="amadeus-avatar-poster amadeus-avatar-placeholder"
      aria-hidden
    />
  );
}
