"""Prepare browser fixtures with generated identities and one private root per workshop."""

import hashlib
from http.client import HTTPConnection
from http.cookies import SimpleCookie
import json
import os
from pathlib import Path
import re
import select
import socket
import subprocess
import tempfile
from urllib.parse import urlsplit, parse_qs

from build_page_frontends import build_page_frontends
from go_environment import COMMANDS as APPS, go_environment
from go_sources import snapshot_go_sources
from integration_fixtures import seed_integration_catalog

ENGINE_PATH = re.compile(r"FPL_[A-Z_]+_ENGINE_(?:PYTHON|SCRIPT|TOOL_DIRECTORY)")


def working_versions(sources):
    revisions = {}
    for name in ("fpl-core", *APPS):
        repo = sources / name
        tracked = subprocess.check_output(
            ["git", "ls-files", "--cached", "--others", "--exclude-standard", "-z"], cwd=repo,
        )
        digest = hashlib.sha256()
        for raw in sorted(filter(None, tracked.split(b"\0"))):
            path = repo / os.fsdecode(raw)
            if path.suffix in (".go", ".mod", ".sum", ".ts", ".tsx", ".mjs") and path.is_file():
                digest.update(raw)
                digest.update(path.read_bytes())
        revisions[name] = {
            "head": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=repo, text=True).strip(),
            "working_tree_sha256": digest.hexdigest(),
        }
    return revisions


def engine_paths(configuration):
    """Only declared engine paths are portable to a fresh fixture."""
    if not configuration.is_file():
        return {}
    config = json.loads(configuration.read_text())
    paths = {key: value for key, value in config.get("environment", {}).items() if ENGINE_PATH.fullmatch(key)}
    for key, field in (("PYTHON", "media_python"), ("SCRIPT", "media_script"), ("TOOL_DIRECTORY", "media_tools")):
        if config.get(field):
            paths["FPL_MEDIA_ENGINE_" + key] = config[field]
    return paths


class Fixture:
    workspace = Path(__file__).resolve().parents[1]
    on_demand = False

    def __init__(self, applications=None, seed_common=False, runtime_parent=None, committed_web=False, working_tree=False):
        self.working_tree = working_tree
        self.seed_common = seed_common
        self.committed_web = committed_web
        self.web_source = self.workspace / "repos"
        self.application_ids = list(APPS) if applications is None else list(dict.fromkeys(applications))
        if any(app not in APPS for app in self.application_ids):
            raise ValueError("Unsupported embedded application")
        self.go, self.env = go_environment(self.workspace)
        parent = Path(runtime_parent or self.workspace / ".local/embedded-apps")
        parent.mkdir(parents=True, exist_ok=True)
        self.directory = Path(tempfile.mkdtemp(prefix="go-pages-", dir=parent))
        self.processes = []
        self.apps = {}

    def request(self, origin, cookies, method, path, body=None):
        connection = HTTPConnection("127.0.0.1", urlsplit(origin).port, timeout=15)
        headers = {
            "Content-Type": "application/json", "Origin": origin,
            "Cookie": "; ".join(k + "=" + v for k, v in cookies.items()),
            "X-CSRF-Token": next((v for k, v in cookies.items() if k.endswith("_csrf")), ""),
        }
        try:
            connection.request(method, path, None if body is None else json.dumps(body), headers)
            response = connection.getresponse()
            raw = response.read()
            if response.status >= 400:
                raise RuntimeError(f"{method} {path}: HTTP {response.status}")
            for header, value in response.getheaders():
                if header.lower() == "set-cookie":
                    for name, cookie in SimpleCookie(value).items():
                        cookies[name] = cookie.value
            data = json.loads(raw) if response.getheader("Content-Type", "").startswith("application/json") else raw.decode()
            return data, response.getheader("Location")
        finally:
            connection.close()

    def snapshot_sources(self):
        if self.working_tree:
            self.source = self.workspace / "repos"
            versions = working_versions(self.source)
        else:
            self.source = self.directory / "source"
            versions = snapshot_go_sources(self.workspace, self.source)
            self.env["GOWORK"] = str(self.source / "go.work")
        (self.directory / "go-versions.json").write_text(json.dumps(versions, indent=2) + "\n")

    def build(self, repo, cmd):
        binary = self.directory / cmd
        subprocess.run([self.go, "build", "-o", str(binary), "./cmd/" + cmd],
                       cwd=self.source / repo, env=self.env, check=True, capture_output=True)
        return binary

    def start(self, binary, data, port, web=None, *, env=None):
        args = [str(binary), "serve", "--data-root", str(data), "--port", str(port)]
        if web:
            args.extend(["--web-root", str(web)])
        with (self.directory / (binary.name + ".stderr")).open("a") as log:
            process = subprocess.Popen(args, stdout=subprocess.PIPE, stderr=log, text=True, env=env or self.env)
        self.processes.append(process)
        if not select.select([process.stdout], [], [], 20)[0]:
            raise RuntimeError(binary.name + " startup timeout")
        line = process.stdout.readline().strip()
        if ": http://" not in line:
            raise RuntimeError(binary.name + " startup failed; inspect fixture stderr")
        return line.split(": ", 1)[1]

    def prepare_application(self, app):
        binary = self.build(app, APPS[app])
        data = self.directory / app
        web = self.web_source / app / ".runtime/web"
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            port = listener.getsockname()[1]
        # This application's settings must not change later servers or Go builds.
        configuration = self.workspace / "repos" / app / ".runtime/local-source.json"
        env = {**self.env, **engine_paths(configuration)}
        subprocess.run([str(binary), "init", "--data-root", str(data), "--port", str(port)],
                       check=True, capture_output=True, env=env, timeout=45)
        if self.seed_common:
            seed_integration_catalog(data / "core", self.source / "fpl-core")
        origin = self.start(binary, data, port, web, env=env)
        cookies = {}
        login, _ = self.request(origin, cookies, "POST", "/v1/app/login", {})
        state = parse_qs(urlsplit(login["url"]).query)["state"][0]
        self.request(origin, cookies, "POST", "/v1/app/local-session", {"state": state})
        self.request(origin, cookies, "POST", "/v1/app/plugin", {})
        return {
            "origin": origin, "cookies": cookies, "credentialFile": str(data / "plugin.json"),
            "control": {
                "binary": str(binary), "dataRoot": str(data), "webRoot": str(web),
                "environment": {k: v for k, v in env.items() if ENGINE_PATH.fullmatch(k)},
            },
        }

    def prepare(self):
        if self.committed_web:
            self.web_source, versions = build_page_frontends(self.application_ids, root=self.workspace)
            (self.directory / "web-versions.json").write_bytes(versions.read_bytes())
        self.snapshot_sources()
        for app in self.application_ids:
            self.apps[app] = self.prepare_application(app)
        if self.on_demand:
            for app in reversed(self.application_ids):
                control = self.apps[app]["control"]
                subprocess.run([control["binary"], "stop", "--data-root", control["dataRoot"]],
                               env={**self.env, **control["environment"]}, check=True, capture_output=True, timeout=45)
        manifest = self.directory / "private-browser.json"
        manifest.write_text(json.dumps(self.apps))
        manifest.chmod(0o600)
        return manifest

    def close(self):
        for process in reversed(self.processes):
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()
            process.stdout.close()
