import { createContext, useContext } from "react";
import type { Reference } from "@fpl/core-ui/assistant-model";
import { createPageBridge, type AmadeusPageBridge } from "./pageBridge";
export { createProjectSelection } from "./projectSelection";

/** Bind the workshop's editor types once. Every mounted account gets its own bridge. */
export function createAssistantPageContext<
  Item,
  Source extends { selected: () => readonly Item[] },
>(elementReference: (source: Source, item: Item) => Reference) {
  const AmadeusPageContext = createContext<AmadeusPageBridge<Source> | null>(
    null,
  );
  function useAmadeusBridge() {
    const bridge = useContext(AmadeusPageContext);
    if (!bridge) throw new Error("Amadeus must be inside its page provider");
    return bridge;
  }
  return {
    AmadeusPageContext,
    useAmadeusBridge,
    createPageBridge: (owner: string, close: () => void) =>
      createPageBridge(owner, close, elementReference),
  };
}
