"""Native Go browser fixture: generated accounts/state, no legacy service or model."""

from pathlib import Path
from http.cookies import SimpleCookie
from urllib.parse import urlsplit, parse_qs
import http.client, json, os, select, socket, subprocess, tempfile
from go_sources import snapshot_go_sources
from integration_fixtures import seed_integration_catalog

ROOT = Path(__file__).resolve().parents[1]
APPS = {
    "presentation-workshop": "fpl-presentation",
    "thought-workshop": "fpl-thought",
    "visual-workshop": "fpl-visual",
    "video-editor": "fpl-video",
}


class Fixture:
    def __init__(
        self,
        applications=None,
        seed_common=False,
        runtime_parent=None,
        committed_web=False,
    ):
        self.seed_common = seed_common
        self.committed_web = committed_web
        self.web_source = ROOT / "repos"
        self.application_ids = (
            list(APPS) if applications is None else list(applications)
        )
        if any(app not in APPS for app in self.application_ids):
            raise ValueError("Unsupported native application selection")
        self.directory = Path(
            tempfile.mkdtemp(
                prefix="go-pages-", dir=runtime_parent or ROOT / ".local/four-apps"
            )
        )
        self.processes = []
        self.apps = {}
        self.env = {
            **os.environ,
            "GOTOOLCHAIN": "local",
            "GOPROXY": "off",
            "GOMODCACHE": str(ROOT / ".runtime/go-mod-cache"),
            "GOCACHE": str(ROOT / ".runtime/go-build-cache"),
        }

    def request(self, origin, cookies, method, path, body=None):
        conn = http.client.HTTPConnection(
            "127.0.0.1", urlsplit(origin).port, timeout=15
        )
        headers = {
            "Content-Type": "application/json",
            "Origin": origin,
            "Cookie": "; ".join(k + "=" + v for k, v in cookies.items()),
            "X-Core-CSRF": cookies.get("core_csrf", ""),
            "X-CSRF-Token": next(
                (v for k, v in cookies.items() if k.endswith("_csrf")), ""
            ),
        }
        try:
            conn.request(
                method, path, None if body is None else json.dumps(body), headers
            )
            r = conn.getresponse()
            raw = r.read()
            for key, val in r.getheaders():
                if key.lower() == "set-cookie":
                    parsed = SimpleCookie(val)
                    for k, v in parsed.items():
                        cookies[k] = v.value
            data = (
                json.loads(raw)
                if r.getheader("Content-Type", "").startswith("application/json")
                else raw.decode()
            )
            if r.status >= 400:
                raise RuntimeError(f"{method} {path}: HTTP {r.status} {data}")
            return data, r.getheader("Location")
        finally:
            conn.close()

    def snapshot_sources(self):
        """Compile committed provider sources so concurrent edits cannot create mixed builds."""
        source = self.directory / "source"
        versions = snapshot_go_sources(ROOT, source)
        self.env["GOWORK"] = str(source / "go.work")
        (self.directory / "go-versions.json").write_text(
            json.dumps(versions, indent=2) + "\n"
        )
        self.source = source
        self.env.update(
            {
                "FPL_VIDEO_ENGINE_PYTHON": str(
                    ROOT / "repos/video-editor/.runtime/engines/video/.venv/bin/python"
                ),
                "FPL_VIDEO_ENGINE_SCRIPT": str(
                    source / "video-editor/engines/video/engine.py"
                ),
                "FPL_VIDEO_ENGINE_TOOL_DIRECTORY": "/opt/homebrew/bin",
            }
        )

    def build(self, repo, cmd):
        output = self.directory / cmd
        subprocess.run(
            [
                str(ROOT / ".runtime/toolchains/go1.27.4/go/bin/go"),
                "build",
                "-o",
                str(output),
                "./cmd/" + cmd,
            ],
            cwd=self.source / repo,
            env=self.env,
            check=True,
            capture_output=True,
        )
        return output

    def start(self, binary, data, port, web=None):
        args = [str(binary), "serve", "--data-root", str(data), "--port", str(port)]
        if binary.name == "fpl-core" and getattr(self, "development_local", True):
            args += ["--development-local-session"]
        if web:
            args += ["--web-root", str(web)]
        log = (self.directory / (binary.name + ".stderr")).open("w")
        process = subprocess.Popen(
            args, stdout=subprocess.PIPE, stderr=log, text=True, env=self.env
        )
        log.close()
        self.processes.append(process)
        if not select.select([process.stdout], [], [], 20)[0]:
            raise RuntimeError(binary.name + " startup timeout")
        line = process.stdout.readline().strip()
        if ": http://" not in line:
            raise RuntimeError(binary.name + " startup failed: " + line)
        return line.split(": ", 1)[1]

    def prepare(self):
        if self.committed_web:
            from build_page_frontends import build_page_frontends

            self.web_source, versions = build_page_frontends(self.application_ids)
            (self.directory / "web-versions.json").write_bytes(versions.read_bytes())
        self.snapshot_sources()
        core = self.build("fpl-core", "fpl-core")
        data = self.directory / "core"
        subprocess.run(
            [str(core), "init", "--data-root", str(data)],
            check=True,
            capture_output=True,
            env=self.env,
        )
        if self.seed_common:
            seed_integration_catalog(data, self.source / "fpl-core")
        self.core = self.start(core, data, 0, getattr(self, "core_web", None))
        coreCookies = {}
        self.request(self.core, coreCookies, "POST", "/v1/session/local", {})
        self.apps["_core"] = {
            "origin": self.core,
            "cookies": coreCookies,
            "control": {"binary": str(core), "dataRoot": str(data)},
        }
        public_files = {}
        if self.seed_common:
            for app in self.application_ids:
                name = f"native-common-proof-{app}.txt"
                resource, _ = self.request(
                    self.core,
                    coreCookies,
                    "POST",
                    "/v1/rpc",
                    {
                        "method": "resource.put",
                        "params": {
                            "name": name,
                            "mime_type": "text/plain",
                            "data_base64": "TmF0aXZlIEdvIHB1YmxpYyBmaWxlIHByb29mLg==",
                        },
                    },
                )
                folder_name = f"Core 验收容器-{app}"
                self.request(
                    self.core,
                    coreCookies,
                    "POST",
                    "/v1/file-library/folders",
                    {"name": folder_name},
                )
                public_files[app] = {
                    "publicFileName": name,
                    "publicResourceId": resource["id"],
                    "publicFolderName": folder_name,
                }
        for app in self.application_ids:
            cmd = APPS[app]
            if not (self.source / app / "cmd" / cmd).is_dir():
                self.apps[app] = {"unavailable": "native Go entry not implemented"}
                continue
            binary = self.build(app, cmd)
            with socket.socket() as s:
                s.bind(("127.0.0.1", 0))
                port = s.getsockname()[1]
            origin = "http://127.0.0.1:" + str(port)
            registration, _ = self.request(
                self.core,
                coreCookies,
                "POST",
                "/v1/identity/applications",
                {
                    "id": "dsh-" + app,
                    "origin": origin,
                    "callback": "/apps/auth/callback",
                },
            )
            identity = self.directory / (app + "-identity.json")
            identity.write_text(
                json.dumps(
                    {
                        "origin": self.core,
                        "id": registration["id"],
                        "token": registration["token"],
                    }
                )
            )
            identity.chmod(0o600)
            data = self.directory / app
            subprocess.run(
                [
                    str(binary),
                    "init",
                    "--data-root",
                    str(data),
                    "--identity-file",
                    str(identity),
                ],
                check=True,
                capture_output=True,
                env=self.env,
            )
            self.start(binary, data, port, self.web_source / app / ".runtime/web")
            cookies = {}
            login, _ = self.request(origin, cookies, "POST", "/v1/app/login", {})
            parsed = urlsplit(login["url"])
            _, location = self.request(
                self.core, coreCookies, "GET", parsed.path + "?" + parsed.query
            )
            ticket = parse_qs(urlsplit(location).fragment)
            self.request(
                origin,
                cookies,
                "POST",
                "/v1/app/session",
                {"ticket": ticket["code"][0], "state": ticket["state"][0]},
            )
            self.request(origin, cookies, "POST", "/v1/app/plugin", {})
            if self.seed_common:
                suffix = "knowledge-bases" if app == "thought-workshop" else "projects"
                project = {"title": "公共文件项目验收"}
                if app == "visual-workshop":
                    project["kind"] = "video"
                if app == "presentation-workshop":
                    project["document"] = {
                        "version": 4,
                        "width": 1280,
                        "height": 720,
                        "slides": [
                            {
                                "id": "slide",
                                "background": "#FFFFFF",
                                "notes": "",
                                "elements": [],
                            }
                        ],
                    }
                self.request(origin, cookies, "POST", f"/v1/{app}/{suffix}", project)
            self.apps[app] = {
                "origin": origin,
                "cookies": cookies,
                "credentialFile": str(data / "plugin.json"),
                "control": {
                    "binary": str(binary),
                    "dataRoot": str(data),
                    "webRoot": str(self.web_source / app / ".runtime/web"),
                    "environment": {
                        k: v
                        for k, v in self.env.items()
                        if k.startswith("FPL_VIDEO_ENGINE_")
                    },
                },
                **public_files.get(app, {}),
            }
        if getattr(self, "on_demand", False):
            bridge, _ = self.request(
                self.core,
                coreCookies,
                "POST",
                "/v1/bridges",
                {"name": "Native on-demand Harness"},
            )
            self.apps["_core"]["bridgeToken"] = bridge["token"]
            for app in [*reversed(self.application_ids), "_core"]:
                control = self.apps[app]["control"]
                subprocess.run(
                    [control["binary"], "stop", "--data-root", control["dataRoot"]],
                    check=True,
                    capture_output=True,
                    env=self.env,
                    timeout=45,
                )
        manifest = self.directory / "private-browser.json"
        manifest.write_text(json.dumps(self.apps))
        manifest.chmod(0o600)
        return manifest

    def close(self):
        for p in reversed(self.processes):
            if p.poll() is None:
                p.terminate()
                try:
                    p.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    p.kill()
                    p.wait()
