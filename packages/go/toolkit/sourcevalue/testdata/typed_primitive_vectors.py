# Maintenance only. Run with Python 3.13 and exact python/uv.lock Pydantic.
# No backend import, HTTP, resource, task or secret access.
import hashlib
import json
import sys
from pathlib import Path
import pydantic
from pydantic import TypeAdapter, ConfigDict

import argparse
parser=argparse.ArgumentParser(description='Regenerate pinned Pydantic scalar expectations without importing any backend.')
parser.add_argument('--source-lock', type=Path, required=True)
args=parser.parse_args()
if sys.version_info[:3] != (3,13,15) or pydantic.__version__ != '2.14.4':
 raise SystemExit('Exact Python 3.13.15 / Pydantic 2.14.4 required')
adapters={'int':TypeAdapter(int),'float':TypeAdapter(float,config=ConfigDict(allow_inf_nan=False)),'bool':TypeAdapter(bool)}
strings=['5','5.0','5e0',' 5 ','+5','-0','05','5.000','.0','0.','5_0','5_0.0','٥','１２','1e3','1_0e0','NaN','Infinity','1.','+0.0','00.00','5.00_0','5\u00a0','5\x1c','5\n','5.\n','-5.0','1e65','0x10','1__0','_1','1_','+_1','-_1','1_.0','1_0.00','1.0_0','+01.00','-00','\u200b1','\ufeff1','1._0','.1_0','1e_2','1_e2','1e+_2','1e_+2','1_0.0_1','._1','true','True',' TRUE ','1','0','1.0','t','yes','on','off','y','n','f','no','false']
raw_values=['null','true','false','5','5.0','5.5','1','1.0','0','-0.0','1.0000000000000001','2.00000000000000001','9007199254740993','9007199254740993.0','9007199254740993.1','9223372036854775807','9223372036854775808.0','-9223372036854775808.0','9223372036854774784.0','-9223372036854774784.0','1e65','1e999999999','1e-999999999','0.00001','0.0001','1e16','1000000000000000.0']+[json.dumps(s,ensure_ascii=False) for s in strings]
rows=[]
for kind,adapter in adapters.items():
 for raw in raw_values:
  row={'kind':kind,'input_json':raw,'accepted':False}
  try:
   result=adapter.validate_python(json.loads(raw))
   row.update(accepted=True,output_json=json.dumps(result,ensure_ascii=False,separators=(',',':')))
  except ValueError:pass
  rows.append(row)
# Pinned int parser's significant digit budget, zero padding, and underscore
# stripping are bounded by the request buffer, not a rational exponent expansion.
for s in ['1'*4300,'1'*4301,'0'*5000+'1','1_'*3000+'1','1'+'.'+'0'*5000]:
 row={'kind':'int','input_json':json.dumps(s),'accepted':False}
 try:row.update(accepted=True,output_json=str(adapters['int'].validate_python(s)))
 except ValueError:pass
 rows.append(row)
output={'python':sys.version.split()[0],'pydantic':pydantic.__version__,'lock_sha256':hashlib.sha256(args.source_lock.read_bytes()).hexdigest(),'cases':rows}
Path(__file__).with_name('typed_primitive_vectors.json').write_text(json.dumps(output,ensure_ascii=False,indent=2)+'\n')
print('primitive cases',len(rows))
