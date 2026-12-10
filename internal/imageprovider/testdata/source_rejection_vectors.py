# Execute actual provider AST with in-memory HTTP only; no backend import/key.
import ast,asyncio,hashlib,json
from pathlib import Path
from types import SimpleNamespace
root=Path(__file__).resolve().parents[3]
path=root/'maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers/volcengine_image.py'
raw=path.read_bytes();tree=ast.parse(raw);nodes=[n for n in tree.body if isinstance(n,(ast.Assign,ast.AsyncFunctionDef))]
state={};calls=[]
class Response:
 def __init__(self):self.status_code=state['status'];self.is_error=400<=self.status_code<600
 def json(self):return json.loads(state['body'])
class Client:
 def __init__(self,**kw):pass
 async def __aenter__(self):return self
 async def __aexit__(self,*a):return False
 async def post(self,*a,**kw):calls.append(state['status']);return Response()
env={'httpx':SimpleNamespace(AsyncClient=Client,AsyncBaseTransport=object),'sanitize_provider_message':lambda v:'safe synthetic message'}
exec(compile(ast.fix_missing_locations(ast.Module(body=nodes,type_ignores=[])),str(path),'exec'),env)
rows=[]
for status in (400,401,429,500,599):
 for body in ['{"error":{"message":"private-fixture"}}','{"data":[{"url":"data:image/png;base64,QUJD"}],"error":"private-fixture"}','[{"error":"private-fixture"}]','"private-fixture"','123','true','null']:
  state.update(status=status,body=body);start=len(calls)
  try:asyncio.run(env['generate_image'](base_url='https://synthetic.invalid',api_key='synthetic',model=env['SEEDREAM_MODEL'],payload={'prompt':'synthetic','size':'2048x2048'},references=[]));raise AssertionError('expected rejection')
  except ValueError as e:rows.append({'status':status,'body':body,'known_http_rejection':f'HTTP {status}' in str(e),'posts':len(calls)-start})
output={'source_sha256':hashlib.sha256(raw).hexdigest(),'cases':rows}
Path(__file__).with_name('source_rejection_vectors.json').write_text(json.dumps(output,indent=2)+'\n')
print('source rejection cases',len(rows))
