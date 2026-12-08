"""Frozen FPL page wire contracts, served and enforced by the independent Core."""

import json
from pathlib import Path

from jsonschema import Draft202012Validator

from .contracts import CoreError


def page_contract():
    contract = json.loads(Path(__file__).with_name("fpl_page_contract.json").read_text())
    # Adopt the maintained public schemas, instead of letting the frozen page
    # snapshot silently override new protocol kinds and SDK content contracts.
    from .contracts import AgentInput, Execution, HistoryMessage
    from .http_schemas import TaskOut
    from .extracted.contracts.agent_runtime.catalog import AgentOut
    from .extracted.contracts.model_service.schemas.model_service import (
        ProviderIn,
        ProviderOut,
        ModelEntryIn,
        ModelEntryOut,
    )

    schemas = contract["components"]["schemas"]

    for model in (
        AgentInput,
        Execution,
        HistoryMessage,
        TaskOut,
        AgentOut,
        ProviderIn,
        ProviderOut,
        ModelEntryIn,
        ModelEntryOut,
    ):
        schema = model.model_json_schema(ref_template="#/components/schemas/{model}")
        schemas.update(schema.pop("$defs", {}))
        schemas[model.__name__] = schema
    from typing import get_args
    from .extracted.contracts.agent_runtime.identifiers import AgentId

    for path in list(contract["paths"]):
        if "/realtime" in path:
            del contract["paths"][path]
    for path, operations in contract["paths"].items():
        if path.startswith("/v1/code-agents/"):
            for operation in operations.values():
                if not isinstance(operation, dict):
                    continue
                for parameter in operation.get("parameters", []):
                    if parameter.get("name") == "agent_id":
                        parameter["schema"]["enum"] = list(get_args(AgentId))
    return contract


def install_contract(app):
    original = app.openapi
    contract = page_contract()

    def openapi():
        schema = original()
        schema.setdefault("components", {}).setdefault("schemas", {}).update(
            contract["components"]["schemas"]
        )
        for path, operations in contract["paths"].items():
            schema["paths"].setdefault(path, {}).update(operations)
        schema["info"]["description"] = (
            "Core-owned local APIs and adopted FPL page contracts. Browser owner session required."
        )
        return schema

    app.openapi = openapi


def validate_page_input(path, method, body):
    contract = page_contract()
    operation = contract["paths"].get(path, {}).get(method.lower(), {})
    schema = (
        operation.get("requestBody", {})
        .get("content", {})
        .get("application/json", {})
        .get("schema")
    )
    if schema:
        validator = Draft202012Validator({**schema, "components": contract["components"]})
        if next(validator.iter_errors(body), None):
            raise CoreError("请求字段或参数不符合页面接口要求", "validation")
