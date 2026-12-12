"""Extract only verified test identities. Raw Go output never belongs in a receipt."""

import json
from pathlib import Path
import re
import subprocess
import tempfile

from acceptance_paths import ROOT
from go_environment import isolated_go


def validate_targets(targets):
    if not targets or any(not names or any(not re.fullmatch(r"Test[A-Za-z0-9_]+", name)
                                          for name in names) for names in targets.values()):
        raise ValueError("Go 验收需为每个包明确指定顶层测试。")


def verified_tests(result, targets):
    validate_targets(targets)
    if result.returncode:
        raise RuntimeError(f"Go 验收失败（退出码 {result.returncode}），请在组合目录单独复查指定用例。")
    passed = set()
    for line in result.stdout.splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            raise RuntimeError("Go 验收输出不是 JSON 事件流。") from None
        action = event["Action"]
        if action in ("fail", "skip", "build-fail"):
            raise RuntimeError("Go 验收存在失败或跳过的项目。")
        if action == "pass":
            passed.add((event["Package"], event.get("Test")))
    for package, names in targets.items():
        for name in (*names, None):
            if (package, name) not in passed:
                raise RuntimeError(f"未收到通过事件 {package} {name or '(包)'}")
    return [{"package": package, "test": name, "status": "pass"}
            for package, names in targets.items() for name in names]


def run_go_checks(targets, *, all_tests=False, engines=None):
    """Run full packages or named checks. Always require the selected top-level passes."""
    validate_targets(targets)
    with tempfile.TemporaryDirectory(prefix="fpl-go-") as home:
        go, env = isolated_go(ROOT, home)
        if engines:
            for key in ("FPL_VIDEO_ENGINE_PYTHON", "FPL_VIDEO_ENGINE_TOOL_DIRECTORY",
                        "FPL_MEDIA_ENGINE_TOOL_DIRECTORY"):
                if key in engines:
                    env[key] = engines[key]
        command = [go, "test", "-count=1", "-json"]
        if not all_tests:
            names = "|".join(name for tests in targets.values() for name in tests)
            command.extend(["-run", f"^({names})$"])
        result = subprocess.run(
            [*command, *targets], cwd=ROOT, env=env, capture_output=True, timeout=240,
        )
    return verified_tests(result, targets)


def attach_go_receipt(evidence, case, tests):
    parent = ROOT / ".local/current-go-boundaries"
    parent.mkdir(parents=True, exist_ok=True)
    receipt = Path(tempfile.mkdtemp(dir=parent)) / f"{case}.json"
    receipt.write_text(json.dumps({"case": case, "fixture": "synthetic", "tests": tests}, indent=2))
    evidence.attach(receipt, mime="application/json")
