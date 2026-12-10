const form = document.getElementById("login");
const local = document.getElementById("local-entry");
const error = document.getElementById("error");
const status = document.getElementById("status");
let busy = false;

async function enter(mode) {
  if (busy) return;
  busy = true;
  error.hidden = true;
  status.textContent = mode === "local" ? "正在打开本机工作空间…" : "正在登录…";
  for (const button of document.querySelectorAll("button"))
    button.disabled = true;
  const abort = new AbortController();
  const timeout = setTimeout(() => abort.abort(), 15000);
  try {
    const credentials =
      mode === "local" ? {} : Object.fromEntries(new FormData(form));
    const response = await fetch("/v1/app/" + mode + "-session", {
      method: "POST",
      credentials: "same-origin",
      signal: abort.signal,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ...credentials, state: config.state }),
    });
    if (!response.ok) {
      if (response.status === 403) {
        const renewed = await fetch("/v1/app/login", {
          method: "POST",
          signal: abort.signal,
        });
        if (renewed.ok) {
          const result = await renewed.json();
          config.state = new URL(result.url, location.href).searchParams.get(
            "state",
          );
        }
        throw new Error("进入链接已过期，已尝试刷新，请再试一次。");
      }
      throw new Error(
        mode === "local"
          ? "暂时无法进入本机工作空间，请稍后重试或重新打开应用。"
          : "登录失败，请核对账号和密码后重试。",
      );
    }
    location.assign(config.destination);
  } catch (cause) {
    error.textContent =
      cause instanceof TypeError || cause.name === "AbortError"
        ? "暂时无法连接本机服务，请检查应用是否运行后重试。"
        : cause.message;
    error.hidden = false;
    status.textContent = "";
  } finally {
    clearTimeout(timeout);
    busy = false;
    for (const button of document.querySelectorAll("button"))
      button.disabled = false;
  }
}
form.addEventListener("submit", (event) => {
  event.preventDefault();
  void enter("password");
});
local.addEventListener("click", () => void enter("local"));
document.getElementById("reveal").addEventListener("click", (event) => {
  const password = document.getElementById("password");
  const showing = password.type === "password";
  password.type = showing ? "text" : "password";
  event.currentTarget.setAttribute(
    "aria-label",
    showing ? "隐藏密码" : "显示密码",
  );
  event.currentTarget.setAttribute("aria-pressed", String(showing));
});
