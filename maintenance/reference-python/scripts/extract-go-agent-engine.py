"""Extract only CLI transports and pure contracts for the Go-owned agent host.

No archived application, HTTP server, task queue or database module is imported
or copied. SQL-backed OperationError imports are redirected to the original
standalone exception declaration. Parent package initializers are empty.
"""
import argparse
import ast
import hashlib
import json
from pathlib import Path

parser=argparse.ArgumentParser()
parser.add_argument("--source",required=True,type=Path)
args=parser.parse_args()
repository=Path(__file__).resolve().parents[1]
frozen=args.source.resolve()/"backend/studio"
maintained=repository/"maintenance/reference-python/dsh_core_worker/extracted"
target=repository/"engines/agent/fpl_agent_engine"
manifest={"authority":"Core maintained pure CLI transports, frozen contracts and public task SDK","files":[],"databases_opened":0}
sources=[]
for path in sorted((maintained/"host/agent_execution/cli").iterdir()):
    if path.suffix in {".py",".mjs"}:
        sources.append((path,path.relative_to(maintained),"core"))
for path in sorted((maintained/"contracts/agent_runtime").glob("*.py")):
    sources.append((path,path.relative_to(maintained),"core"))
for relative in ["contracts/amadeus/images.py","contracts/amadeus/tools.py","contracts/amadeus/instructions.py","runtime/tasks/blocking_io.py","runtime/operation_errors.py","host/agent_execution/cli/dialogue.py"]:
    sources.append((frozen/relative,Path(relative),"frozen"))
for path,relative,authority in sources:
    text=path.read_text()
    text=text.replace("dsh_core_worker.extracted.","fpl_agent_engine.")
    text=text.replace("studio.runtime.database.operation_receipts","fpl_agent_engine.runtime.operation_errors")
    text=text.replace("studio.","fpl_agent_engine.")
    if relative.as_posix()=="host/agent_execution/cli/dialogue.py":
        # The Go-owned adapter already supervises its children by an inherited
        # EOF pipe. Do not carry the old service's repo-root/watchdog launcher.
        tree=ast.parse(text)
        tree.body=[node for node in tree.body if not (isinstance(node,ast.ImportFrom) and node.module=="fpl_agent_engine.config.settings") and not (isinstance(node,ast.FunctionDef) and node.name=="watchdog")]
        tree.body.insert(0,ast.parse("def watchdog():\n    return ()\n").body[0])
        text=ast.unparse(tree)+"\n"
    if path.suffix==".py":
        for node in ast.walk(ast.parse(text)):
            names=[]
            if isinstance(node,ast.ImportFrom):names=[node.module or ""]
            elif isinstance(node,ast.Import):names=[n.name for n in node.names]
            if any(name.startswith(("sqlalchemy","fastapi","uvicorn","studio.","dsh_core_worker.")) or ".database." in name for name in names):
                raise ValueError("business/server dependency entered pure engine: "+str(relative))
    output=target/relative
    output.parent.mkdir(parents=True,exist_ok=True)
    output.write_text(text)
    for parent in [output.parent,*output.parent.parents]:
        if parent==target.parent:break
        init=parent/"__init__.py"
        if not init.exists():init.write_text("")
    manifest["files"].append({"authority":authority,"source":str(relative),"source_sha256":hashlib.sha256(path.read_bytes()).hexdigest(),"output":str(output.relative_to(repository/"engines/agent")),"output_sha256":hashlib.sha256(output.read_bytes()).hexdigest()})
# Keep the source-independent public task SDK beside this private engine. It is
# a client/protocol package, not the archived Python service or its dependencies.
sdk_source=args.source.resolve()/"sdk/python"
sdk_target=target.parent/"sdk"
for path in sorted((sdk_source/"src/future_props_lab").rglob("*")):
    if not path.is_file() or path.suffix not in {".py",".typed"}:continue
    if path.suffix==".py":
        for node in ast.walk(ast.parse(path.read_text())):
            names=[node.module or ""] if isinstance(node,ast.ImportFrom) else [entry.name for entry in node.names] if isinstance(node,ast.Import) else []
            if any(name.startswith(("sqlalchemy","fastapi","uvicorn","studio.","dsh_core_worker.")) for name in names):raise ValueError("server dependency entered task SDK")
    output=sdk_target/path.relative_to(sdk_source)
    output.parent.mkdir(parents=True,exist_ok=True);output.write_bytes(path.read_bytes())
    manifest["files"].append({"authority":"frozen-sdk","source":str(path.relative_to(args.source.resolve())),"source_sha256":hashlib.sha256(path.read_bytes()).hexdigest(),"output":str(output.relative_to(target.parent)),"output_sha256":hashlib.sha256(output.read_bytes()).hexdigest()})
for name in ["pyproject.toml","README.md"]:
    output=sdk_target/name;output.write_bytes((sdk_source/name).read_bytes())
    manifest["files"].append({"authority":"frozen-sdk","source":"sdk/python/"+name,"source_sha256":hashlib.sha256(output.read_bytes()).hexdigest(),"output":str(output.relative_to(target.parent)),"output_sha256":hashlib.sha256(output.read_bytes()).hexdigest()})
(target.parent/"source-manifest.json").write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+"\n")
for path in target.rglob("*.py"):
    for node in ast.walk(ast.parse(path.read_text())):
        if isinstance(node,ast.ImportFrom) and node.module and node.module.startswith("fpl_agent_engine."):
            relative=Path(*node.module.split(".")[1:])
            if not (target/relative).with_suffix(".py").exists() and not (target/relative/"__init__.py").exists():
                raise ValueError("engine contract closure missing: "+node.module)
print(json.dumps({"files":len(manifest["files"]),"databases_opened":0}))
