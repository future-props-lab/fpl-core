"""Explicit, code-only extraction of the frozen independent assistant schema.

Reads Python literals with AST; never imports/starts the old service or opens a
business database. Pass the archived source repository explicitly.
"""
import argparse
import ast
import hashlib
import json
from pathlib import Path

parser=argparse.ArgumentParser()
parser.add_argument("--source",required=True,type=Path)
args=parser.parse_args()
source=args.source.resolve()
directory=source/"backend/studio/apps/amadeus/storage/migrations"
registry=ast.parse((directory/"registry.py").read_text())
sql={}
for path in sorted((directory/"versions").glob("v[0-9]*.py")):
    for node in ast.parse(path.read_text()).body:
        if isinstance(node,ast.Assign) and any(isinstance(t,ast.Name) and t.id=="SQL" for t in node.targets):
            sql[path.stem]=(ast.literal_eval(node.value),path)
aliases={}
for node in registry.body:
    if isinstance(node,ast.ImportFrom) and node.module and ".migrations.versions." in node.module:
        for name in node.names: aliases[name.asname or name.name]=node.module.split(".")[-1]
migrations=[]
manifest={"source":"python-baseline-2026-12-03","authority":"independent amadeus service; code literals only","files":{}}
for node in registry.body:
    if not isinstance(node,ast.Assign) or not any(isinstance(t,ast.Name) and t.id=="MIGRATIONS" for t in node.targets):continue
    for item in node.value.elts:
        if not isinstance(item,ast.Call) or not isinstance(item.func,ast.Name) or item.func.id!="Migration":raise ValueError("unexpected registry")
        identity=ast.literal_eval(item.args[0]);value,path=sql[aliases[item.args[1].id]]
        migrations.append({"id":identity,"sql":value})
        manifest["files"][str(path.relative_to(source))]=hashlib.sha256(path.read_bytes()).hexdigest()
if len(migrations)!=5:raise ValueError("unexpected frozen assistant registry")
path=directory/"registry.py";manifest["files"][str(path.relative_to(source))]=hashlib.sha256(path.read_bytes()).hexdigest()
target=Path(__file__).resolve().parents[1]/"internal/assistant"
target.mkdir(parents=True,exist_ok=True)
(target/"source-schema.json").write_text(json.dumps(migrations,ensure_ascii=False,indent=2)+"\n")
(target/"source-manifest.json").write_text(json.dumps(manifest,indent=2)+"\n")
print(json.dumps({"migrations":len(migrations),"databases_opened":0}))
