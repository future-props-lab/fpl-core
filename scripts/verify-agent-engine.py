"""Validate the maintained isolated engine closure without importing frozen services."""
import ast,hashlib,json
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]/'engines/agent'
manifest=json.loads((ROOT/'source-manifest.json').read_text())
for entry in manifest['files']:
    path=ROOT/entry['output']
    if not path.is_relative_to(ROOT) or not path.is_file():raise ValueError('Missing engine source output')
    if hashlib.sha256(path.read_bytes()).hexdigest()!=entry['output_sha256']:raise ValueError('Engine provenance differs: '+entry['output'])
for path in ROOT.rglob('*.py'):
    if any(part in {'.venv','__pycache__'} for part in path.relative_to(ROOT).parts):continue
    for node in ast.walk(ast.parse(path.read_text())):
        names=[node.module or ''] if isinstance(node,ast.ImportFrom) else [item.name for item in node.names] if isinstance(node,ast.Import) else []
        if any(name.startswith(('dsh_core_worker','studio.','fastapi','uvicorn','sqlalchemy')) for name in names):raise ValueError('Retired business dependency entered engine: '+str(path))
print(json.dumps({'verified_outputs':len(manifest['files']),'retired_business_imports':0}))
