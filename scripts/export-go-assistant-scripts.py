"""Export only the frozen script DTO declarations, without importing a service."""
import argparse
import ast
import hashlib
import json
from pathlib import Path

parser=argparse.ArgumentParser()
parser.add_argument('--source',required=True,type=Path)
args=parser.parse_args()
relative='backend/studio/contracts/amadeus/amadeus_native.py'
source=args.source.resolve()/relative
nodes=[]
for node in ast.parse(source.read_text()).body:
    if isinstance(node,ast.ImportFrom) and node.module in {'typing','uuid','pydantic'}:
        nodes.append(node)
    elif isinstance(node,ast.ClassDef) and node.name in {'PythonScript','ShellScript','ScriptScope','ScriptResult'}:
        nodes.append(node)
namespace={'__name__':'__script_contracts__'}
exec(compile(ast.Module(nodes,type_ignores=[]),str(source),'exec'),namespace)
definitions={}
for name in ('PythonScript','ShellScript','ScriptScope','ScriptResult'):
    model=namespace[name]
    model.model_rebuild(_types_namespace=namespace)
    schema=model.model_json_schema()
    definitions.update(schema.pop('$defs',{}))
    definitions[name]=schema
root=Path(__file__).resolve().parents[1]/'internal/assistant'
(root/'script-contracts.json').write_text(json.dumps({'$defs':definitions},ensure_ascii=False,indent=2)+'\n')
(root/'script-contract-manifest.json').write_text(json.dumps({'source':'python-baseline-2026-12-03','files':{relative:hashlib.sha256(source.read_bytes()).hexdigest()}},indent=2)+'\n')
