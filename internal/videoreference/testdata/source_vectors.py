"""Maintenance-only stdlib AST extraction; never imports the legacy backend."""
import ast
import hashlib
import ipaddress
import json
from pathlib import Path
import re
from urllib.parse import urlsplit
from uuid import UUID

root=Path(__file__).resolve().parents[3]
provider=root/"maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers/temporary_media.py"
outbound=root/"maintenance/reference-python/dsh_core_worker/extracted/runtime/http/outbound_urls.py"
scope={"Path":Path,"urlsplit":urlsplit,"json":json,"re":re,"ipaddress":ipaddress,"uuid4":lambda:UUID("12345678-1234-4234-9234-123456789abc")}
functions={"_temporary_filename","_validated_result_url","_tempfile_download_url","_is_loopback","_normalize_provider_url","normalize_provider_base_url"}
constants={"MAX_RESPONSE_BYTES","TEMPFILE_UPLOAD_URL","LOOPBACK_HOSTS"}
for file in (provider,outbound):
    tree=ast.parse(file.read_text())
    selected=[n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name in functions or isinstance(n,ast.ClassDef) and n.name=="TemporaryMediaError" or isinstance(n,ast.Assign) and any(isinstance(t,ast.Name) and t.id in constants for t in n.targets)]
    exec(compile(ast.Module(body=selected,type_ignores=[]),str(file),"exec"),scope)

def outcome(fn,*args):
    try:return dict(valid=True,result=fn(*args))
    except Exception:return dict(valid=False)

generic="https://upload.example/api/upload"
result_values=["https://upload.example/file"," https://UPLOAD.example/file\n","https://upload.example:8443/file?token=private","https://upload.example/文件", "https://other.example/file","http://upload.example/file","https://upload.example","https://upload.example/","https://upload.example/file#fragment","https://user:pass@upload.example/file","https://upload.example/a b","https://upload.example/a\tb","https://upload.example/a\nb","https://upload.example/a\u00a0b","https://upload.example/a\u2003b","\x1chttps://upload.example/file\x1e","https://upload.example/"+"a"*4074,"https://upload.example/"+"a"*4075,"HTTPS://UPLOAD.EXAMPLE/file","https://upload.example./file",'{"url":"https://upload.example/file"}',"\"https://upload.example/file\""]
results=[dict(value=v,endpoint=generic,**outcome(scope["_validated_result_url"],v,generic)) for v in result_values]
results += [dict(value=v,endpoint=endpoint,**outcome(scope["_validated_result_url"],v,endpoint)) for v,endpoint in [("https://localhost:9000/file","http://localhost:8000/upload"),("https://[::1]/file","http://[::1]:8080/upload"),("https://192.168.1.2/file","https://192.168.1.2/upload"),("https://中国.example/file","https://中国.example/upload")]]
tempfile=[dict(body=body,**outcome(scope["_tempfile_download_url"],body)) for body in ['{"success":true,"files":[{"id":"A1b2"}]}','{"success":true,"files":[{"id":"A1","name":"extra metadata"}],"request":"extra"}','{"success":1,"files":[{"id":"A1"}]}','{"success":false,"files":[{"id":"A1"}]}','{"success":true,"files":[]}','{"success":true,"files":[{"id":"A1"},{"id":"B2"}]}','{"success":true,"files":[{"id":"../private"}]}','{"success":true,"files":[{"id":"A-1"}]}','{"success":true,"files":[{"id":"中文"}]}','{"success":true,"files":[{"id":123}]}','{"success":true,"files":[null]}','{"success":true,"files":[{"id":""}]}','{"success":true,"files":[{"id":"A1"}]} trailing','[]','{}']]
endpoints=[dict(value=value,**outcome(scope["normalize_provider_base_url"],value)) for value in ["https://upload.example/api"," https://upload.example/api/ ","https://192.168.1.2/upload","https://localhost/upload","http://127.0.0.1:8080/upload","http://127.0.0.2/upload","http://[::1]:8080/upload","http://localhost/upload","http://upload.example/upload","http://127.1/upload","https://user:secret@upload.example/upload","file:///tmp/upload","https:///missing","https://upload.example/upload?key=private","https://upload.example/upload#fragment","https://tempfile.org/api/upload/local"]]
filenames=[dict(extension=e,result=scope["_temporary_filename"](Path("/synthetic/private-original"),None,e)) for e in (".png",".jpg",".webp",".mp4",".webm")]
output=dict(source_sha256={str(p.relative_to(root)):hashlib.sha256(p.read_bytes()).hexdigest() for p in (provider,outbound)},result_vectors=results,tempfile_vectors=tempfile,endpoint_vectors=endpoints,filename_vectors=filenames)
Path(__file__).with_name("source_vectors.json").write_text(json.dumps(output,ensure_ascii=True,indent=2)+"\n")
print("source vectors:",len(results)+len(tempfile)+len(endpoints)+len(filenames))
