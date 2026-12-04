import { useState } from "react";

/** The browser supplies credentials; the Host never creates or borrows an owner session. */
export function CoreSignIn({
  signIn,
}: {
  signIn: (username: string, password: string) => Promise<void>;
}) {
  const [username, setUsername] = useState(""),
    [password, setPassword] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <form
      className="core-sign-in"
      onSubmit={(event) => {
        event.preventDefault();
        if (busy) return;
        setBusy(true);
        setError("");
        void signIn(username.trim(), password)
          .catch((reason) =>
            setError(
              reason instanceof Error ? reason.message : "登录失败，请重试。",
            ),
          )
          .finally(() => setBusy(false));
      }}
    >
      <p>使用已有 Core 账号登录，再确认安装授权。</p>
      <label>
        账号
        <input
          required
          autoComplete="username"
          value={username}
          onChange={(event) => setUsername(event.target.value)}
          disabled={busy}
        />
      </label>
      <label>
        密码
        <input
          required
          type="password"
          autoComplete="current-password"
          value={password}
          onChange={(event) => setPassword(event.target.value)}
          disabled={busy}
        />
      </label>
      {error && <p role="alert">{error}</p>}
      <button className="btn primary" type="submit" disabled={busy}>
        {busy ? "正在登录…" : "登录 Core"}
      </button>
    </form>
  );
}
