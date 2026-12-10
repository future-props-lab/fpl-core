"""Resolve the audited metadata-only leftovers; never approves unverified file content."""
import fcntl
import argparse
import json
import os
from pathlib import Path
import shutil
from cleanup_shared_data import ROOT, BASE, RECOVERY, REPORT, PRODUCTS, save, core_audit, command, check_originals


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--execute',action='store_true')
    options=parser.parse_args()
    audit=json.loads((REPORT/'audit.json').read_text())
    if not options.execute:
        print(json.dumps({'pending':list(audit['blocked']),'execute_required':True}));return
    receipt=json.loads((REPORT/'cleanup.json').read_text())
    live=[BASE/'FPL'/('dsh-'+repo) for repo,_ in PRODUCTS]
    allowed_core={BASE/'DSH-FPL/core',RECOVERY/'originals/core',*[RECOVERY/'core-inputs'/('dsh-'+repo) for repo,_ in PRODUCTS]}
    allowed_bootstrap={ROOT/"repos" / repo/'.runtime/hot-dev/state':(repo,module) for repo,module in PRODUCTS}
    locks=[]
    try:
        for path in live:
            stream=(path/'application/.service.lock').open('a+b');fcntl.flock(stream,fcntl.LOCK_EX|fcntl.LOCK_NB);locks.append(stream)
        for name in list(audit['blocked']):
            source=Path(name)
            if source in allowed_core:
                proof=audit['audited'][name]
                assert proof['unknown']==['service.json'] and not proof['different'] and proof['checked']>0
                for state in [source/'state',*source.glob('accounts/*/state')]:
                    if state.is_dir():
                        stream=(state/'worker.lock').open('a+b');fcntl.flock(stream,fcntl.LOCK_EX|fcntl.LOCK_NB);locks.append(stream)
                assert core_audit(source,[p/'embedded-core' for p in live])['covered']
                proof['unknown']=[];proof['retired_metadata']=['service.json']
            elif source in allowed_bootstrap:
                repo,module=allowed_bootstrap[source]
                stream=(source/'application/.service.lock').open('a+b');fcntl.flock(stream,fcntl.LOCK_EX|fcntl.LOCK_NB);locks.append(stream)
                proof=command(repo,module+'.cli','storage-verify','--state-root',BASE/'FPL'/('dsh-'+repo),'--storage-original-root',source)
                assert all(row['before']==0 for tables in proof['components'].values() for row in tables.values())
                assert core_audit(source/'embedded-core',[p/'embedded-core' for p in live])['bootstrap_only']
                manifest=json.loads((REPORT/'migration-receipts/converted'/('dsh-'+repo+'-migration')/'snapshots.json').read_text())['app']
                files=check_originals(source,[manifest]);assert not files['different']
                assert all(path.startswith('embedded-core/') for path in files['unknown'])
                audit['audited'][name]={'empty_business':True,'default_account_only':True,'configs_identical_to_retained':True}
            else:
                continue
            size=sum((Path(parent)/filename).stat().st_size for parent,_,names in os.walk(source) for filename in names if not (Path(parent)/filename).is_symlink())
            before=shutil.disk_usage(BASE).free
            shutil.rmtree(source)
            receipt['logical_bytes']+=size;receipt['available_space_change']+=shutil.disk_usage(BASE).free-before
            receipt['deleted'].append({'path':name,'logical_bytes':size})
            del audit['blocked'][name];audit['approved'].append(name)
            receipt['blocked']=audit['blocked'];save('audit.json',audit);save('cleanup.json',receipt)
            print('Removed verified metadata-only remainder',source,flush=True)
        assert not audit['blocked'],audit['blocked']
        # The recovery root now contains only receipts (already retained under REPORT).
        for parent,dirs,files in os.walk(RECOVERY,topdown=False):
            for name in files:
                path=Path(parent)/name
                assert path.suffix in {'.json','.log'},path
                if path.suffix=='.json':assert (REPORT/'migration-receipts'/path.relative_to(RECOVERY)).is_file()
                path.unlink()
            for name in dirs:(Path(parent)/name).rmdir()
        RECOVERY.rmdir()
        receipt['recovery_root_removed']=str(RECOVERY);save('cleanup.json',receipt)
    finally:
        for stream in locks:stream.close()


if __name__=='__main__':main()
