# Maintenance-only source oracle. Pass the Video repository explicitly; normal
# Core tests consume the frozen vectors and never depend on a sibling checkout.
import ast,hashlib,json,sys,types
from pathlib import Path
from pydantic import BaseModel
source=Path(sys.argv[1]).resolve()/'python/fpl_video'
paths={'contracts':source/'contracts/asset_library/references.py','digest':source/'contracts/asset_library/retention_authority.py','receipt':source/'media/video/video_file_changes.py'}
raw={k:p.read_bytes() for k,p in paths.items()}
tree=ast.parse(raw['contracts']);tree.body=[n for n in tree.body if not(isinstance(n,ast.ImportFrom) and (n.module or '').startswith('fpl_video'))]
class UnusedVisualUpload(BaseModel):pass
module=types.ModuleType('provider_file_source');sys.modules[module.__name__]=module
module.__dict__.update(VisualUpload=UnusedVisualUpload,VisualEvidenceUpload=UnusedVisualUpload)
exec(compile(tree,str(paths['contracts']),'exec'),module.__dict__)
env={'hashlib':hashlib,'json':json}
for k,name in [('digest','change_digest'),('receipt','command')]:
 node=next(n for n in ast.parse(raw[k]).body if isinstance(n,ast.FunctionDef) and n.name==name)
 exec(compile(ast.fix_missing_locations(ast.Module(body=[node],type_ignores=[])),str(paths[k]),'exec'),env)
rows=[]
for i,extra in enumerate([
 {'video_file_rename':{'project_id':'project','display_name':'中文 新名😀'}},
 {'video_file_rename':{'project_id':'project','display_name':'quote"/line\n'}},
 {'video_file_removal':{'project_id':'project','render_id':None}},
 {'video_file_removal':{'project_id':'project'}},
 {'video_file_removal':{'project_id':'project','render_id':'11111111-1111-4111-8111-111111111111'}},
]):
 body=module.PrepareReferenceChange.model_validate(dict(request_id=f'source-{i}',resource_kind='file-name' if 'video_file_rename' in extra else 'file-removal',resource_id='audio',expected_resource_revision=11,asset_ids=[],**extra));body.validate_service('video')
 rows.append({'change':body.model_dump(mode='json',exclude_none=True),'digest':env['change_digest'](body),'receipt_fields':env['command'](body)})
Path(__file__).with_name('provider_file_source_vectors.json').write_text(json.dumps({'source_sha256':{k:hashlib.sha256(v).hexdigest() for k,v in raw.items()},'vectors':rows},ensure_ascii=False,indent=2)+'\n')
print('Source file mutation vectors',len(rows))
