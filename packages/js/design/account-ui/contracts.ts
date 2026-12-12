import type { ComponentType, ReactNode } from "react";

/** View data only. Authentication and refreshing the session stay in the host. */
export interface AccountSessionContext {
  me: {
    user: {
      id: string;
      username: string;
      display_name: string;
      revision: number;
      email: string | null;
      avatar_url: string | null;
    };
  };
  refresh(): Promise<void>;
  logout(): Promise<void>;
}

export interface AccountSession {
  id: string;
  is_current: boolean;
  user_agent: string;
  client_ip: string;
  last_seen_at: string;
}

export interface SecurityEvent {
  id: string;
  event_type: string;
  outcome: string;
  client_ip: string;
  created_at: string;
}

export interface ApiKey {
  id: string;
  name: string;
  revision: number;
  key_prefix: string;
  created_at: string;
  revoked_at: string | null;
  expires_at: string;
  scopes: string[];
  secret_available: boolean;
}

export interface AccountCommands {
  listAccountSessions(): Promise<{ items: AccountSession[] }>;
  listSecurityEvents(): Promise<{ items: SecurityEvent[] }>;
  listApiKeys(): Promise<ApiKey[]>;
  createApiKey(name: string, scopes: ("studio:read" | "studio:write")[], days: number): Promise<{ secret: string }>;
  revealApiKeySecret(id: string, signal: AbortSignal): Promise<{ secret: string }>;
  reauthenticate(password: string, signal: AbortSignal): Promise<unknown>;
  deleteApiKey(key: ApiKey): Promise<unknown>;
  renewApiKey(key: ApiKey, days: number): Promise<unknown>;
  revokeApiKey(key: ApiKey): Promise<unknown>;
  deleteAccountSession(id: string): Promise<unknown>;
  revokeOtherSessions(): Promise<unknown>;
  updateProfile(displayName: string, email: string | null, revision: number): Promise<unknown>;
  deleteAvatar(revision: number): Promise<unknown>;
  changePassword(current: string, next: string): Promise<unknown>;
}

export interface AccountPanelProps {
  session: AccountSessionContext;
  commands: AccountCommands;
  canWrite: boolean;
  hiddenEntries?: boolean;
  ResponsiveImage: ComponentType<{ src?: string; alt: string }>;
  LoadingState: ComponentType<{ variant: "inline"; label: string }>;
  putAvatar(file: File, revision: number): Promise<unknown>;
  transferFeedback?: ReactNode;
}
