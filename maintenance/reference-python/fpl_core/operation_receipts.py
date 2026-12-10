"""Session-only editing result bodies; durable markers prevent duplicate execution."""
import base64
import gzip
import hashlib
import json
import zlib
import threading
import uuid
from collections import OrderedDict

KEY = "__fpl_receipt_gzip_v1__"
MAX_BYTES = 64 << 20


def encode_result(raw: bytes) -> bytes:
    if len(raw) > MAX_BYTES:
        raise ValueError("Oversized operation result")
    value = json.loads(raw)
    if isinstance(value, dict) and KEY in value:
        raise ValueError("Reserved operation result field")
    if len(raw) < 4096:
        return raw
    envelope = {KEY: {"bytes": len(raw), "sha256": hashlib.sha256(raw).hexdigest(),
                      "data": base64.b64encode(gzip.compress(raw, compresslevel=1, mtime=0)).decode()}}
    stored = json.dumps(envelope, separators=(",", ":")).encode()
    return stored if len(stored) * 5 < len(raw) * 4 else raw


def decode_result(raw: bytes) -> bytes:
    if len(raw) > MAX_BYTES:
        raise ValueError("Oversized stored operation result")
    value = json.loads(raw)
    if not isinstance(value, dict) or KEY not in value:
        return raw
    envelope = value[KEY]
    if (len(value) != 1 or not isinstance(envelope, dict)
            or set(envelope) != {"bytes", "sha256", "data"}
            or type(envelope["bytes"]) is not int or not 0 < envelope["bytes"] <= MAX_BYTES):
        raise ValueError("Invalid compressed operation result")
    decoder = zlib.decompressobj(16 + zlib.MAX_WBITS)
    payload = base64.b64decode(envelope["data"], validate=True)
    decoded = decoder.decompress(payload, envelope["bytes"] + 1)
    if (len(decoded) != envelope["bytes"] or not decoder.eof or decoder.unused_data
            or hashlib.sha256(decoded).hexdigest() != envelope["sha256"]):
        raise ValueError("Operation result integrity failure")
    result = json.loads(decoded)
    if isinstance(result, dict) and KEY in result:
        raise ValueError("Nested operation result envelope")
    return decoded



SESSION_KEY = "__fpl_go_receipt__"
SESSION_LIMIT = 100
SESSION_BYTES = 64 << 20
_session_results = OrderedDict()
_session_lock = threading.RLock()


def clear_session_results():
    with _session_lock:
        _session_results.clear()


def store_session_result(value):
    raw = json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode()
    if isinstance(value, dict) and SESSION_KEY in value:
        raise ValueError("Reserved operation result field")
    stored = encode_result(raw)
    digest = hashlib.sha256(raw).hexdigest()
    token = uuid.uuid4().hex
    with _session_lock:
        _session_results[token] = (digest, stored)
        size = sum(len(v[1]) for v in _session_results.values())
        while len(_session_results) > SESSION_LIMIT or size > SESSION_BYTES:
            _, (_, removed) = _session_results.popitem(last=False)
            size -= len(removed)
    return {SESSION_KEY: {"schema_version": 2, "state": "completed",
                          "result_sha256": digest, "cache_token": token}}


def resolve_session_result(value):
    if not isinstance(value, dict) or SESSION_KEY not in value:
        return json.loads(decode_result(json.dumps(value).encode()))
    marker = value[SESSION_KEY]
    if not isinstance(marker, dict) or marker.get("schema_version") != 2:
        return value
    if marker.get("state") != "completed" or len(value) != 1:
        raise ValueError("Invalid session result marker")
    with _session_lock:
        entry = _session_results.get(marker.get("cache_token"))
    if entry is None:
        from fastapi import HTTPException
        raise HTTPException(410, {"code": "operation_result_expired",
                                  "detail": "此操作已经完成，本次会话的结果已清理；请重新读取当前项目，原操作不会重复执行"})
    digest, stored = entry
    raw = decode_result(stored)
    if digest != marker.get("result_sha256") or hashlib.sha256(raw).hexdigest() != digest:
        raise ValueError("Session operation result integrity failure")
    return json.loads(raw)


def receipt_json_type():
    from sqlalchemy import JSON
    from sqlalchemy.types import TypeDecorator

    class ReceiptJSON(TypeDecorator):
        impl = JSON
        cache_ok = True

        def process_bind_param(self, value, dialect):
            return store_session_result(value)

        def process_result_value(self, value, dialect):
            return resolve_session_result(value)

    return ReceiptJSON()
