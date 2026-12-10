"""Maintenance-only stdlib extraction of pure source contracts; no backend imports.

Run with Python 3.13 or newer. It reads only the named source files,
never configuration, credentials, data, provider endpoints or production services.
"""
import ast
import copy
import hashlib
import json
from pathlib import Path
import sys
import types

ROOT = Path(__file__).resolve().parents[3]
SOURCE = ROOT / "maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers"

class Caps:
    seed_maximum = 999999999999999
    def __init__(self, **kw):
        self.__dict__.update(kw)

def load(name):
    path = SOURCE / (name + ".py")
    tree = ast.parse(path.read_text())
    tree.body = [n for n in tree.body if not (
        isinstance(n, ast.ImportFrom) and (n.module or "").startswith("dsh_core_worker")
    )]
    module = types.ModuleType(name)
    module.VideoCapabilitiesOut = Caps
    sys.modules[name] = module
    exec(compile(tree, str(path), "exec"), module.__dict__)
    return module

a, z = load("autodl_workflows"), load("zealman_workflows")
vectors = []
def add(kind, model, payload, name):
    value = copy.deepcopy(payload)
    try:
        normalized = (a.normalize_request(model, value, explicit_fields=set(value))
                      if kind == "autodl_video" else z.normalize_request(model, value, set(value)))
        refs = []
        for field, media, role in (("first_frame_asset_id", "image", "first_frame"),
                                  ("last_frame_asset_id", "image", "last_frame")):
            if value.get(field):
                refs.append(dict(id=value[field], kind=media, role=role, mime="image/png", size=4, value="https://fixture.example/" + value[field]))
        for field, media, mime in (("reference_asset_ids", "image", "image/png"), ("audio_asset_ids", "audio", "audio/wav"), ("video_asset_ids", "video", "video/mp4")):
            for id in value.get(field, []):
                refs.append(dict(id=id, kind=media, role="", mime=mime, size=4, value="https://fixture.example/"+id if kind=="autodl_video" else "uploaded/"+id))
        if kind == "autodl_video":
            content = [{"type": r["kind"], "url" if r["kind"]=="image" else r["kind"]+"_url":r["value"], "role":r["role"]} for r in refs]
            wire = a.prepare_payload(model, normalized, content)
        else:
            reference_names = {k:[r["value"] for r in refs if r["kind"]==k] for k in ("image", "audio", "video")}
            wire = dict(workflow_id=model,input_values=z.prepare_input_values(model, normalized, reference_names),source="api",client_id="fpl-fixture")
        vectors.append(dict(name=name,kind=kind,model=model,payload=payload,valid=True,wire=wire,references=refs))
    except (ValueError, KeyError, TypeError):
        vectors.append(dict(name=name,kind=kind,model=model,payload=payload,valid=False))

for model, w in a.WORKFLOWS.items():
    payload = dict(mode=w.mode,prompt="中文场景" if w.prompt else "",duration=w.default_duration or 5,
                   reference_asset_ids=["image"+str(i) for i in range(w.images_min)],
                   audio_asset_ids=["audio"+str(i) for i in range(w.audio_min)],
                   video_asset_ids=["video"] if w.video_required else [],workflow_parameters={})
    if w.mode == "frames":
        payload.update(reference_asset_ids=[],first_frame_asset_id="first",last_frame_asset_id="last")
    if w.images_min == 0 and w.audio_max:
        payload.update(mode="text")
    if w.seed_min is not None:
        payload["workflow_parameters"]["seed"] = 17
    add("autodl_video",model,payload,model+"/default")
    for field,value,label in [("duration",w.duration_min,"min"),("duration",w.duration_max,"max"),("duration",w.duration_min-1,"under"),("duration",w.duration_max+1,"over"),("watermark",False,"watermark"),("generate_audio",False,"audioflag"),("resolution","bogus","resolution"),("workflow_parameters",{"bogus":1},"params"),("mode","frames" if w.mode!="frames" else "reference","mode")]:
        changed=copy.deepcopy(payload);changed[field]=value
        add("autodl_video",model,changed,model+"/"+label)
    if w.seed_min is not None:
        for seed in (w.seed_min,999999999999999,1000000000000000,-1,True):
            changed=copy.deepcopy(payload);changed["workflow_parameters"]={"seed":seed}
            add("autodl_video",model,changed,model+"/seed/"+str(seed))
    if w.square:
        changed=copy.deepcopy(payload);changed["ratio"]="1:1"
        add("autodl_video",model,changed,model+"/square")
    if "960p" in w.resolutions:
        for ratio in ("9:16","16:9"):
            changed=copy.deepcopy(payload);changed.update(resolution="960p",ratio=ratio)
            add("autodl_video",model,changed,model+"/960/"+ratio)
for model in z.WORKFLOWS:
    p=dict(mode="reference",prompt="中文场景",duration=5,reference_asset_ids=["image"],audio_asset_ids=["audio"],workflow_parameters={"seed":1125899906842624} if model==z.U06 else {})
    add("zealman_video",model,p,model+"/default")
    for field,value,label in [("duration",4,"min"),("duration",15,"max"),("duration",3,"under"),("duration",16,"over"),("watermark",False,"watermark"),("resolution","720p","resolution"),("workflow_parameters",{"unknown":None},"unknownnull"),("workflow_parameters",{"seed":True},"boolseed"),("video_asset_ids",["video"],"video")]:
        c=copy.deepcopy(p);c[field]=value;add("zealman_video",model,c,model+"/"+label)
    for values in ({"width":256,"height":2048,"seed":17},{"width":257,"seed":17},{"megapixels":0.1,"upscale_factor":2},{"megapixels":2.1},{"width":None,"height":None,"seed":None,"megapixels":0.9}):
        # Never invoke source randomness: fill U06's seed before extraction.
        if model==z.U06 and values.get("seed") is None: values={**values,"seed":17}
        c=copy.deepcopy(p);c["workflow_parameters"]=values;add("zealman_video",model,c,model+"/parameters/"+str(len(vectors)))

output=dict(source_sha256={name:hashlib.sha256((SOURCE/name).read_bytes()).hexdigest() for name in ("autodl_workflows.py","zealman_workflows.py")}, vectors=vectors)
Path(__file__).with_name("source_vectors.json").write_text(json.dumps(output,ensure_ascii=False,indent=2)+"\n")
print("source vectors:",len(vectors))
