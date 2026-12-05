import type {
  ComponentProps,
  ComponentType,
  Dispatch,
  RefObject,
  SetStateAction,
} from "react";
import type {
  Capability,
  Context,
  Conversation,
  Detail,
  FilePreview,
  Reference,
  Run,
  RunDetail,
  WorkFile,
  ElementTarget,
} from "../model/protocol";
import type { AssistantMediaPort } from "./media";
import type { ComposerActionControls } from "./ComposerActions";
import type { ComposerModelControls } from "./ComposerModels";
import type { ActivityFeed } from "./ActivityFeed";
import type { useMessageActions } from "./useMessageActions";
import type { ActionExecutionState } from "../application/approval";
export type AssistantAvatarState =
  "idle" | "listening" | "thinking" | "tool" | "success" | "error" | "paused";
export type AssistantProjectReference = {
  resource: ElementTarget["project_resource"];
  id: string;
  title: string;
};
type Feed = ComponentProps<typeof ActivityFeed>;
type MessageCommands = Parameters<typeof useMessageActions>[0];
type SetValue<T> = Dispatch<SetStateAction<T>>;
/** UI reads and commands only. No store, transport, account object or editor implementation. */
export type AssistantWindowController = Omit<
  ComposerActionControls,
  "detail" | "activeRun" | "references"
> &
  Omit<ComposerModelControls, "detail"> & {
    detail: Detail | null;
    activeRun: Run | null;
    runs: RunDetail[];
    saving: boolean;
    setMode: (mode: "agent" | "plan") => void;
    references: Reference[];
    setReferences: SetValue<Reference[]>;
    setDraft: SetValue<string>;
    bridge: {
      selectedAmadeusElements: () => Reference[];
      locateAmadeusReference: (
        ref: Reference,
      ) => Promise<"found" | "wrong-project" | "missing" | "failed">;
      hideAmadeus: () => Promise<void>;
      setAmadeusPickMode: (
        enabled: boolean,
        index?: number,
      ) => Promise<boolean>;
    };
    historyOpen: boolean;
    setHistoryOpen: SetValue<boolean>;
    search: string;
    setSearch: SetValue<string>;
    error: string;
    capabilitiesOpen: boolean;
    setCapabilitiesOpen: SetValue<boolean>;
    toolApis: Capability[];
    mcpServers: Capability[];
    skills: Capability[];
    loaded: string[];
    setLoaded: SetValue<string[]>;
    renameItem: Conversation | null;
    setRenameItem: SetValue<Conversation | null>;
    renameTitle: string;
    setRenameTitle: SetValue<string>;
    deleteItem: Conversation | null;
    setDeleteItem: SetValue<Conversation | null>;
    filesOpen: boolean;
    setFilesOpen: SetValue<boolean>;
    workFiles: WorkFile[];
    filePreview: FilePreview | null;
    closeFilePreview: () => void;
    scriptAvailable: boolean;
    registeredOperations: number;
    previewReference: Reference | null;
    setPreviewReference: SetValue<Reference | null>;
    avatarState: AssistantAvatarState;
    fileInputRef: RefObject<HTMLInputElement | null>;
    showAvatarState: (state: AssistantAvatarState, resetAfter?: number) => void;
    open: (id: string) => Promise<unknown>;
    openCapabilities: () => Promise<unknown>;
    decideApproval: Feed["onApproval"];
    actionExecution?: ActionExecutionState | null;
    cancelApproval?: (actionId: string) => Promise<void>;
    reviseApproval: NonNullable<Feed["onReviseApproval"]>;
    reviseArtifact: NonNullable<Feed["onReviseArtifact"]>;
    answerQuestion: Feed["onAnswer"];
    continueRun: Feed["onContinue"];
    rename: (item: Conversation, title: string) => Promise<void>;
    remove: (item: Conversation) => Promise<void>;
    importAttachments: (files: File[]) => Promise<void>;
    showFiles: () => Promise<unknown>;
    previewFile: (item: WorkFile) => Promise<unknown>;
    downloadFile: (item: WorkFile) => Promise<unknown>;
    startFromHistory: () => Promise<unknown>;
    scopedContexts: Context[];
    groups: {
      id: string;
      name: string;
      workshop?: { name: string; brandImage: string };
      items: Conversation[];
    }[];
    projects: AssistantProjectReference[];
    setProjects: (items: AssistantProjectReference[]) => void;
    pinMessage: MessageCommands["onPin"];
    forkMessage: (
      conversationId: string,
      messageId: string,
      requestId: string,
    ) => Promise<string | undefined>;
  };
export type AssistantWindowProps = {
  owner: string;
  writable: boolean;
  localBrowser: boolean;
  appearance: { url: string; name: string; notice: string };
  controller: AssistantWindowController;
  media: AssistantMediaPort;
  Avatar: ComponentType<{
    state: AssistantAvatarState;
    sourceUrl?: string;
    camera?: "avatar" | "stage";
  }>;
  ProjectPicker: ComponentType<{
    owner: string;
    selected: AssistantProjectReference[];
    onChange: (projects: AssistantProjectReference[]) => void;
    disabled: boolean;
  }>;
  workshopImage: (brand: string) => string | undefined;
  openFolder: (conversationId: string) => Promise<unknown>;
  standalone?: boolean;
  splitLayout?: { active: boolean; toggle: () => void };
};
