"""Verify embedded Core, login and private file persistence in new local Go application roots."""

from __future__ import annotations

import argparse
from contextlib import contextmanager
import http.cookiejar
import json
import os
from pathlib import Path
import socket
import subprocess
import urllib.error
import urllib.parse
import urllib.request
import uuid

from go_environment import COMMANDS, go_environment

PREVIEW_LIMIT = 64 * 1024


def visual_media(root: Path, env: dict[str, str]) -> dict[str, str]:
    """Visual checks the installed engine at startup, even for a text-only test."""
    engine = root / "repos/fpl-core/engines/media"
    python = env.get("FPL_TEST_MEDIA_ENGINE_PYTHON") or env.get("FPL_MEDIA_ENGINE_PYTHON")
    script = env.get("FPL_TEST_MEDIA_ENGINE_SCRIPT") or env.get("FPL_MEDIA_ENGINE_SCRIPT")
    tools = env.get("FPL_TEST_MEDIA_TOOL_DIRECTORY") or env.get("FPL_MEDIA_ENGINE_TOOL_DIRECTORY")
    interpreter = Path(python) if python else engine / ".venv/bin/python"
    source = Path(script) if script else engine / "engine.py"

    def executable(path):
        return path.is_absolute() and path.is_file() and os.access(path, os.X_OK)

    if not executable(interpreter):
        raise ValueError("视觉工坊需要 Core 媒体引擎环境，请设置 FPL_TEST_MEDIA_ENGINE_PYTHON 绝对路径。")
    if not source.is_absolute() or not source.is_file():
        raise ValueError("缺少 Core 媒体引擎脚本，请检查 FPL_TEST_MEDIA_ENGINE_SCRIPT 或 engines/media/engine.py。")
    if not tools or not all(executable(Path(tools) / name) for name in ("ffmpeg", "ffprobe")):
        raise ValueError("视觉工坊需将 FPL_TEST_MEDIA_TOOL_DIRECTORY 指向含可执行 ffmpeg 和 ffprobe 的绝对目录。")
    return {
        "FPL_MEDIA_ENGINE_PYTHON": str(interpreter),
        "FPL_MEDIA_ENGINE_SCRIPT": str(source),
        "FPL_MEDIA_ENGINE_TOOL_DIRECTORY": tools,
    }


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


class Session:
    def __init__(self, origin: str):
        self.origin = origin
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}), NoRedirect(), urllib.request.HTTPCookieProcessor(self.jar)
        )

    def request(self, path, body=None, media="application/json", *, expected=200):
        headers = {"Origin": self.origin, "Content-Type": media}
        csrf = next((c.value for c in self.jar if c.name.endswith("_csrf")), "")
        if csrf:
            headers["X-CSRF-Token"] = csrf
        if body is not None and not isinstance(body, bytes):
            body = json.dumps(body).encode()
        req = urllib.request.Request(self.origin + path, data=body, headers=headers)
        try:
            response = self.opener.open(req, timeout=20)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            if response.status != expected:
                raise RuntimeError(f"{req.get_method()} {path} 预期 HTTP {expected}，收到 {response.status}")
            if expected == 401:
                return
            raw = response.read()
            if response.headers.get_content_type() == "application/json":
                return json.loads(raw)
            return raw

    def login(self):
        self.request("/v1/auth/me", expected=401)
        login = self.request("/v1/app/login", {})
        query = urllib.parse.urlsplit(login["url"]).query
        state = urllib.parse.parse_qs(query).get("state")
        if not state or len(state) != 1:
            raise RuntimeError("本地登录未返回唯一状态标识")
        self.request("/v1/app/local-session", {"state": state[0]})
        account = self.request("/v1/auth/me")
        if not account["user"]["id"]:
            raise RuntimeError("本地登录未返回账号")
        return account

    def upload(self, content: bytes):
        boundary = "fpl-" + uuid.uuid4().hex
        multipart = (
            f'--{boundary}\r\nContent-Disposition: form-data; name="upload"; filename="proof.txt"\r\n'
            'Content-Type: text/plain\r\n\r\n'
        ).encode() + content + f"\r\n--{boundary}--\r\n".encode()
        uploaded = self.request("/v1/files", multipart, "multipart/form-data; boundary=" + boundary)
        return urllib.parse.quote(uploaded["id"], safe="")


