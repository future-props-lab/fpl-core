import json
import pytest
from fpl_core.operation_receipts import (KEY, MAX_BYTES, SESSION_KEY, SESSION_LIMIT, encode_result, decode_result, receipt_json_type, clear_session_results)


def test_exact_historical_bytes_and_checksum():
    raw = (' { "number":9007199254740993, "text":"' + '历史素材 <&> ' * 2000 + '" } ').encode()
    stored = encode_result(raw)
    assert len(stored) < len(raw) // 2
    assert decode_result(stored) == raw
    envelope = json.loads(stored)
    envelope[KEY]["sha256"] = '0' * 64
    with pytest.raises(ValueError):
        decode_result(json.dumps(envelope).encode())
    envelope[KEY]["bytes"] = MAX_BYTES + 1
    with pytest.raises(ValueError):
        decode_result(json.dumps(envelope).encode())


def test_legacy_and_pending_results_are_preserved():
    for raw in [b'{"state":"go_pending"}', b'{"value":true}', b'null']:
        assert decode_result(encode_result(raw)) == raw


def test_orm_adapter_keeps_application_dict_and_storage_envelope():
    codec = receipt_json_type()
    value = {"nodes": [{"text": "history" * 2000}], "revision": 9007199254740993}
    stored = codec.process_bind_param(value, None)
    assert SESSION_KEY in stored
    assert "nodes" not in str(stored)
    assert codec.process_result_value(stored, None) == value
    assert codec.process_result_value({"legacy": True}, None) == {"legacy": True}


def test_session_eviction_and_close_never_return_a_missing_old_result():
    from fastapi import HTTPException
    clear_session_results()
    codec = receipt_json_type()
    first = codec.process_bind_param({"title": "first"}, None)
    for n in range(SESSION_LIMIT):
        latest = codec.process_bind_param({"title": str(n)}, None)
    with pytest.raises(HTTPException) as caught:
        codec.process_result_value(first, None)
    assert caught.value.status_code == 410
    assert codec.process_result_value(latest, None) == {"title": str(SESSION_LIMIT - 1)}
    clear_session_results()
    with pytest.raises(HTTPException):
        codec.process_result_value(latest, None)


def test_orm_transaction_rollback_and_disk_storage(tmp_path):
    from fastapi import HTTPException
    from sqlalchemy import create_engine, String, text
    from sqlalchemy.orm import DeclarativeBase, Mapped, mapped_column, Session

    class Base(DeclarativeBase):
        pass

    class Receipt(Base):
        __tablename__ = "session_receipts"
        id: Mapped[str] = mapped_column(String, primary_key=True)
        result: Mapped[dict] = mapped_column(receipt_json_type())

    engine = create_engine("sqlite:///" + str(tmp_path / "receipt.db"))
    Base.metadata.create_all(engine)
    value = {"secret_result": "must only live in this session"}
    with Session(engine) as session:
        session.add(Receipt(id="rollback", result=value))
        session.flush()
        session.rollback()
    with Session(engine) as session:
        assert session.get(Receipt, "rollback") is None
        session.add(Receipt(id="committed", result=value))
        session.commit()
    with engine.connect() as connection:
        stored = json.loads(connection.execute(text("SELECT result FROM session_receipts")).scalar_one())
        assert SESSION_KEY in stored
        assert "secret_result" not in str(stored)
    with Session(engine) as session:
        assert session.get(Receipt, "committed").result == value
    clear_session_results()
    with Session(engine) as session:
        with pytest.raises(HTTPException) as caught:
            session.get(Receipt, "committed")
        assert caught.value.status_code == 410
    engine.dispose()
