import type { Client } from "openapi-fetch";

// Only the host knows the complete response models for its generated API.
export interface AccountSchemas {
  AuthMeOut: unknown;
  CurrentUserOut: unknown;
  AccountSessionListOut: unknown;
  ApiKeyOut: { id: string; revision: number };
  ApiKeyCreatedOut: unknown;
  ApiKeySecretOut: unknown;
  SecurityAuditListOut: unknown;
  AccountListOut: unknown;
  AccountCreatedOut: unknown;
  AccountOut: { id: string; revision: number; status: "active" | "disabled" };
  ResetPasswordOut: unknown;
}

type Result<T, Status extends 200 | 201 = 200> = {
  responses: Record<Status, { content: { "application/json": T } }>;
};
type Empty = { responses: { 204: { content?: never } } };
type Body<T> = { requestBody: { content: { "application/json": T } } };
type Path<Key extends string> = { parameters: { path: Record<Key, string> } };
type Revision = { expected_revision: number };
type Key = Path<"key_id">;
type User = Path<"user_id">;
type Scope = "studio:read" | "studio:write";

// Describe only the operations consumed here. Assigning a generated Client to
// this port checks methods, paths, path parameters, request and response data.
export type AccountPaths<S extends AccountSchemas> = {
  "/v1/auth/me": { get: Result<S["AuthMeOut"]> };
  "/v1/auth/login": {
    post: Body<{ username: string; password: string }> & Result<S["AuthMeOut"]>;
  };
  "/v1/auth/logout": { post: Empty };
  "/v1/auth/change-password": {
    post: Body<{ current_password: string; new_password: string }> & Empty;
  };
  "/v1/auth/reauth": { post: Body<{ password: string }> & Empty };
  "/v1/account/profile": {
    patch: Body<
      Revision & { display_name?: string | null; email?: string | null }
    > &
      Result<S["CurrentUserOut"]>;
  };
  "/v1/account/profile/avatar": {
    put: {
      requestBody: {
        content: { "multipart/form-data": Revision & { file: string } };
      };
    } & Result<S["CurrentUserOut"]>;
    delete: Body<Revision> & Result<S["CurrentUserOut"]>;
  };
  "/v1/account/sessions": { get: Result<S["AccountSessionListOut"]> };
  "/v1/account/sessions/{session_id}": { delete: Path<"session_id"> & Empty };
  "/v1/account/sessions/revoke-others": { post: Result<unknown> };
  "/v1/account/api-keys": {
    get: Result<S["ApiKeyOut"][]>;
    post: Body<{ name: string; scopes: Scope[]; expires_in_days: number }> &
      Result<S["ApiKeyCreatedOut"], 201>;
  };
  "/v1/account/api-keys/{key_id}/revoke": {
    post: Key & Body<Revision> & Result<S["ApiKeyOut"]>;
  };
  "/v1/account/api-keys/{key_id}/secret": {
    post: Key & Result<S["ApiKeySecretOut"]>;
  };
  "/v1/account/api-keys/{key_id}/renew": {
    post: Key &
      Body<Revision & { expires_in_days: number }> &
      Result<S["ApiKeyOut"]>;
  };
  "/v1/account/api-keys/{key_id}": { delete: Key & Body<Revision> & Empty };
  "/v1/account/security-events": { get: Result<S["SecurityAuditListOut"]> };
  "/v1/platform/accounts": {
    get: Result<S["AccountListOut"]>;
    post: Body<{
      username: string;
      display_name: string;
      is_platform_admin: boolean;
    }> &
      Result<S["AccountCreatedOut"], 201>;
  };
  "/v1/platform/accounts/{user_id}": {
    patch: User &
      Body<Revision & { status?: "active" | "disabled" | null }> &
      Result<S["AccountOut"]>;
  };
  "/v1/platform/accounts/{user_id}/reset-password": {
    post: User & Body<Revision> & Result<S["ResetPasswordOut"]>;
  };
};

// Client assignability checks that the generated paths include our contract.
// Check the reverse direction for input too: a newly mandatory host field
// cannot be supplied by existing commands. Ignore optional OpenAPI parameters.
type RequiredInput<Operation> = (Operation extends { requestBody: infer Body }
  ? { requestBody: Body }
  : unknown) &
  (Operation extends { parameters: infer Params }
    ? {} extends Params
      ? unknown
      : { parameters: Params }
    : unknown);

type HostInputs<Paths> = {
  [URL in keyof Paths & keyof AccountPaths<AccountSchemas>]: {
    [
      Method in keyof Paths[URL] & keyof AccountPaths<AccountSchemas>[URL]
    ]: RequiredInput<Paths[URL][Method]>;
  };
};

export type AccountPorts<
  Paths extends AccountPaths<S>,
  S extends AccountSchemas,
  Progress,
> = {
  api: Pick<
    Client<AccountPaths<S>>,
    "GET" | "POST" | "PUT" | "PATCH" | "DELETE"
  >;
  unwrap<T>(result: {
    data?: T;
    error?: unknown;
    response: Response;
  }): Promise<T>;
  createUploadTransfer(progress?: Progress): {
    capture(form: FormData): FormData;
    fetch(request: Request): Promise<Response>;
  };
} & (AccountPaths<S> extends HostInputs<Paths> ? unknown : never);
