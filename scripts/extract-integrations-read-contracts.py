"""Generate native read projections from Core's own canonical Python DTOs."""

import json
from pathlib import Path
from dsh_core_worker.integrations.contracts import catalog

root = Path(__file__).resolve().parents[1]
definitions = {}
for name in [
    "ToolApiCatalogOut",
    "McpCatalogOut",
    "SkillCatalogOut",
    "ValidationAttemptListOut",
]:
    schema = getattr(catalog, name).model_json_schema(ref_template="#/$defs/{model}")
    definitions.update(schema.pop("$defs", {}))
    definitions[name] = schema
(root / "internal/integrationsui/read-schema.json").write_text(
    json.dumps({"$defs": definitions}, ensure_ascii=False, indent=2) + "\n"
)

# Use the provider's explicit migration, not a second hand-written schema list.
import asyncio
import sqlite3
import tempfile
from dsh_core_worker.integrations.database import Database


async def legacy_checksum():
    temporary = root / ".local"
    temporary.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(
        prefix="integration-schema-", dir=temporary
    ) as directory:
        database = Database(directory)
        try:
            await database.migrate()
            from datetime import datetime, timezone
            from dsh_core_worker.integrations.storage.models import (
                ToolApiIntegration,
                McpIntegration,
                McpDiscoveredTool,
                SkillIntegration,
                SkillVersion,
                IntegrationCheck,
            )

            from dsh_core_worker.integrations.storage.transfer_receipts import (
                TransferReceipt,
            )

            stamp = datetime(2026, 1, 2, 3, 4, 5, 123456, timezone.utc)
            common = dict(
                owner_user_id="local-owner", created_at=stamp, updated_at=stamp
            )
            async with database.sessions() as session:
                session.add_all(
                    [
                        ToolApiIntegration(
                            id="tool",
                            name="Synthetic tool",
                            method="POST",
                            url="https://example.invalid/tool",
                            secret_ciphertext="CIPHERTEXT_NEVER_PUBLIC",
                            sensitive_result=True,
                            status="failed",
                            status_message="PRIVATE_REMOTE_DETAIL",
                            **common,
                        ),
                        ToolApiIntegration(
                            id="foreign",
                            name="Foreign owner excluded",
                            method="GET",
                            url="https://example.invalid/foreign",
                            owner_user_id="another-owner",
                            created_at=stamp,
                            updated_at=stamp,
                        ),
                        McpIntegration(
                            id="mcp",
                            name="Synthetic MCP",
                            transport="stdio",
                            command="synthetic-no-execution",
                            arguments=["--inspect"],
                            headers_ciphertext="PRIVATE_HEADERS",
                            header_keys=["X-Key"],
                            bearer_ciphertext="PRIVATE_BEARER",
                            environment_ciphertext="PRIVATE_ENV",
                            environment_keys=["SAMPLE_KEY"],
                            status="healthy",
                            **common,
                        ),
                        SkillIntegration(id="skill", name="Synthetic skill", **common),
                    ]
                )
                await session.flush()
                session.add_all(
                    [
                        McpDiscoveredTool(
                            id="mcp-tool",
                            server_id="mcp",
                            name="sample",
                            updated_at=stamp,
                        ),
                        SkillVersion(
                            id="version",
                            skill_id="skill",
                            version="v1",
                            name="Synthetic skill",
                            storage_path="PRIVATE_STORAGE",
                            content_sha256="0" * 64,
                            file_count=1,
                            expanded_bytes=1,
                            created_at=stamp,
                        ),
                        IntegrationCheck(
                            id="check",
                            owner_user_id="local-owner",
                            resource_kind="tool_api",
                            resource_id="tool",
                            resource_name="Synthetic tool",
                            ok=False,
                            status_code=500,
                            latency_ms=7,
                            summary="Redacted failure",
                            created_at=stamp,
                        ),
                    ]
                )
                session.add(
                    TransferReceipt(
                        id="resource-library:synthetic",
                        created_at=stamp,
                        result={
                            "id": "synthetic",
                            "source_id": "removed-source",
                            "repository": "example/synthetic",
                            "revision": "a" * 40,
                            "resource_id": "synthetic.skill",
                            "digest": "b" * 64,
                            "created_at": stamp.isoformat(),
                            "resources": [
                                {
                                    "key": "skill",
                                    "resource_id": "synthetic.skill",
                                    "targets": [
                                        "视觉创作工坊",
                                        "视频剪辑工坊",
                                        "演示工坊",
                                        "思绪工坊",
                                    ],
                                    "version": "1.0.0",
                                    "digest": "b" * 64,
                                    "kind": "skills",
                                    "name": "Synthetic skill",
                                    "integration_id": "skill",
                                    "enabled": False,
                                }
                            ],
                        },
                    )
                )
                await session.commit()
        finally:
            await database.close()
        with sqlite3.connect(Path(directory) / "integrations.sqlite3") as connection:
            fixture = root / "internal/taskstore/testdata/integrations-read.sql"
            fixture.write_text(
                "-- Generated synthetic rows through canonical Core Database/ORM. No execution.\nPRAGMA foreign_keys=OFF;\n"
                + "\n".join(connection.iterdump())
                + "\nPRAGMA foreign_keys=ON;\n"
            )
            return connection.execute(
                "SELECT checksum FROM integration_migrations WHERE version=1"
            ).fetchone()[0]


checksum = asyncio.run(legacy_checksum())
(root / "internal/taskstore/integrations_ui_schema.go").write_text(
    'package taskstore\n\n// Generated from Core integration Database.migrate; reads never create or upgrade this store.\nconst legacyIntegrationsChecksum = "'
    + checksum
    + '"\n'
)
