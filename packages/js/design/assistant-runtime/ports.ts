import type {
  Context, ModelOption, NamedOption, Reference, SavedAction,
} from "@fpl/core-ui/assistant-model";

/** The consumer owns credentials, CSRF protection and the application base URL. */
export type AssistantTransport = {
  fetchApiJson: <T>(path: string, init?: RequestInit) => Promise<T>;
  requestApi: (path: string, init?: RequestInit) => Promise<Response>;
  apiError: (error: unknown) => {
    status: number;
    problem: { code?: string; current?: unknown };
  } | undefined;
};

type Mutation = { resource: string; projectId?: string; elementId?: string };
export type ConversationPorts = Pick<AssistantTransport, "fetchApiJson"> & {
  service: string;
  approvalTarget: (action: SavedAction) => Mutation | undefined;
  mergeReferences: (current: Reference[], incoming: Reference[]) => Reference[];
};

export type ConversationBridge = {
  amadeusContexts: () => Promise<Context[]>;
  onAmadeusContexts: (callback: (value: Context[]) => void) => () => void;
  onAmadeusReference: (callback: (value: Reference) => void) => () => void;
  onAmadeusPickFinished?: (callback: () => void) => () => void;
  publishAmadeusMutation: (value: Mutation) => Promise<void>;
};

/** Preserve the application's own agent DTO, including extra presentation fields. */
export type AgentSummary = {
  id: string;
  available: boolean;
  models?: ModelOption[];
  model_catalog: string;
  harness_options_model?: string | null;
  harness_efforts?: NamedOption[];
};
export type CapabilityPorts<Agent extends AgentSummary> =
  Pick<AssistantTransport, "fetchApiJson"> & {
    getAgents: (init: { signal: AbortSignal }) => Promise<{ items: Agent[] }>;
  };

export type AvatarState =
  "idle" | "listening" | "thinking" | "tool" | "success" | "error" | "paused";
