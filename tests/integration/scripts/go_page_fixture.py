"""Prepare browser fixtures with generated identities and one private root per workshop."""

import hashlib
from http.client import HTTPConnection
from http.cookies import SimpleCookie
import json
import os
from pathlib import Path
import re
import select
import shutil
import socket
import subprocess
import tempfile
from urllib.parse import urlsplit, parse_qs

from build_page_frontends import build_page_frontends, web_files
from go_environment import COMMANDS as APPS, acceptance_root, go_environment
from go_sources import snapshot_go_sources
from integration_fixtures import seed_integration_catalog
from verify_embedded_workshops import visual_media

ENGINE_PATH = re.compile(r"FPL_(?!TEST_)[A-Z_]+_ENGINE_(?:PYTHON|SCRIPT|TOOL_DIRECTORY)")


def working_versions(sources):
    """Include provider-owned embedded inputs, independently of the web build."""
    revisions = {}
    for name in ("fpl-core", *APPS):
        repo = sources / name
        tracked = subprocess.check_output(
            ["git", "ls-files", "--cached", "--others", "--exclude-standard", "-z",
             "--", "go.mod", "go.sum", "*.go", "cmd", "internal", "packages/go", "contracts"], cwd=repo,
        )
        digest = hashlib.sha256()
        for raw in sorted(filter(None, tracked.split(b"\0"))):
            path = repo / os.fsdecode(raw)
            if path.is_file() and not path.is_symlink():
                digest.update(raw)
                digest.update(b"\0")
                digest.update(hashlib.sha256(path.read_bytes()).digest())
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


APP_ENGINES = {
    "presentation-workshop": ("PRESENTATION_ENGINE_PYTHON", "PRESENTATION_ENGINE_SCRIPT"),
    "galgame-workshop": ("GALGAME_ENGINE_PYTHON", "GALGAME_ENGINE_SCRIPT"),
    "video-editor": (
        "VIDEO_ENGINE_PYTHON", "VIDEO_ENGINE_SCRIPT", "VIDEO_ENGINE_TOOL_DIRECTORY",
        "VIDEO_MEDIA_ENGINE_SCRIPT", "VIDEO_EXPORT_ENGINE_SCRIPT",
    ),
}


def engine_path(key, value):
    path = Path(value)
    valid = path.is_absolute()
    if key.endswith("_TOOL_DIRECTORY"):
        valid = valid and all(
            (path / name).is_file() and os.access(path / name, os.X_OK)
            for name in ("ffmpeg", "ffprobe")
        )
    else:
        valid = valid and path.is_file() and (not key.endswith("_PYTHON") or os.access(path, os.X_OK))
    if not valid:
        raise ValueError(f"Missing or invalid engine path: {key}")
    # Keep the supplied virtualenv interpreter path even when it is a symlink.
    return str(path)


def browser_engines(workspace, app, env):
    """An explicit test selection never consults private launchers or ambient engines."""
    if app not in APPS:
        raise ValueError("Unsupported embedded application")
    inputs = {k: v for k, v in env.items() if k.startswith("FPL_TEST_")}
    if not inputs:
        return engine_paths(workspace / "repos" / app / ".runtime/local-source.json")

    engines = {}
    media_inputs = {key for key in inputs if key.startswith("FPL_TEST_MEDIA_")}
    if media_inputs == {"FPL_TEST_MEDIA_TOOL_DIRECTORY"} and app != "visual-workshop":
        # Audio metadata/cropping needs native tools, not the visual Python engine.
        engines["FPL_MEDIA_ENGINE_TOOL_DIRECTORY"] = engine_path(
            "FPL_TEST_MEDIA_TOOL_DIRECTORY", inputs["FPL_TEST_MEDIA_TOOL_DIRECTORY"],
        )
    elif media_inputs:
        engines.update(visual_media(workspace, inputs))
    names = APP_ENGINES.get(app, ())
    if any("FPL_TEST_" + name in inputs for name in names):
        for name in names:
            key = "FPL_TEST_" + name
            engines["FPL_" + name] = engine_path(key, inputs.get(key, ""))
    return engines


class Fixture:
    workspace = acceptance_root()
    on_demand = False

    def __init__(self, applications=None, seed_common=False, runtime_parent=None, committed_web=False, working_tree=False):
        self.working_tree = working_tree
        self.seed_common = seed_common
        self.committed_web = committed_web
        self.web_source = self.workspace / "repos"
        self.application_ids = list(APPS) if applications is None else list(dict.fromkeys(applications))
        if any(app not in APPS for app in self.application_ids):
            raise ValueError("Unsupported embedded application")
        self.go, inherited = go_environment(self.workspace)
        self.test_inputs = {k: v for k, v in inherited.items() if k.startswith("FPL_TEST_")}
        self.env = {
            k: v for k, v in inherited.items()
            if k not in self.test_inputs and not (self.test_inputs and ENGINE_PATH.fullmatch(k))
        }
        parent = Path(runtime_parent or self.workspace / ".local/embedded-apps")
        parent.mkdir(parents=True, exist_ok=True)
        self.directory = Path(tempfile.mkdtemp(prefix="go-pages-", dir=parent)).resolve()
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
        if not self.working_tree:
            self.record_versions(versions)
        return versions

    def record_versions(self, versions):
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
        env = {**self.env, **browser_engines(self.workspace, app, self.test_inputs)}
        subprocess.run([str(binary), "init", "--data-root", str(data), "--port", str(port)],
                       check=True, capture_output=True, env=env, timeout=45)
        if self.seed_common:
            seed_integration_catalog(data / "core", self.source / "fpl-core", application=app)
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

    def prepare_web(self):
        if self.committed_web:
            self.web_source, versions = build_page_frontends(self.application_ids, root=self.workspace)
            (self.directory / "web-versions.json").write_bytes(versions.read_bytes())
            return
        if "FPL_TEST_WEB_ROOT" in self.test_inputs:
            override = self.test_inputs["FPL_TEST_WEB_ROOT"]
            if not Path(override).is_absolute():
                raise ValueError("FPL_TEST_WEB_ROOT 必须为包含各工坊构建目录的绝对路径。")
            self.web_source = Path(override).resolve(strict=True)
        # A concurrent frontend rebuild must not replace files between hashing and serve/restart.
        snapshot = self.directory / "web-input"
        versions = {}
        for app in self.application_ids:
            source = self.web_source / app
            if source.is_symlink() or (source / ".runtime").is_symlink():
                raise ValueError(f"Unexpected link in workshop source: {source}")
            web = source / ".runtime/web"
            target = snapshot / app / ".runtime/web"
            hashes = web_files(web)
            shutil.copytree(web, target, symlinks=True)
            if web_files(target) != hashes:
                raise ValueError(f"Workshop web build changed during copy: {app}")
            versions[app] = {"source": "prebuilt", "files": hashes}
        self.web_source = snapshot
        (self.directory / "web-versions.json").write_text(json.dumps(versions, indent=2) + "\n")

    def prepare(self):
        self.prepare_web()
        versions = self.snapshot_sources()
        for app in self.application_ids:
            self.apps[app] = self.prepare_application(app)
        if self.working_tree:
            for app in self.application_ids:
                with (self.directory / APPS[app]).open("rb") as binary:
                    versions[app]["go_binary_sha256"] = hashlib.file_digest(binary, "sha256").hexdigest()
            self.record_versions(versions)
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
