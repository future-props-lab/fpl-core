# Maintenance only: execute the original pure rule function, no backend imports.
import ast, hashlib, json
from pathlib import Path
root=Path(__file__).resolve().parents[3]
source=root/'maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers/visual_reference_rules.py'
module=ast.parse(source.read_text())
function=next(x for x in module.body if isinstance(x,ast.FunctionDef) and x.name=='visual_reference_rules')
function.returns=None
for arg in function.args.args:arg.annotation=None
space={'VisualReferenceRules':lambda **kwargs:kwargs}
exec(compile(ast.fix_missing_locations(ast.Module(body=[function],type_ignores=[])),str(source),'exec'),space)
rows=[]
for kind in ['volcengine_image','autodl_video','zealman_video','volcengine_video']:
 for model in ['minimax_h3_zm_titim','minimax_h3_lightx2v','minimax_h3_lightx2v_no_pic','doubao-seedream-4-5-251128','unknown']:
  rows.append({'kind':kind,'model':model,'rules':space['visual_reference_rules'](kind,model)})
Path(__file__).with_suffix('.json').write_text(json.dumps({'source_sha256':hashlib.sha256(source.read_bytes()).hexdigest(),'cases':rows},indent=2)+'\n')
