"""Generate initialization SQL and mutation DTOs from owned integration sources."""

import ast
import hashlib
import inspect
import json
from pathlib import Path

from dsh_core_worker.integrations import database
from dsh_core_worker.integrations.contracts import catalog
from dsh_core_worker.integrations.storage import (
    external_models,
    models,
    transfer_receipts,
)
from pydantic import BaseModel, ConfigDict, Field
from sqlalchemy.dialects.sqlite import dialect
from sqlalchemy.schema import CreateIndex, CreateTable

ROOT = Path(__file__).resolve().parents[1]


def main():
    # Resolve the actual ordered provider list rather than maintaining a second DDL list.
    tree = ast.parse(inspect.getsource(database))
    migration = next(
        node
        for node in ast.walk(tree)
        if isinstance(node, ast.AsyncFunctionDef) and node.name == "migrate"
    )
    declaration = next(
        node.value
        for node in ast.walk(migration)
        if isinstance(node, ast.Assign)
        and any(isinstance(t, ast.Name) and t.id == "tables" for t in node.targets)
    )
    assert isinstance(declaration, ast.ListComp)
    ordered = declaration.generators[0].iter
    assert isinstance(ordered, ast.Tuple)
    sql = []
    for name in ordered.elts:
        assert isinstance(name, ast.Name)
        providers = [
            getattr(module, name.id)
            for module in (models, external_models, transfer_receipts)
            if hasattr(module, name.id)
        ]
        assert len(providers) == 1
        table = providers[0].__table__
        sql.append(str(CreateTable(table).compile(dialect=dialect())))
        sql.extend(
            str(CreateIndex(index).compile(dialect=dialect()))
            for index in sorted(table.indexes, key=lambda index: index.name)
        )
    checksum = hashlib.sha256("\n".join(sql).encode()).hexdigest()
    target = ROOT / "internal/integrations/storage"
    target.mkdir(parents=True, exist_ok=True)
    (target / "source-schema.json").write_text(
        json.dumps(
            {"checksum": checksum, "statements": sql}, ensure_ascii=False, indent=2
        )
        + "\n"
    )
    # Extract the two declaration-only call models without importing the HTTP
    # router or maintaining a second list of coercion/default/extra rules.
    call_source = ROOT / "maintenance/reference-python/dsh_core_worker/integrations/transport/calls_http.py"
    call_models = {
        "BaseModel": BaseModel,
        "ConfigDict": ConfigDict,
        "Field": Field,
        "__name__": __name__,
    }
    declarations = [
        node
        for node in ast.parse(call_source.read_text()).body
        if isinstance(node, ast.ClassDef)
        and node.name in {"IntegrationCallIn", "McpCallIn"}
    ]
    assert len(declarations) == 2
    exec(  # noqa: S102 - compile only the owned declaration AST, not request input
        compile(
            ast.Module(body=declarations, type_ignores=[]), str(call_source), "exec"
        ),
        call_models,
    )
    definitions = {}
    for name in (
        "ToolApiCreateIn",
        "ToolApiUpdateIn",
        "ToolApiOut",
        "ToolApiValidateIn",
        "ToolApiValidationOut",
        "IntegrationCheckOut",
        "McpCreateIn",
        "McpUpdateIn",
        "McpOut",
        "McpToolOut",
        "McpValidationOut",
        "IntegrationCallIn",
        "McpCallIn",
        "SkillTagsIn",
        "SkillUpdateIn",
        "SkillOut",
    ):
        model = call_models[name] if name in call_models else getattr(catalog, name)
        schema = model.model_json_schema(ref_template="#/$defs/{model}")
        # Static defaults are generated explicitly for factories, just as for other Go DTOs.
        for key, field in model.model_fields.items():
            if field.default_factory is not None:
                schema["properties"][key]["default"] = field.default_factory()
        definitions.update(schema.pop("$defs", {}))
        definitions[name] = schema
    (target.parent / "mutation-schema.json").write_text(
        json.dumps({"$defs": definitions}, ensure_ascii=False, indent=2) + "\n"
    )


if __name__ == "__main__":
    main()
