"""Retire private model execution without uninstalling or discarding evidence."""

import hashlib
import json

from .store import TERMINAL, encode

KINDS = frozenset(
    {
        "anthropic",
        "volcengine_image",
        "volcengine_video",
        "zealman_video",
        "autodl_video",
        "local_qwen_tts",
        "local_zonos_tts",
        "local_relayvsr",
        "local_ffmpeg",
    }
)
MODEL_IDS = frozenset(
    {
        "qwen3-tts-0.6b-base",
        "qwen3-tts-1.7b-base",
        "zonos3-mini",
        "relayvsr-x2-int8",
        "ffmpeg-video-sharpen",
    }
)
ERROR = {
    "code": "connection_retired",
    "message": "此接入已退役，请使用兼容协议服务；模型文件和历史任务保留",
}


def retired_task(task):
    request = task.get("request", {})
    connection = task.get("connection", {})
    return (
        connection.get("kind") in KINDS
        or (
            connection.get("kind") in {"local", "local_management"}
            or request.get("kind") == "local"
        )
        and request.get("model") in MODEL_IDS
    )


def retire(store):
    """Archive encrypted config in-account, then remove only executable routing.

    Runs before recovery. No model files, secrets, original task snapshots or
    imported results are removed, and no installer or model process is invoked.
    """
    store.db.execute("BEGIN IMMEDIATE")
    try:
        states = {
            key: store.config(key, default)
            for key, default in (
                ("catalog", {}),
                ("connections", []),
                ("defaults", {}),
                ("local", {"enabled": []}),
            )
        }
        providers = states["catalog"]["value"].get("providers", [])
        retired = {p["id"] for p in providers if p.get("kind") in KINDS}
        model_ids = {m["id"] for p in providers if p["id"] in retired for m in p.get("models", [])}
        changed = (
            bool(retired)
            or any(p.get("kind") in KINDS for p in states["connections"]["value"])
            or bool(set(states["local"]["value"].get("enabled", [])) & MODEL_IDS)
        )
        if changed:
            snapshot = {"version": 1, "configs": states}
            raw = encode(snapshot)
            key = "retired-standard-v1:" + hashlib.sha256(raw.encode()).hexdigest()
            store.db.execute("INSERT OR IGNORE INTO configs VALUES (?,?,?)", (key, 1, raw))
            updates = {k: json.loads(encode(v["value"])) for k, v in states.items()}
            updates["catalog"]["providers"] = [
                p for p in updates["catalog"].get("providers", []) if p["id"] not in retired
            ]
            updates["catalog"]["default_model_ids"] = {
                k: v
                for k, v in updates["catalog"].get("default_model_ids", {}).items()
                if v not in model_ids
            }
            updates["connections"] = [
                p for p in updates["connections"] if p.get("kind") not in KINDS
            ]
            updates["defaults"] = {
                k: v
                for k, v in updates["defaults"].items()
                if v.get("connection_id") not in retired and v.get("kind") != "local"
            }
            updates["local"]["enabled"] = [
                v for v in updates["local"].get("enabled", []) if v not in MODEL_IDS
            ]
            for key, value in updates.items():
                if value != states[key]["value"]:
                    store.db.execute(
                        "INSERT INTO configs VALUES (?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,value=excluded.value",
                        (key, states[key]["revision"] + 1, encode(value)),
                    )
        for row in store.db.execute("SELECT value FROM tasks").fetchall():
            task = json.loads(row[0])
            if retired_task(task) and task["status"] not in TERMINAL:
                store.update(task["id"], status="interrupted", error=ERROR)
        store.db.execute("COMMIT")
    except BaseException:
        store.db.execute("ROLLBACK")
        raise
