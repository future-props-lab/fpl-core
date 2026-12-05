"""Actual UI approval -> app -> Core owned ToolAPI; no model, synthetic source run only."""

import datetime
import http.server
import json
import os
import sqlite3
import subprocess
import sys
import threading
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
HERE = ROOT / ".local/native-approved-integrations"
HERE.mkdir(parents=True, exist_ok=True)
sys.path.insert(0, str(ROOT / "scripts"))
from go_page_fixture import APPS, Fixture


def seed_source_run(f, conversation):
    paths = list(Path(f.apps["_core"]["control"]["dataRoot"]).rglob("amadeus.sqlite3"))
    assert len(paths) == 1, "Fixture must have exactly one generated Core account"
    run_id = str(uuid.uuid4())
    stamp = datetime.datetime.now(datetime.UTC).strftime("%Y-%m-%d %H:%M:%S.%f")
    with sqlite3.connect(paths[0], timeout=10) as db:
        owner, user = db.execute(
            "SELECT owner_user_id,user_id FROM amadeus_conversations WHERE id=?",
            (conversation,),
        ).fetchone()
        db.execute(
            """INSERT INTO amadeus_runs(id,conversation_id,owner_user_id,user_id,agent_id,agent_model,execution_config,model_id,mode,status,context_json,references_json,capabilities_json,partial_text,last_event_sequence,heartbeat_at,created_at,updated_at)
            VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)""",
            (
                run_id,
                conversation,
                owner,
                user,
                "codex",
                "",
                "{}",
                "",
                "agent",
                "running",
                "[]",
                "[]",
                "[]",
                "",
                0,
                stamp,
                stamp,
                stamp,
            ),
        )
    return paths[0], run_id


received = []


class Endpoint(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        size = int(self.headers.get("Content-Length", "0"))
        assert size < 2 * 1024 * 1024
        body = self.rfile.read(size)
        received.append(body)
        payload = b'{"actual":9007199254740993,"whole":1.0}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Endpoint)
thread = threading.Thread(target=server.serve_forever, daemon=True)
thread.start()
profiles = HERE / "profiles"
profiles.mkdir(exist_ok=True)
f = Fixture(committed_web=True, runtime_parent=profiles)
report = {
    "models_called": 0,
    "synthetic_source_run_only": True,
    "checks": [],
    "browsers": {},
    "cleanup": [],
}
try:
    manifest = f.prepare()
    core = f.apps["_core"]
    config, _ = f.request(
        core["origin"],
        core["cookies"],
        "POST",
        "/v1/integrations/tool-apis",
        {
            "name": "Owned approval local HTTP",
            "method": "POST",
            "url": "http://127.0.0.1:" + str(server.server_port),
            "body_template": "{{ input }}",
            "parameters_schema": {"type": "object"},
        },
    )
    for name in APPS:
        app = f.apps[name]
        conversation, _ = f.request(
            app["origin"], app["cookies"], "POST", "/v1/amadeus/conversations", {}
        )
        db, run = seed_source_run(f, conversation["id"])
        action, _ = f.request(
            app["origin"],
            app["cookies"],
            "POST",
            "/v1/amadeus/conversations/" + conversation["id"] + "/actions",
            {
                "tool_name": "tool_api:" + config["id"],
                "run_id": run,
                "arguments": {
                    "revision": config["revision"],
                    "input": {
                        "input": {
                            "application": name,
                            "id": 9007199254740993,
                            "whole": 1.0,
                        }
                    },
                },
            },
        )
        import sqlite3

        with sqlite3.connect(db) as c:
            c.execute(
                "UPDATE amadeus_runs SET status='waiting_approval' WHERE id=? AND active_owner_key IS NULL",
                (run,),
            )
        scenario = f.directory / (name + "-scenario.json")
        scenario.write_text(
            json.dumps({"conversation": conversation["id"], "action": action["id"]})
        )
        scenario.chmod(0o600)
        output = f.directory / (name + "-browser")
        result = subprocess.run(
            [
                "node",
                str(ROOT / "tests/integration/four-app-host/approved-integrations.mjs"),
                str(manifest),
                name,
                str(scenario),
                str(output),
            ],
            cwd=ROOT,
            check=False,
            env=os.environ.copy(),
            text=True,
            capture_output=True,
            timeout=90,
        )
        browser = json.loads((output / "browser.json").read_text())
        report["browsers"][name] = {"returncode": result.returncode, **browser}
        if result.returncode:
            raise RuntimeError(
                name + " approval page failed: " + browser.get("failure", "")
            )
        detail, _ = f.request(
            app["origin"],
            app["cookies"],
            "GET",
            "/v1/amadeus/conversations/" + conversation["id"],
        )
        saved = next(a for a in detail["actions"] if a["id"] == action["id"])
        assert saved["status"] == "completed" and saved["result"]["task_id"]
        assert len(received) == len(report["browsers"])
        assert b"9007199254740993" in received[-1] and b"1.0" in received[-1]
        assert json.loads(received[-1])["application"] == name
        report["checks"].append(
            name
            + ": browser decision and execution used one account-scoped HTTP attempt, exact bytes, persistent task, replay refused"
        )
    report["versions"] = json.loads((f.directory / "go-versions.json").read_text())
    report["web_versions"] = json.loads((f.directory / "web-versions.json").read_text())
    report["outbound_requests"] = len(received)
    report["passed"] = True
finally:
    server.shutdown()
    server.server_close()
    thread.join(timeout=3)
    for name in [*reversed(APPS), "_core"]:
        app = f.apps.get(name)
        if not app:
            continue
        control = app["control"]
        p = subprocess.run(
            [control["binary"], "stop", "--data-root", control["dataRoot"]],
            env=f.env,
            check=False,
            capture_output=True,
            text=True,
            timeout=45,
        )
        item = {"application": name, "returncode": p.returncode}
        if p.returncode == 0:
            item.update(
                {k: json.loads(p.stdout)[k] for k in ["running", "ready", "pid"]}
            )
        else:
            item["error"] = p.stderr[:500]
        report["cleanup"].append(item)
    f.close()
    report["directory"] = str(f.directory)
    (f.directory / "report.json").write_text(json.dumps(report, indent=2))
    (HERE / "latest-report.json").write_text(
        json.dumps({"report": str(f.directory / "report.json")})
    )
    print(
        json.dumps(
            {
                "report": str(f.directory / "report.json"),
                "checks": len(report["checks"]),
                "passed": report.get("passed", False),
            }
        )
    )
assert all(
    r["returncode"] == 0 and not r["running"] and r["pid"] == 0
    for r in report["cleanup"]
)
