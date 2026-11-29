"""Core-owned read-only coverage audit for retiring an offline storage source.

This does not merge databases or grant access. Callers get counts, never rows or secrets.
The retained product may have newer revisions and re-encrypted credentials.
"""
import argparse
from contextlib import closing
import json
from pathlib import Path
import sqlite3

TRANSIENT = {'account_session', 'account_invite', 'app_login', 'account_application',
             'identity_bridge_binding', 'app_client', 'session', 'login_ticket'}


def databases(root):
    for base in [root, *sorted((root / 'accounts').glob('*'))]:
        for component in ['state', 'integrations', 'identity']:
            folder = base / component
            for path in sorted(folder.glob('*')):
                if path.suffix in {'.db', '.sqlite3'} and path.is_file():
                    yield path


def readonly(path):
    return sqlite3.connect(path.resolve().as_uri() + '?mode=ro', uri=True)


def quote(name):
    return '"' + name.replace('"', '""') + '"'


def coverage(source, targets):
    result = {}
    for path in databases(source):
        relative = path.relative_to(source)
        with closing(readonly(path)) as original:
            for (table,) in original.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'"):
                if table in TRANSIENT: continue
                columns = original.execute('PRAGMA table_info(' + quote(table) + ')').fetchall()
                primary = [row[1] for row in sorted(columns, key=lambda row: row[5]) if row[5]]
                fields = primary or [row[1] for row in columns]
                query = 'SELECT ' + ','.join(map(quote, fields)) + ' FROM ' + quote(table)
                # The migration intentionally replaces the external application catalog.
                if table == 'configs' and fields == ['id']:
                    query += " WHERE id != 'application-catalog'"
                before = set(original.execute(query))
                present = set()
                for target in targets:
                    current = target / relative
                    if not current.is_file(): continue
                    with closing(readonly(current)) as db:
                        if not db.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name=?", (table,)).fetchone(): continue
                        present.update(db.execute(query))
                result[str(relative) + ':' + table] = {'source':len(before), 'missing':len(before - present)}
    bootstrap = False
    if (source / 'identity/identity.db').is_file():
        with closing(readonly(source / 'identity/identity.db')) as db:
            rows = db.execute('SELECT username,display_name,password,role,active,revision,legacy FROM account').fetchall()
            bootstrap = rows == [('local-owner', '本机所有者', None, 'admin', 1, 0, 1)]
        bootstrap = bootstrap and all(not row['source'] or key.endswith((':account', ':_fpl_service_schema', ':integration_migrations', ':external_sync_migrations', ':configs')) for key, row in result.items())
        if bootstrap:
            for path in databases(source):
                if path.name != 'core.sqlite3': continue
                with closing(readonly(path)) as db:
                    configs = set(db.execute("SELECT id,value FROM configs WHERE id != 'application-catalog'"))
                retained = set()
                for target in targets:
                    current = target / path.relative_to(source)
                    if current.is_file():
                        with closing(readonly(current)) as db:
                            retained.update(db.execute('SELECT id,value FROM configs'))
                bootstrap = bootstrap and configs.issubset(retained)
    return {'covered':all(row['missing'] == 0 for row in result.values()), 'bootstrap_only':bootstrap, 'tables':result}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', type=Path, required=True)
    parser.add_argument('--target', type=Path, action='append', required=True)
    args = parser.parse_args()
    print(json.dumps(coverage(args.source, args.target)))


if __name__ == '__main__':
    main()
