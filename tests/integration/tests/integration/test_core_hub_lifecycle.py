"""Acceptance uses real packaged binaries, public APIs, and isolated synthetic content."""
import json
import os
from pathlib import Path
import subprocess
import time

import pytest

ROOT = Path(__file__).resolve().parents[2]


@pytest.mark.twp('unified-hub.lifecycle')
def test_core_hub_lifecycle(request):
    run = str(time.time_ns())
    output = ROOT / '.local/unified-hub-lifecycle' / run
    completed = subprocess.run(
        ['node', 'scripts/verify_core_hub_lifecycle.mjs'], cwd=ROOT,
        env={**os.environ, 'FPL_HUB_RUN': run}, capture_output=True, text=True, timeout=600,
    )
    try:
        evidence = request.getfixturevalue('twp_evidence')
    except pytest.FixtureLookupError:
        evidence = None
    if completed.returncode != 0 and evidence:
        for failure in output.glob('failure*'):
            evidence.attach(failure, mime='image/png' if failure.suffix == '.png' else 'text/plain')
    assert completed.returncode == 0, completed.stderr[-6000:]
    result = json.loads((output / 'result.json').read_text())
    assert result['passed']
    names = {step['name'] for step in result['steps']}
    assert {'source-backup', 'install', 'migrate', 'migration-replay', 'uninstall', 'reinstall-readback'} <= names
    if evidence is None:
        return
    for step in result['steps']:
        evidence.step(step['name'], json.dumps(step['detail'], ensure_ascii=False))
    evidence.attach(output / 'result.json', mime='application/json')
    evidence.attach(output / 'build-manifest.json', mime='application/json')
    for name in ['migrated-note.png', 'uninstalled-data-retained.png', 'reinstalled-note.png']:
        evidence.attach(output / name, mime='image/png')


@pytest.mark.twp('unified-hub.safety')
def test_core_hub_safety(request):
    output = ROOT / '.local/unified-hub-safety' / str(time.time_ns())
    output.mkdir(parents=True)
    commands = [
        ('core-task-scope', ROOT / 'repos/fpl-core', ['.runtime/worker-venv/bin/python', '-m', 'pytest', 'python/tests/test_application_lifecycle.py', '-q']),
        ('thought-save-barrier', ROOT / 'repos/thought-workshop', ['.runtime/venv/bin/python', '-m', 'pytest', 'tests/test_hub_lifecycle.py', '-q']),
        ('download-and-removal', ROOT / 'repos/fpl-core', ['node', '--test', 'tests/app-distribution.test.mjs', 'tests/hub-uninstall.test.mjs']),
    ]
    try:
        evidence = request.getfixturevalue('twp_evidence')
    except pytest.FixtureLookupError:
        evidence = None
    for name, cwd, command in commands:
        completed = subprocess.run(command, cwd=cwd, capture_output=True, text=True, timeout=120)
        log = output / (name + '.txt')
        log.write_text(completed.stdout + completed.stderr)
        if evidence:
            evidence.step(name, '提供方测试使用隔离状态；远端未知结果由测试夹具模拟。')
            evidence.attach(log, mime='text/plain')
        assert completed.returncode == 0, log.read_text()[-6000:]
