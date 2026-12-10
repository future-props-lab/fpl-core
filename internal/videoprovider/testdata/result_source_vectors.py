"""Read only pure functions from retained Source using Python 3.13 stdlib.

No imports of the legacy backend/httpx, network, configuration or real data.
"""
import ast
import hashlib
import ipaddress
import json
from pathlib import Path
import sys

if sys.version_info[:2] != (3, 13):
    raise SystemExit("Use the source Python 3.13 runtime for public-address semantics")
root = Path(__file__).resolve().parents[3]
source = root / "maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/generation"
scope = {"ipaddress": ipaddress}
for name, functions in (("media.py", {"generated_type"}), ("result_urls.py", {"_is_public", "_is_synthetic"})):
    tree = ast.parse((source/name).read_text())
    selected = [n for n in tree.body if
                isinstance(n, ast.FunctionDef) and n.name in functions or
                isinstance(n, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "_SYNTHETIC_NETWORKS" for t in n.targets)]
    exec(compile(ast.Module(body=selected,type_ignores=[]),name,"exec"),scope)

addresses = {"8.8.8.8","1.1.1.1","100.64.0.1","192.0.0.9","192.0.0.10","224.0.0.1","239.255.255.255","255.255.255.255","2606:4700:4700::1111","ff02::1","fec0::1","::ffff:8.8.8.8","::ffff:192.168.1.1","::ffff:224.0.0.1"}
for cls in (ipaddress._IPv4Constants, ipaddress._IPv6Constants):
    for network in (*cls._private_networks, *cls._private_networks_exceptions):
        for value in (int(network.network_address)-1,int(network.network_address),int(network.network_address)+1,int(network.broadcast_address),int(network.broadcast_address)+1):
            if 0 <= value < 2**network.max_prefixlen:
                address = (ipaddress.IPv4Address if network.version==4 else ipaddress.IPv6Address)(value)
                addresses.add(str(address))
ip_vectors=[dict(address=s,public=scope["_is_public"](s),synthetic=scope["_is_synthetic"](s)) for s in sorted(addresses)]

heads=[b"\x89PNG\r\n\x1a\nrest",b"\xff\xd8\xffdata",b"RIFF1234WEBPdata",b"RIFF1234WAVEdata",b"GIF87a",b"GIF89a",b"ID3data",b"\xff\xe0",b"\x00\x00\x00\x18ftypmp42data",b"\x1aE\xdf\xa3data",b"OggSdata",b"<html>error</html>",b""]
mimes=["image/png","image/jpeg","image/webp","image/gif","audio/wav","audio/x-wav","audio/wave","audio/mpeg","audio/mp3","audio/mp4","audio/x-m4a","audio/m4a","video/mp4","video/quicktime","video/webm","audio/ogg","application/ogg","text/html",""," VIDEO/MP4 ; codecs=avc1"]
media_vectors=[dict(head=head.hex(),mime=mime,result=scope["generated_type"](head,mime)) for head in heads for mime in mimes]
media_vectors += [dict(head=head[:n].hex(),mime="video/mp4",result=scope["generated_type"](head[:n],"video/mp4")) for head in heads for n in range(min(len(head),16))]
out=dict(python=sys.version.split()[0],source_sha256={name:hashlib.sha256((source/name).read_bytes()).hexdigest() for name in ("media.py","result_urls.py")},ip_vectors=ip_vectors,media_vectors=media_vectors)
Path(__file__).with_name("result_source_vectors.json").write_text(json.dumps(out,ensure_ascii=False,indent=2)+"\n")
print("public IP vectors:",len(ip_vectors),"media vectors:",len(media_vectors))
