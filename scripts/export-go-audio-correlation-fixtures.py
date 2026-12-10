"""Extract a pure numerical oracle from an explicit provider source file."""
import argparse,ast,hashlib,json,math,random
from pathlib import Path

def main():
    parser=argparse.ArgumentParser();parser.add_argument('--source',required=True,type=Path);args=parser.parse_args()
    tree=ast.parse(args.source.read_bytes());tree.body=[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name=='_envelope_correlation']
    if len(tree.body)!=1:raise ValueError('expected exactly the pure correlation function')
    scope={'math':math};exec(compile(tree,str(args.source),'exec'),scope)
    randomizer=random.Random(41);cases=[]
    def add(name,left,right):cases.append({'name':name,'left':left,'right':right,'expected':scope['_envelope_correlation'](left,right)})
    for length in (0,1,9,10,11,20,50,100):
        add('zero-'+str(length),[0.0]*length,[0.0]*length)
        add('constant-'+str(length),[0.1]*length,[0.1]*length)
        values=[randomizer.random() for _ in range(length)]
        add('equal-'+str(length),values,values)
        add('inverse-'+str(length),values,[1-v for v in values])
        for lag in (-8,-5,-2,0,2,5,8):
            add('shift-'+str(length)+'-'+str(lag),values,[0.0]*max(0,lag)+values[max(0,-lag):])
    for i in range(80):
        left=[randomizer.uniform(-10,10) for _ in range(randomizer.randrange(5,150))]
        right=[v+randomizer.uniform(-2,2) for v in left]
        if i%2:right=right[:-randomizer.randrange(1,5)]
        add('noise-'+str(i),left,right)
    root=Path(__file__).resolve().parents[1];target=root/'packages/go/apphost/mediatools/testdata/python-audio-correlation.json';target.parent.mkdir(parents=True,exist_ok=True)
    target.write_text(json.dumps({'source_sha256':hashlib.sha256(args.source.read_bytes()).hexdigest(),'function':'_envelope_correlation','cases':cases},indent=2)+'\n')
    print(json.dumps({'cases':len(cases),'backend_imports':0,'business_rows':0}))

if __name__=='__main__':main()
