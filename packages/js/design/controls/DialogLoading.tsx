import { createContext, useContext, type ComponentType } from "react";

type InlineIndicator = ComponentType<{ label: string; variant: "inline" }>;

/** Applications supply their loading artwork without coupling controls to host assets. */
export const DialogLoadingContext = createContext<InlineIndicator | null>(null);

export function DialogLoading({ label }: { label: string }) {
  const Indicator = useContext(DialogLoadingContext);
  return Indicator ? (
    <Indicator variant="inline" label={label} />
  ) : (
    <span role="status" aria-busy="true">{label}</span>
  );
}
