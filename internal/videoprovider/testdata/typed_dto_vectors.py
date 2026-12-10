# Maintenance only: run with the exact Python/Pydantic versions in python/uv.lock.
# Executes the actual typed DTO and pure Source workflow functions; no backend
# import, HTTP, credentials, task store or runtime service is initialized.
import ast
import asyncio
import hashlib
import json
import sys
import types
from pathlib import Path
import pydantic

ROOT = Path(__file__).resolve().parents[3]
SCHEMA = ROOT / 'maintenance/reference-python/dsh_core_worker/extracted/contracts/model_service'
PROVIDERS = ROOT / 'maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers'
evidence = {}
def load(name, path, extra=None):
    raw = path.read_bytes()
    evidence[str(path.relative_to(ROOT))] = hashlib.sha256(raw).hexdigest()
    tree = ast.parse(raw)
    tree.body = [n for n in tree.body if not (isinstance(n, ast.ImportFrom) and (n.module or '').startswith('dsh_core_worker'))]
    module = types.ModuleType(name)
    module.__dict__.update(extra or {})
    sys.modules[name] = module
    exec(compile(tree, str(path), 'exec'), module.__dict__)
    return module

w = load('audit_workflow', SCHEMA / 'workflow_video.py')
dto = load('audit_generation', SCHEMA / 'generation_tasks.py', {'WorkflowVideoParameters': w.WorkflowVideoParameters})
caps = load('audit_caps', SCHEMA / 'schemas/video_capabilities.py')
a = load('audit_autodl', PROVIDERS / 'autodl_workflows.py', {'VideoCapabilitiesOut': caps.VideoCapabilitiesOut})
z = load('audit_zealman', PROVIDERS / 'zealman_workflows.py')
a.secrets = types.SimpleNamespace(randbelow=lambda n: 41)
z.secrets = types.SimpleNamespace(randbelow=lambda n: 42)
seedance = load('audit_seedance', PROVIDERS / 'seedance_parameters.py', {'VideoCapabilitiesOut': caps.VideoCapabilitiesOut, 'autodl_capabilities': a.capabilities, 'normalize_autodl_request': a.normalize_request})
class Validation(ValueError):
    def __init__(self, message, **kwargs): super().__init__(message)
image_path = PROVIDERS / 'volcengine_image.py'
image_raw = image_path.read_bytes()
evidence[str(image_path.relative_to(ROOT))] = hashlib.sha256(image_raw).hexdigest()
image_sizes = next(ast.literal_eval(n.value) for n in ast.parse(image_raw).body if isinstance(n, ast.Assign) and any(isinstance(t, ast.Name) and t.id=='SEEDREAM_SIZES' for t in n.targets))
visual = load('audit_visual', PROVIDERS.parent / 'generation/visual_payload.py', {
 'ImageGenerationTaskCreateIn': dto.ImageGenerationTaskCreateIn,
 'VideoGenerationTaskCreateIn': dto.VideoGenerationTaskCreateIn,
 'AudioGenerationTaskCreateIn': dto.AudioGenerationTaskCreateIn,
 'VisualGenerationValidationError': Validation,
 'autodl_workflows': a, 'normalize_video_parameters': seedance.normalize_video_parameters,
 'normalize_request': z.normalize_request, 'WORKFLOW_MIME_TYPES': z.REFERENCE_MIME_TYPES,
 'SEEDREAM_SIZES': image_sizes,
})
adapter = pydantic.TypeAdapter(dto.GenerationTaskCreateIn)
async def reference(*args, **kwargs):
    return types.SimpleNamespace(mime_type='image/png', media_kind='image', byte_size=3, original_filename='synthetic.png')
async def unused(*args, **kwargs): pass

