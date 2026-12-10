#!/usr/bin/env python3
"""Pin public adapter definitions; never import runtime settings or credentials."""
import argparse
import hashlib
import json
from pathlib import Path

parser = argparse.ArgumentParser()
parser.add_argument('model_hub', type=Path, help='model-hub provider source checkout')
parser.add_argument('--check', action='store_true')
args = parser.parse_args()
source = args.model_hub / 'plugins/autodl-workflow/workflows.json'
raw = source.read_bytes()
labels = {'duration': '时长', 'resolution': '分辨率', 'workflow_mode': '生成模式',
          'emo_control_method': '情绪控制方式', 'emo_random': '随机情绪', **{'emo_'+key: '情绪 · '+label for key,label in {'afraid':'恐惧','angry':'愤怒','calm':'平静','disgusted':'厌恶','happy':'愉快','melancholic':'忧郁','sad':'悲伤','surprised':'惊讶'}.items()},
          'seed': '种子（可选）', 'style_preset': '风格', 'video_subject_to_replace': '替换对象'}
models = {}
for workflow in json.loads(raw)['workflows']:
    if workflow['kind'] not in ('video', 'speech'):
        continue
    fields = {}
    for spec in workflow.get('parameters', []):
        if spec['type'] in ('image', 'video', 'audio'):
            continue
        original = spec['key']
        key = 'duration' if original == workflow.get('duration_field') else 'workflow_mode' if original == 'mode' else original
        field = {'label': labels.get(key, spec.get('label') or key),
                 'type': {'enum': 'string', 'integer': 'number'}.get(spec['type'], spec['type'])}
        for old, new in [('min', 'minimum'), ('max', 'maximum'), ('options', 'choices'), ('step', 'step')]:
            if old in spec:
                field[new] = spec[old]
        if spec['type'] == 'integer':
            field['step'] = 1
        # Example seeds must never become a user's default seed.
        if original != 'seed' and spec.get('default') is not None:
            field['default'] = spec['default']
        field['required'] = bool(spec.get('required'))
        fields[key] = field
    refs = workflow.get('references') or {}
    media_rules = {}
    if workflow['kind'] == 'video':
        if refs.get('image') == ['first_frame', 'last_frame']:
            modes = ['frames']
        elif not any(refs.values()):
            modes = ['text']
        elif any(p.get('required') for p in workflow['parameters'] if p['type'] in ('image', 'audio', 'video')):
            modes = ['reference']
        else:
            modes = ['reference', 'text']
        formats = {}
        for kind, slots in refs.items():
            choices = {tuple(p.get('accept_types', [])) for p in workflow['parameters'] if p['key'] in slots}
            if len(choices) > 1:
                raise ValueError(f"{workflow['id']}: different MIME rules per {kind} slot")
            if choices:
                formats[kind] = list(choices.pop())
        media_rules = {'supported_modes': modes, 'reference_mime_types': formats}
    models[workflow['id']] = {
        **media_rules,
        'kind': 'speech_synthesis' if workflow['kind'] == 'speech' else 'video',
        'fields': fields, 'reference_limits': {kind: len(keys) for kind, keys in refs.items()},
        'reference_minimums': {kind: sum(bool(spec.get('required')) for spec in workflow['parameters'] if spec['key'] in keys) for kind, keys in refs.items()},
        'prompt_required': workflow.get('prompt_field') == 'prompt',
    }
document = {'source': 'model-hub/plugins/autodl-workflow/workflows.json',
            'sha256': hashlib.sha256(raw).hexdigest(), 'models': models}
output = Path(__file__).resolve().parents[1] / 'internal/generationcatalog/modelhub_parameters.json'
encoded = json.dumps(document, ensure_ascii=False, indent=2) + '\n'
if args.check:
    if output.read_text() != encoded:
        raise SystemExit('Provider declarations changed; review the contract before regenerating.')
    print(f'{len(models)} model-hub workflow declarations match the pinned provider source')
else:
    output.write_text(encoded)
    print(f'Pinned {len(models)} model-hub workflow declarations')
