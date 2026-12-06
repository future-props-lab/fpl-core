/** Stable read projections for shared transcript logic; no editor or transport ownership. */
export type ElementTarget = {
  element_id: string;
  element_kind: "node" | "clip" | "slide" | "slide_element" | "note" | "story_block" | "layer" | "segment" | "entity" | "material";
  parent_id?: string | null;
  project_id: string;
  project_resource: "visual" | "video" | "presentation" | "thought" | "galgame" | "motion_compositor" | "annotation" | "director" | "interview";
  unsaved: boolean;
};

export type Conversation = {
  observation_only?: boolean;
  executor_kind?: string;
  agent_id?: string | null;
  id: string;
  title: string;
  model_id: string | null;
  revision: number;
  created_at: string;
  updated_at: string;
  projects?: { resource: string; id: string; title: string }[];
  latest_run_status?: string | null;
};

export type Reference = {
  id: string;
  windowId?: number;
  window_id?: number;
  application: string;
  name: string;
  value: string;
  source: string;
  thumbnail?: string;
  target?: ElementTarget | null;
};

export type ChatMessage = {
  id: string;
  role: string;
  content: string;
  references: Reference[];
  created_at: string;
  run_id?: string | null;
  status?: string;
  pinned?: boolean;
};

export type SavedAction = {
  id: string;
  tool_name: string;
  status: string;
  arguments: Record<string, unknown>;
  result?: Record<string, unknown>;
  run_id?: string | null;
  arguments_sha256: string;
  created_at: string;
  updated_at: string;
};

export type SavedQuestion = {
  id: string;
  run_id: string;
  tool_call_id: string;
  prompt: string;
  options: string[];
  allow_text: boolean;
  status: string;
  answer: { answer: string; note: string } | null;
  created_at: string;
  updated_at: string;
};

export type Detail = {
  conversation: Conversation;
  messages: ChatMessage[];
  actions: SavedAction[];
  questions?: SavedQuestion[];
};

export type Context = {
  windowId: number;
  application?: string;
  title?: string;
  projectId?: string;
  projectResource?: string;
  selection?: { name: string; value: string };
  unsaved?: boolean;
  focused: boolean;
  path?: string;
  userId?: string;
  accountId?: string;
};

export type NamedOption = { id: string; label: string };

export type ModelOption = {
  variants?: NamedOption[];
  fast_available?: boolean;
  id: string;
  label: string;
  reasoning_efforts?: string[];
};
export type FilePreview = {
  conversationId: string;
  name: string;
  text: string;
  imageUrl?: string;
};

export type WorkFile = {
  kind: string;
  name: string;
  bytes: number;
  sha256: string;
};

export type Capability = {
  id: string;
  name: string;
  description: string;
  tags?: string[];
  enabled: boolean;
  status: string;
  revision: number;
  parameters_schema?: Record<string, unknown>;
  default_version?: string;
  latest_version?: string;
  sensitive_result?: boolean;
  status_message?: string;
};

export type Approval = {
  id: string;
  tool_name: string;
  arguments: Record<string, unknown>;
  arguments_sha256: string;
  conversationId: string;
  runId: string;
  status: string;
};

export type WorkerEvent = {
  type:
    | "rpc"
    | "delta"
    | "message"
    | "tool"
    | "subagent"
    | "done"
    | "error"
    | "stopped";
  id?: number | string;
  method?: string;
  payload?: unknown;
  text?: string;
  name?: string;
  status?: string;
  message?: string;
  result?: unknown;
  arguments?: Record<string, unknown>;
};

export type TokenUsage = Partial<
  Record<
    | "input_tokens"
    | "output_tokens"
    | "cached_input_tokens"
    | "cache_write_tokens"
    | "reasoning_tokens"
    | "total_tokens"
    | "context_used"
    | "context_limit",
    number | null
  >
>;

export type Run = {
  codex_image_generation?: boolean;
  model_variant?: string | null;
  harness_effort?: string | null;
  service_tier?: "fast" | null;
  usage?: TokenUsage | null;
  agent_id?: string | null;
  agent_model?: string;
  reasoning_effort?: string | null;
  id: string;
  conversation_id: string;
  model_id: string;
  mode?: "agent" | "plan";
  source_run_id?: string | null;
  status: string;
  partial_text: string;
  created_at?: string;
  updated_at?: string;
  finished_at?: string | null;
  context?: Context[];
  error_message?: string | null;
};

export type RunInstruction = {
  request_id: string;
  message_id: string;
  text: string;
  references: Reference[];
  status: "pending" | "sending" | "accepted" | "rejected" | "unknown";
  sequence: number;
  created_at: string;
};

export type RunDetail = {
  instructions?: RunInstruction[];
  can_receive?: boolean;
  run: Run;
  events: Array<{
    sequence: number;
    kind: string;
    payload: Record<string, unknown>;
    created_at?: string;
  }>;
};

export type GeneratedImage = {
  bytes:number; height:number; kind:"outputs";
  mime_type:"image/png"|"image/jpeg"|"image/webp";
  name:string; sha256:string; width:number;
};

export type ImageGeneration = {
  item_id: string;
  status: "started" | "completed" | "failed" | "interrupted";
  image?: GeneratedImage;
  message?: string;
};
