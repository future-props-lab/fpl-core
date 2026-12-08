"""Retiring a pending local model preserves the original task and files."""

import json
from dsh_core_worker.contracts import Execution
from dsh_core_worker.standard_retirement import retire
from dsh_core_worker.store import Store


def test_retirement_precedes_recovery_and_preserves_model_files(tmp_path):
    store = Store(tmp_path / "state")
    try:
        original = Execution(
            request_id="original",
            application_id="core",
            kind="local",
            model="qwen3-tts-0.6b-base",
            capability="speech_synthesis",
            prompt="保留原始输入",
        )
        task, _ = store.admit(
            original,
            {
                "kind": "local",
                "model": "qwen3-tts-0.6b-base",
                "historical_extension": {"keep": True},
            },
        )
        task = store.update(
            task["id"],
            status="processing",
            text="已收到的部分文本",
            result={"resources": [], "original_marker": "kept"},
        )
        root = store.root / "local-models" / "qwen3-tts-0.6b-base"
        root.mkdir(parents=True)
        weight = root / "weights.bin"
        weight.write_bytes(b"untouched-model-weights")
        scratch = store.root / "tasks" / task["id"]
        scratch.mkdir(parents=True)
        candidate = scratch / "original.wav"
        candidate.write_bytes(b"received-original-output")
        store.save_config("credential:old", "existing-account-ciphertext", 0)
        store.save_config("local", {"enabled": ["qwen3-tts-0.6b-base"]}, 0)
        store.save_config("connections", [{"id": "legacy", "kind": "local_qwen_tts"}], 0)
        retire(store)
        retire(store)
        restored = store.task(task["id"])
        assert restored["status"] == "interrupted"
        assert restored["error"]["code"] == "connection_retired"
        assert restored["request"] == task["request"]
        assert restored["connection"] == task["connection"]
        assert restored["result"] == task["result"] and restored["text"] == task["text"]
        assert weight.read_bytes() == b"untouched-model-weights"
        assert candidate.read_bytes() == b"received-original-output"
        assert store.config("credential:old")["value"] == "existing-account-ciphertext"
        assert store.config("connections")["value"] == []
        archives = store.db.execute(
            "SELECT value FROM configs WHERE id LIKE 'retired-standard-v1:%'"
        ).fetchall()
        assert len(archives) == 1
        assert json.loads(archives[0][0])["configs"]["local"]["value"]["enabled"] == [
            "qwen3-tts-0.6b-base"
        ]
    finally:
        store.close()