def check_file(session, file_id, content, prefix):
    path = "/v1/files/" + file_id
    # A fresh cookie jar must not obtain the authenticated file, even after restart.
    anonymous = Session(session.origin)
    anonymous.request(path + "/preview", expected=401)
    anonymous.request(path + "/content", expected=401)
    if session.request(path + "/content") != content:
        raise RuntimeError("原件字节不匹配")
    preview = session.request(path + "/preview")
    if (preview.get("kind") != "text" or preview.get("truncated") is not True
            or preview.get("text") != prefix.decode()):
        raise RuntimeError("文本预览未按 64 KiB 截断并保留完整 UTF-8 字符")


@contextmanager
def running(cli, port, web):
    try:
        cli("start", "--port", port, "--web-root", str(web))
        yield
    finally:
        # A start timeout can also leave a process running. Stop this isolated root only.
        cli("stop")


def exercise(app, binary, data, web, env):
    def cli(*args):
        try:
            subprocess.run(
                [str(binary), *args, "--data-root", str(data)], env=env,
                capture_output=True, timeout=45, check=True,
            )
        except (subprocess.SubprocessError, OSError):
            raise RuntimeError(f"{app} {args[0]} 失败，请在本地检查隔离目录 {data}") from None

    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = str(listener.getsockname()[1])
    session = Session("http://127.0.0.1:" + port)
    # The last byte of the preview window falls inside a three-byte character.
    prefix = f"隔离样本 {app}\n".encode().ljust(PREVIEW_LIMIT - 1, b"-")
    content = prefix + "截断后的内容".encode()
    cli("init", "--port", port)
    with running(cli, port, web):
        if "embedded-core" not in session.request("/health")["capabilities"]:
            raise RuntimeError("缺少 embedded-core 能力")
        account = session.login()
        for path in ("/v1/core/identity/me", "/v1/app/file-projects", "/v1/core/model-providers"):
            session.request(path)
        if b"<html" not in session.request("/apps/" + app).lower():
            raise RuntimeError("未返回工坊页面")
        file_id = session.upload(content)
        check_file(session, file_id, content, prefix)
    with running(cli, port, web):
        if session.request("/v1/auth/me") != account:
            raise RuntimeError("重启后账号状态不一致")
        check_file(session, file_id, content, prefix)


def verify(selected, root: Path):
    go, env = go_environment(root)
    media = visual_media(root, env) if "visual-workshop" in selected else {}
    directory = root / ".local/embedded-workshops" / str(uuid.uuid4())
    directory.mkdir(mode=0o700, parents=True)
    receipts = []
    for app in dict.fromkeys(selected):
        repo = root / "repos" / app
        web = repo / ".runtime/web"
        if not (web / "index.html").is_file():
            raise ValueError(f"请先构建 {app} 前端到 {web}")
        binary = directory / COMMANDS[app]
        build = subprocess.run(
            [go, "build", "-o", str(binary), "./cmd/" + COMMANDS[app]],
            cwd=repo, env=env, capture_output=True,
        )
        if build.returncode:
            raise RuntimeError(f"{app} 离线构建失败，请检查 Go 版本和 GOMODCACHE，或在该仓库运行 go build ./cmd/{COMMANDS[app]} 排查。")
        try:
            exercise(app, binary, directory / app, web, {**env, **media} if app == "visual-workshop" else env)
        except (RuntimeError, OSError, ValueError, KeyError, AttributeError, TypeError) as error:
            reason = str(error) if isinstance(error, RuntimeError) else type(error).__name__
            raise RuntimeError(f"{app} 验收失败：{reason}") from None
        receipts.append({
            "application": app, "embedded_core": True, "login": True,
            "project_browser": True, "file_upload": True,
            "restart_preserves_identity_and_file": True,
            "restart_preserves_text_preview": True,
            "anonymous_content_and_preview_denied_before_and_after_restart": True,
        })
        print(app + " passed", flush=True)
    report = directory / "report.json"
    report.write_text(json.dumps({
        "source": "working tree", "paid_model_calls": 0, "applications": receipts,
    }, ensure_ascii=False, indent=2) + "\n")
    print(report)
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--workspace", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--application", choices=list(COMMANDS), action="append")
    args = parser.parse_args()
    try:
        verify(args.application or list(COMMANDS), args.workspace.resolve())
    except (OSError, RuntimeError, ValueError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
