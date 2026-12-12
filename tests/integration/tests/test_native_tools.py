"""Run the distributed Python entry point without Core, Git, or the app name."""

import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from suite_paths import CORE, SUITE
sys.path.insert(0, str(SUITE / 'scripts'))
from check_core_pins import GENERATOR_COPY, GENERATOR_SOURCE, check
from sync_native_tools import sync

SOURCE = CORE / GENERATOR_SOURCE
ASSET_UPLOAD = ('POST', '/v1/files')
ASSET_READ = ('GET', '/v1/files/{asset_id}/content')
PROJECT = ('GET', '/v1/studio/projects/{id}')


class NativeToolsTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name) / 'studio'
        for folder in ('scripts', 'contracts', 'src'):
            (self.root / folder).mkdir(parents=True)
        shutil.copyfile(SOURCE, self.root / GENERATOR_COPY)
        self.output = self.root / 'src/native-tools.json'
        self.output.write_bytes(b'previous')
        self.spec = {'paths': {}, 'components': {'schemas': {}}}
        self.owners = []
        self.operations = []
        self.tools = []

    def add(self, key, service, *, allowed=True, explicit=False):
        method, path = key
        name = f'tool{len(self.tools)}'
        action = {'operationId': name}
        self.spec['paths'].setdefault(path, {})[method.lower()] = action
        row = {'method': method, 'path': path}
        tool = dict(row, name=name, title='读取')
        if explicit:
            tool['service'] = service
        self.tools.append(tool)
        self.owners.append(dict(row, service=service, operation_id=name))
        if allowed:
            self.operations.append(dict(row, operation_id=name))
        return action

    def run_script(self, *args, success=True):
        for name, data in (
            ('contracts/source-openapi.json', self.spec),
            ('contracts/ownership.json', {'operations': self.owners}),
            ('src/operations.json', self.operations),
            ('native-tools.config.json', self.tools),
        ):
            (self.root / name).write_text(json.dumps(data))
        prior = self.output.read_bytes()
        proc = subprocess.run(
            [sys.executable, '-IB', str(self.root / GENERATOR_COPY), *args],
            cwd=self.root.parent, capture_output=True, text=True,
        )
        self.assertEqual(proc.returncode == 0, success, proc.stderr)
        if not success or '--check' in args:
            self.assertEqual(self.output.read_bytes(), prior)
        return proc.stderr

    def test_directory_name_grants_no_additional_operations(self):
        self.add(PROJECT, 'studio', allowed=False)
        for name in ('studio', 'dsh-studio', 'renamed'):
            if self.root.name != name:
                self.root = self.root.rename(self.root.with_name(name))
                self.output = self.root / 'src/native-tools.json'
            self.assertIn('outside public operations', self.run_script(success=False))

    def test_check_is_read_only_and_output_is_portable(self):
        self.add(PROJECT, 'studio')
        self.assertIn('Outdated', self.run_script('--check', success=False))
        self.run_script()
        self.root = self.root.rename(self.root.with_name('renamed'))
        self.output = self.root / 'src/native-tools.json'
        self.run_script('--check')
        self.tools[0]['title'] = '修改'
        self.assertIn('Outdated', self.run_script('--check', success=False))

    def test_missing_or_mismatched_declarations_never_replace_last_output(self):
        self.add(PROJECT, 'studio')
        owner = self.owners.pop()
        self.run_script(success=False)
        self.owners.append(owner)
        self.tools[0]['service'] = 'other'
        self.run_script(success=False)
        del self.tools[0]['service']
        self.operations[0]['service'] = 'other'
        self.run_script(success=False)
        del self.operations[0]['service']
        self.operations[0]['operation_id'] = 'other'
        self.assertIn('Operation ID mismatch', self.run_script(success=False))

    def test_duplicate_entries_are_rejected(self):
        self.add(PROJECT, 'studio')
        self.owners.append(self.owners[0])
        self.assertIn('Duplicate operation', self.run_script(success=False))
        self.owners.pop()
        self.tools.append(self.tools[0])
        self.assertIn('duplicate tool name', self.run_script(success=False))

    def test_explicit_asset_routes_and_multipart_inputs(self):
        upload = self.add(ASSET_UPLOAD, 'assets', allowed=False, explicit=True)
        self.add(ASSET_READ, 'assets', allowed=False, explicit=True)
        upload['requestBody'] = {'content': {'multipart/form-data': {
            'schema': {'$ref': '#/components/schemas/Upload'},
        }}}
        self.spec['components']['schemas']['Upload'] = {
            'properties': {'file': {'format': 'binary'}, 'note': {'type': 'string'}},
            'required': ['file'],
        }
        self.run_script()
        first, second = json.loads(self.output.read_bytes())
        self.assertEqual(first['inputSchema']['required'], ['files'])
        self.assertEqual(first['inputSchema']['properties']['body']['required'], [])
        self.assertEqual(second['outputSchema']['required'], ['resource'])
        del self.tools[0]['service']
        self.run_script(success=False)
        self.tools[0]['service'] = 'assets'
        self.add(('DELETE', '/v1/files'), 'assets', allowed=True, explicit=True)
        self.run_script(success=False)

    def test_recursive_references_and_required_envelopes(self):
        operation = self.add(PROJECT, 'studio')
        ref = {'$ref': '#/components/schemas/Node'}
        self.spec['components']['schemas']['Node'] = {'properties': {'child': ref}}
        operation.update({
            'parameters': [{'name': 'id', 'in': 'path', 'required': True}, {'name': 'q', 'in': 'query'}],
            'requestBody': {'required': True, 'content': {'application/json': {'schema': ref}}},
            'responses': {'201': {'content': {'application/json': {'schema': ref}}}},
        })
        self.run_script()
        row, = json.loads(self.output.read_bytes())
        self.assertEqual(row['inputSchema']['required'], ['path', 'body'])
        for schema in (row['inputSchema'], row['outputSchema']):
            self.assertEqual(schema['$defs']['Node']['properties']['child']['$ref'], '#/$defs/Node')

    def test_local_components_preserve_inputs_and_keep_headers_out_of_tool_arguments(self):
        action = self.add(PROJECT, 'studio')
        parameter = '#/components/parameters/'
        self.spec['components'].update({
            'parameters': {
                'Operation': {'name': 'X-FPL-Operation-ID', 'in': 'header', 'schema': {'type': 'string'}},
                'Alias': {'$ref': parameter + 'Project'},
                'Project': {'name': 'id', 'in': 'path', 'required': True, 'schema': {'type': 'string'}},
            },
            'requestBodies': {'Input': {'required': True, 'content': {'application/json': {'schema': {'type': 'string'}}}}},
            'responses': {'Result': {'content': {'application/json': {'schema': {'type': 'integer'}}}}},
        })
        action.update({
            'parameters': [{'$ref': parameter + 'Operation'}, {'$ref': parameter + 'Alias'}],
            'requestBody': {'$ref': '#/components/requestBodies/Input'},
            'responses': {'200': {'$ref': '#/components/responses/Result'}},
        })
        self.run_script()
        row, = json.loads(self.output.read_bytes())
        self.assertEqual(row['inputSchema']['required'], ['path', 'body'])
        args = row['inputSchema']['properties']
        self.assertEqual(set(args), {'path', 'body'})
        self.assertEqual(args['path']['properties'], {'id': {'type': 'string'}})
        self.assertEqual(args['body'], {'type': 'string'})
        self.assertEqual(row['outputSchema'], {'type': 'integer'})

    def test_unresolvable_components_leave_previous_tools_intact(self):
        action = self.add(PROJECT, 'studio')
        cycle = '#/components/parameters/Loop'
        self.spec['components']['parameters'] = {'Loop': {'$ref': cycle}}
        for ref in (cycle, '#/components/parameters/Missing', '#/components/schemas/Loop', 'other.json#/param'):
            with self.subTest(ref=ref):
                action['parameters'] = [{'$ref': ref}]
                self.assertIn('Invalid local parameters reference', self.run_script(success=False))

    def test_generator_follows_provider_lock_without_executing_the_copy(self):
        revision = 'e' * 40
        (self.root / 'fpl-core.lock.json').write_text(json.dumps({
            'revision': revision, 'packages': {}, 'package_paths': {},
        }))
        (self.root / 'native-tools.config.json').write_text('[]')
        target = self.root / GENERATOR_COPY
        target.write_text('raise AssertionError("must not run")')
        with patch('check_core_pins.subprocess.check_output', return_value=SOURCE.read_bytes()) as read:
            with self.assertRaisesRegex(ValueError, 'generator differs'):
                check(self.root, CORE)
            self.assertEqual(sync(self.root, CORE), revision)
            self.assertEqual(check(self.root, CORE), revision)
            self.assertEqual(read.call_args.args[0][-1], f'{revision}:{GENERATOR_SOURCE}')
            self.assertEqual(target.read_bytes(), SOURCE.read_bytes())
            target.unlink()
            target.symlink_to(SOURCE)
            with self.assertRaises(ValueError):
                sync(self.root, CORE)
            with self.assertRaises(ValueError):
                check(self.root, CORE)


if __name__ == '__main__':
    unittest.main()
