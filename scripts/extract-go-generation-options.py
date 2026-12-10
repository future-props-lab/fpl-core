"""Export credential-free maintained Source options, never load application state."""
import hashlib
import json
import sys
from pathlib import Path

import pydantic

ROOT = Path(__file__).resolve().parents[1]
if sys.version_info[:3] != (3, 13, 15) or pydantic.__version__ != "2.14.4":
    raise SystemExit("Use pinned Python 3.13.15 / Pydantic 2.14.4")
sys.path.insert(0, str(ROOT / "maintenance/reference-python"))
from dsh_core_worker.generation_catalog import generation_options
from dsh_core_worker.extracted.apps.model_service.providers import (
    autodl_workflows, zealman_workflows, volcengine_image,
)

kinds = {
    "volcengine_image": [volcengine_image.SEEDREAM_MODEL],
    "autodl_video": sorted(autodl_workflows.WORKFLOWS),
    "zealman_video": sorted(zealman_workflows.WORKFLOWS),
}
rows = {}
for kind, models in kinds.items():
    for model in models:
        options = []
        for configured in [False, True]:
            provider = {"id": "synthetic-provider", "name": "Synthetic provider",
                        "kind": kind, "enabled": True,
                        "models": [{"id": "synthetic-model", "slug": model, "label": "",
                                    "description": "", "enabled": True,
                                    "capabilities": ["image_generation" if kind == "volcengine_image" else "video_generation"]}]}
            option = generation_options([provider], upload_configured=configured)["models"]
            if len(option) != 1:
                raise ValueError("Missing Source generation option")
            template = option[0]
            for field in ["id", "provider_id", "provider_name", "provider_kind", "slug", "label", "description"]:
                template.pop(field)
            options.append(template)
        rows.setdefault(kind, {})[model] = options
sources = ["generation_catalog.py", "extracted/apps/model_service/providers/autodl_workflows.py",
           "extracted/apps/model_service/providers/seedance_parameters.py",
           "extracted/apps/model_service/providers/volcengine_image.py",
           "extracted/apps/model_service/providers/zealman_workflows.py",
           "extracted/contracts/model_service/schemas/video_capabilities.py",
           "extracted/contracts/model_service/workflow_video.py"]
provenance = {"maintenance/reference-python/dsh_core_worker/" + p: hashlib.sha256((ROOT / "maintenance/reference-python/dsh_core_worker" / p).read_bytes()).hexdigest() for p in sources}
value = {"python": "3.13.15", "pydantic": "2.14.4", "source_sha256": provenance,
         "generator_sha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest(), "templates": rows}
data = json.dumps(value, ensure_ascii=False, indent=2) + "\n"
target = ROOT / "internal/generationcatalog/options.json"
if "--check" in sys.argv:
    if target.read_text() != data:
        raise SystemExit("Source generation options changed")
else:
    target.write_text(data)
print(json.dumps({"models": sum(map(len, rows.values())), "upload_states": 2}))
