import { useRef, useState } from "react";
export type FirstAdminInput = {
  username: string;
  display_name: string;
  password: string;
};
/** The one-time proof stays outside the form and is never rendered or persisted. */
export function CoreFirstAdmin({
  hasProof,
  create,
}: {
  hasProof: boolean;
  create: (value: FirstAdminInput) => Promise<void>;
}) {
  const [username, setUsername] = useState(""),
    [name, setName] = useState(""),
    [password, setPassword] = useState(""),
    [confirmation, setConfirmation] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const submitting = useRef(false);
  if (!hasProof)
    return (
      <section>
        <h2>首次账号设置</h2>
        <p>请从本机安装向导打开首次账号设置链接，然后设置管理员账号与密码。</p>
      </section>
    );
  return (
    <form
      className="core-sign-in"
      onSubmit={(event) => {
        event.preventDefault();
        if (submitting.current) return;
        setError("");
        if (password !== confirmation) {
          setError("两次输入的密码不一致。");
          return;
        }
        submitting.current = true;
        setBusy(true);
        void create({
          username: username.trim(),
          display_name: name.trim() || username.trim(),
          password,
        })
          .catch((reason) =>
            setError(
              reason instanceof Error
                ? reason.message
                : "账号创建尚未确认，请重试。",
            ),
          )
          .finally(() => {
            submitting.current = false;
            setBusy(false);
          });
      }}
    >
      <h2>创建首个管理员</h2>
      <p>设置属于你的 Core 账号。创建后使用此账号登录并管理应用授权。</p>
      <label>
        账号
        <input
          required
          pattern="[A-Za-z0-9._\-]{3,64}"
          minLength={3}
          maxLength={64}
          autoComplete="username"
          value={username}
          disabled={busy}
          onChange={(event) => setUsername(event.target.value)}
        />
      </label>
      <label>
        显示名称
        <input
          maxLength={120}
          value={name}
          disabled={busy}
          onChange={(event) => setName(event.target.value)}
        />
      </label>
      <label>
        密码
        <input
          required
          minLength={10}
          maxLength={128}
          type="password"
          autoComplete="new-password"
          value={password}
          disabled={busy}
          onChange={(event) => setPassword(event.target.value)}
        />
      </label>
      <label>
        确认密码
        <input
          required
          minLength={10}
          maxLength={128}
          type="password"
          autoComplete="new-password"
          value={confirmation}
          disabled={busy}
          onChange={(event) => setConfirmation(event.target.value)}
        />
      </label>
      {error && <p role="alert">{error}</p>}
      <button className="btn primary" type="submit" disabled={busy}>
        {busy ? "正在创建…" : "创建管理员账号"}
      </button>
    </form>
  );
}
