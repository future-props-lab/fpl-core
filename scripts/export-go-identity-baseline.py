"""Export reviewed Identity DDL only; never imports or starts a Python backend."""
import argparse
import ast
import hashlib
import json
from pathlib import Path
import sqlite3


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--source', type=Path, required=True, help='Identity migrations directory')
    parser.add_argument('--database', type=Path, help='read-only frozen Identity service.db')
    args = parser.parse_args()
    source = args.source.resolve()
    tree = ast.parse((source/'registry.py').read_text())
    declarations = {}
    versions = []
    for node in tree.body:
        if isinstance(node, ast.ImportFrom) and node.module and node.module.startswith('studio.apps.identity.storage.migrations.versions.'):
            module = node.module.rsplit('.', 1)[1]
            assert module.startswith('v') and module[1:].isdigit()
            file = source/'versions'/f'{module}.py'
            statements = [n for n in ast.parse(file.read_text()).body if isinstance(n, ast.Assign)
                          and any(isinstance(t, ast.Name) and t.id == 'SQL' for t in n.targets)]
            assert len(statements) == 1
            sql = ast.literal_eval(statements[0].value)
            assert isinstance(sql, str)
            for name in node.names:
                assert name.name == 'SQL'
                declarations[name.asname or name.name] = sql
        if isinstance(node, (ast.Assign, ast.AugAssign)):
            for call in ast.walk(node.value):
                if isinstance(call, ast.Call) and isinstance(call.func, ast.Name) and call.func.id == 'Migration':
                    assert len(call.args) == 2 and not call.keywords and isinstance(call.args[1], ast.Name)
                    versions.append(dict(id=ast.literal_eval(call.args[0]), sql=declarations[call.args[1].id]))
    assert len(versions) == 10 and len({v['id'] for v in versions}) == 10
    if args.database:
        with sqlite3.connect(args.database.resolve().as_uri()+'?mode=ro&immutable=1', uri=True) as db:
            actual = list(db.execute('SELECT position,service,version,checksum FROM _fpl_service_schema ORDER BY position'))
        expected = [(i, 'identity', row['id'], hashlib.sha256(row['sql'].encode()).hexdigest()) for i, row in enumerate(versions)]
        assert actual == expected, 'frozen registry differs from reviewed Identity DDL'
    output = Path(__file__).resolve().parents[1]/'internal/identity/source-schema.json'
    output.write_text(json.dumps(versions, ensure_ascii=False, indent=2)+'\n')
    print(json.dumps(dict(migrations=len(versions), frozen_ledger_verified=bool(args.database))))


if __name__ == '__main__':
    main()