cases = []
def add(kind, model, field, literal, base, label):
    raw = dict(base)
    value = json.loads(literal)
    if field.startswith('workflow_parameters.'):
        raw['workflow_parameters'] = dict(raw.get('workflow_parameters', {}))
        raw['workflow_parameters'][field.split('.')[1]] = value
    else: raw[field] = value
    # Preserve the actual user's number spelling for the independent Go probe.
    marker='__RAW_VALUE__'
    encoded = dict(base)
    if field.startswith('workflow_parameters.'):
        encoded['workflow_parameters'] = dict(encoded.get('workflow_parameters', {}))
        encoded['workflow_parameters'][field.split('.')[1]] = marker
    else: encoded[field] = marker
    input_json=json.dumps(encoded,ensure_ascii=False,separators=(',',':')).replace('"'+marker+'"',literal)
    result = dict(label=label,kind=kind,model=model,input_json=input_json,dto_accepted=False,source_accepted=False)
    try:
        body=adapter.validate_python(json.loads(input_json))
        result['dto_accepted']=True
        typed=body.model_dump(mode='json',exclude={'canvas_node_id','expected_canvas_revision'})
        result['typed_json']=json.dumps(typed,ensure_ascii=False,separators=(',',':'))
        result['typed_canvas_revision']=dict(type=type(body.expected_canvas_revision).__name__,value=body.expected_canvas_revision)
        normalized=asyncio.run(visual.prepare_visual_payload(body,provider_kind=kind,model_slug=model,explicit_fields=body.model_fields_set,reference_titles={},input_snapshot={},reference=reference,validate_seedance=unused,temporary_upload_configured=False))
        if kind=='autodl_video': wire=a.prepare_payload(model,normalized,[])
        elif kind=='zealman_video': wire=dict(workflow_id=model,input_values=z.prepare_input_values(model,normalized,{'image':[],'audio':[],'video':[]}),source='api',client_id='fpl-dto-probe')
        else: wire=dict(model=model,prompt=normalized['prompt'],size=normalized['size'],response_format='url',sequential_image_generation='disabled',watermark=True)
        result['source_accepted']=True
        result['source_wire_json']=json.dumps(wire,ensure_ascii=False,separators=(',',':'))
    except (pydantic.ValidationError, Validation, ValueError) as exc:
        result['error_type']=type(exc).__name__
    cases.append(result)

auto='minimax_h3_lightx2v_no_pic'
base=dict(kind='video',model_id=auto,prompt='synthetic',mode='text',duration=5,workflow_parameters={'seed':42})
for v in ['5','5.0','"5"','"5.0"','"5e0"','true','false','5.5','null']:
    add('autodl_video',auto,'duration',v,base,'auto-duration-'+v)
for v in ['5','5.0','"5"','"5.0"','"5e0"','true','false','5.5','null']:
    add('autodl_video',auto,'workflow_parameters.seed',v,base,'auto-seed-'+v)
u06=dict(kind='video',model_id=z.U06,prompt='synthetic',mode='text',duration=5,workflow_parameters={'width':1344,'height':768,'seed':42})
for v in ['1344','1344.0','"1344"','"1344.0"','"1.344e3"','true','1344.5','null']:
    add('zealman_video',z.U06,'workflow_parameters.width',v,u06,'u06-width-'+v)
for v in ['5','5.0','"5"','"5.0"','true','false','null']:
    add('zealman_video',z.U06,'workflow_parameters.seed',v,u06,'u06-seed-'+v)
u17=dict(kind='video',model_id=z.U17,prompt='synthetic',mode='text',duration=5,workflow_parameters={'megapixels':0.9,'upscale_factor':1.5})
for v in ['1','1.0','"1"','"1.0"','true','false','1.0000000000000001','2.00000000000000001','null']:
    add('zealman_video',z.U17,'workflow_parameters.megapixels',v,u17,'u17-megapixels-'+v)
image='doubao-seedream-4-5-251128'
ib=dict(kind='image',model_id=image,prompt='synthetic',size='2048x2048',canvas_node_id='node',expected_canvas_revision=5)
for v in ['5','5.0','"5"','"5.0"','"5e0"','"1/1"','true','false','5.5','null','9007199254740993','9007199254740993.0','1e65']:
    add('volcengine_image',image,'expected_canvas_revision',v,ib,'image-revision-'+v)
output=dict(python=sys.version.split()[0],pydantic=pydantic.__version__,source_sha256=evidence,cases=cases)
target=Path(__file__).with_name('typed_dto_vectors.json')
target.write_text(json.dumps(output,ensure_ascii=False,indent=2))
target.chmod(0o600)
print(json.dumps(dict(cases=len(cases),dto_accepted=sum(c['dto_accepted'] for c in cases),source_accepted=sum(c['source_accepted'] for c in cases),source_files=len(evidence))))
