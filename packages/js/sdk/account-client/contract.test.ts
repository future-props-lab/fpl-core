// Compiled by typecheck. This fixture is neither shipped nor executed.
import type { Client } from "openapi-fetch";
import { createAccountApi } from "./index.ts";
import type { AccountPaths, AccountPorts, AccountSchemas } from "./ports.ts";

interface Schemas extends AccountSchemas {
  AuthMeOut: { user: { id: string } };
  ApiKeySecretOut: { secret: string };
}
type Paths = AccountPaths<Schemas>;
type Progress = (bytes: number) => void;
type Ports = AccountPorts<Paths, Schemas, Progress>;
declare const api: Client<Paths>;
declare const rest: Omit<Ports, "api">;
const commands = createAccountApi<Paths, Schemas, Progress>({ api, ...rest });

async function consumer() {
  const probe = await commands.requestCurrentSession();
  const response: Response = probe.response;
  const id: string = (await commands.getMe()).user.id;
  const secret: string = (
    await commands.revealApiKeySecret(id, new AbortController().signal)
  ).secret;
  // @ts-expect-error A session result must not be widened to any.
  (await commands.getMe()).unknown;
  // @ts-expect-error A caller must supply the cancellation signal.
  commands.revealApiKeySecret(id);
  // @ts-expect-error Only the host progress callback is accepted.
  commands.putAvatar(new File([], "test"), 1, { onProgress: "bad" });
  return { response, secret };
}

type Missing = Omit<Paths, "/v1/auth/me">;
declare const missing: Client<Missing>;
// @ts-expect-error Session probe is mandatory.
createAccountApi<Missing, Schemas, Progress>({ api: missing, ...rest });

type ChangeLogin<Body> = Omit<Paths, "/v1/auth/login"> & {
  "/v1/auth/login": {
    post: Omit<Paths["/v1/auth/login"]["post"], "requestBody"> & {
      requestBody: { content: { "application/json": Body } };
    };
  };
};
type Renamed = ChangeLogin<{ username: string; anotherField: string }>;
type Required = ChangeLogin<{
  username: string;
  password: string;
  extra: string;
}>;
declare const renamed: Client<Renamed>;
declare const required: Client<Required>;
// @ts-expect-error Renaming a required body field invalidates this client.
createAccountApi<Renamed, Schemas, Progress>({ api: renamed, ...rest });
// @ts-expect-error A new mandatory field cannot be silently omitted.
createAccountApi<Required, Schemas, Progress>({ api: required, ...rest });
