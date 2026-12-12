import type { AccountPaths, AccountSchemas, AccountPorts } from "./ports.ts";
export type { AccountSchemas, AccountPorts } from "./ports.ts";

export function createAccountApi<
  Paths extends AccountPaths<S>,
  S extends AccountSchemas,
  Progress,
>({ api, unwrap, createUploadTransfer }: AccountPorts<Paths, S, Progress>) {
  type ApiKey = S["ApiKeyOut"];
  type ManagedAccount = S["AccountOut"];
  const requestCurrentSession = () => api.GET("/v1/auth/me");
  const getMe = async () => unwrap(await requestCurrentSession());

  const login = async (username: string, password: string) =>
    unwrap(await api.POST("/v1/auth/login", { body: { username, password } }));

  const logout = async () => unwrap(await api.POST("/v1/auth/logout"));

  const changePassword = async (currentPassword: string, newPassword: string) =>
    unwrap(
      await api.POST("/v1/auth/change-password", {
        body: {
          current_password: currentPassword,
          new_password: newPassword,
        },
      }),
    );

  const reauthenticate = async (password: string, signal?: AbortSignal) =>
    unwrap(await api.POST("/v1/auth/reauth", { body: { password }, signal }));

  const updateProfile = async (
    displayName: string,
    email: string | null,
    expectedRevision: number,
  ) =>
    unwrap(
      await api.PATCH("/v1/account/profile", {
        body: {
          display_name: displayName,
          email,
          expected_revision: expectedRevision,
        },
      }),
    );

  const putAvatar = async (
    file: File,
    expectedRevision: number,
    transfer: { onProgress?: Progress } = {},
  ) => {
    const uploadTransfer = createUploadTransfer(transfer.onProgress);
    return unwrap(
      await api.PUT("/v1/account/profile/avatar", {
        fetch: uploadTransfer.fetch,
        body: {
          // OpenAPI models binary as a string. The serializer sends the original File.
          file: file as unknown as string,
          expected_revision: expectedRevision,
        },
        bodySerializer() {
          const form = new FormData();
          form.set("file", file);
          form.set("expected_revision", String(expectedRevision));
          return uploadTransfer.capture(form);
        },
      }),
    );
  };

  const deleteAvatar = async (expectedRevision: number) =>
    unwrap(
      await api.DELETE("/v1/account/profile/avatar", {
        body: { expected_revision: expectedRevision },
      }),
    );

  const listAccountSessions = async () =>
    unwrap(await api.GET("/v1/account/sessions"));

  const deleteAccountSession = async (sessionId: string) =>
    unwrap(
      await api.DELETE("/v1/account/sessions/{session_id}", {
        params: { path: { session_id: sessionId } },
      }),
    );

  const revokeOtherSessions = async () =>
    unwrap(await api.POST("/v1/account/sessions/revoke-others"));

  const listApiKeys = async () => unwrap(await api.GET("/v1/account/api-keys"));

  const createApiKey = async (
    name: string,
    scopes: ("studio:read" | "studio:write")[],
    expiresInDays: number,
  ) =>
    unwrap(
      await api.POST("/v1/account/api-keys", {
        body: { name, scopes, expires_in_days: expiresInDays },
      }),
    );

  const revokeApiKey = async (key: ApiKey) =>
    unwrap(
      await api.POST("/v1/account/api-keys/{key_id}/revoke", {
        params: { path: { key_id: key.id } },
        body: { expected_revision: key.revision },
      }),
    );

  const revealApiKeySecret = async (keyId: string, signal: AbortSignal) =>
    unwrap(
      await api.POST("/v1/account/api-keys/{key_id}/secret", {
        params: { path: { key_id: keyId } },
        signal,
      }),
    );

  const renewApiKey = async (key: ApiKey, expiresInDays: number) =>
    unwrap(
      await api.POST("/v1/account/api-keys/{key_id}/renew", {
        params: { path: { key_id: key.id } },
        body: {
          expected_revision: key.revision,
          expires_in_days: expiresInDays,
        },
      }),
    );

  const deleteApiKey = async (key: ApiKey) =>
    unwrap(
      await api.DELETE("/v1/account/api-keys/{key_id}", {
        params: { path: { key_id: key.id } },
        body: { expected_revision: key.revision },
      }),
    );

  const listSecurityEvents = async () =>
    unwrap(await api.GET("/v1/account/security-events"));

  const listPlatformAccounts = async () =>
    unwrap(await api.GET("/v1/platform/accounts"));

  const createPlatformAccount = async (username: string, displayName: string) =>
    unwrap(
      await api.POST("/v1/platform/accounts", {
        body: { username, display_name: displayName, is_platform_admin: false },
      }),
    );

  const updatePlatformAccount = async (
    account: ManagedAccount,
    status: ManagedAccount["status"],
  ) =>
    unwrap(
      await api.PATCH("/v1/platform/accounts/{user_id}", {
        params: { path: { user_id: account.id } },
        body: { status, expected_revision: account.revision },
      }),
    );

  const resetPlatformAccountPassword = async (account: ManagedAccount) =>
    unwrap(
      await api.POST("/v1/platform/accounts/{user_id}/reset-password", {
        params: { path: { user_id: account.id } },
        body: { expected_revision: account.revision },
      }),
    );

  return {
    requestCurrentSession,
    getMe,
    login,
    logout,
    changePassword,
    reauthenticate,
    updateProfile,
    putAvatar,
    deleteAvatar,
    listAccountSessions,
    deleteAccountSession,
    revokeOtherSessions,
    listApiKeys,
    createApiKey,
    revokeApiKey,
    revealApiKeySecret,
    renewApiKey,
    deleteApiKey,
    listSecurityEvents,
    listPlatformAccounts,
    createPlatformAccount,
    updatePlatformAccount,
    resetPlatformAccountPassword,
  };
}
