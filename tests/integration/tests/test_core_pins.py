import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'scripts'))
from check_core_pins import CONNECTOR, check


class CorePinsTest(unittest.TestCase):
    def test_workshop_cannot_bypass_public_peer_check_by_removing_it(self):
        with tempfile.TemporaryDirectory() as directory:
            app = Path(directory) / 'video-editor'
            app.mkdir()
            (app / 'fpl-core.lock.json').write_text(json.dumps({'revision': 'c' * 40}))
            manifest = app / 'package.json'
            manifest.write_text('{}')
            with self.assertRaisesRegex(ValueError, 'missing DSH Core peer'):
                check(app, app)
            manifest.write_text(json.dumps({'dependencies': {CONNECTOR: 'file:../local'}}))
            with self.assertRaisesRegex(ValueError, 'local DSH dependency'):
                check(app, app)

    def test_dsh_runtime_follows_the_selected_source_and_public_package(self):
        with tempfile.TemporaryDirectory() as directory:
            app = Path(directory)
            lock = {'revision': 'd' * 40, 'packages': {}, 'package_paths': {}}
            (app / 'fpl-core.lock.json').write_text(json.dumps(lock))
            consumer = {'peerDependencies': {CONNECTOR: '^0.5.0'},
                        'devDependencies': {CONNECTOR: 'link:.runtime/core-source'}}
            manifest = app / 'package.json'
            manifest.write_text(json.dumps(consumer))
            with self.assertRaisesRegex(ValueError, 'local DSH dependency'):
                check(app, app)
            del consumer['devDependencies']
            manifest.write_text(json.dumps(consumer))
            entry = 'packages/js/runtime/dsh/index.mjs'
            provider = {'name': CONNECTOR, 'exports': {'./dsh-runtime': './' + entry}}
            with patch('check_core_pins.subprocess.check_output', return_value=json.dumps(provider)):
                with self.assertRaisesRegex(ValueError, 'missing exported'):
                    check(app, app)
            provider['files'] = [entry]
            for source in ('', entry):
                with patch('check_core_pins.subprocess.check_output',
                           side_effect=[json.dumps(provider), source]) as read:
                    if source:
                        self.assertEqual(check(app, app), lock['revision'])
                    else:
                        with self.assertRaisesRegex(ValueError, 'pinned source'):
                            check(app, app)
                    self.assertIn(lock['revision'], read.call_args.args[0])

    def test_build_tools_must_exist_at_the_pinned_revision(self):
        with tempfile.TemporaryDirectory() as directory:
            app = Path(directory)
            (app / 'scripts').mkdir()
            tools = 'packages/js/runtime/workshop-build/'
            (app / 'scripts/setup.py').write_text(tools + 'install.py')
            (app / 'scripts/build-web.mjs').write_text(tools + 'build-web.mjs')
            lock = {'revision': 'b' * 40, 'packages': {}, 'package_paths': {}}
            (app / 'fpl-core.lock.json').write_text(json.dumps(lock))
            with patch('check_core_pins.subprocess.check_output') as read:
                read.return_value = tools + 'install.py'
                with self.assertRaisesRegex(ValueError, 'build-web.mjs'):
                    check(app, app)
                self.assertIn(lock['revision'], read.call_args.args[0])
                read.return_value += '\n' + tools + 'build-web.mjs'
                self.assertEqual(check(app, app), lock['revision'])

    def test_declared_package_requires_a_committed_matching_entry(self):
        with tempfile.TemporaryDirectory() as directory:
            app = Path(directory) / 'workshop'
            (app / 'web').mkdir(parents=True)
            manifest = {'dependencies': {'@fpl/controls':
                'file:../.runtime/core-source/packages/js/design/controls'}}
            (app / 'web/package.json').write_text(json.dumps(manifest))
            lock = {'revision': 'a' * 40, 'packages': {}, 'package_paths': {}}
            path = app / 'fpl-core.lock.json'
            path.write_text(json.dumps(lock))
            with self.assertRaisesRegex(ValueError, 'unlocked local Core package'):
                check(app, Path(directory))
            lock['packages']['controls'] = '0.1.0'
            lock['package_paths']['controls'] = 'packages/js/design/controls'
            path.write_text(json.dumps(lock))
            with patch('check_core_pins.subprocess.check_output', return_value=
                       json.dumps({'name': '@fpl/controls', 'version': '0.1.0'})) as read:
                self.assertEqual(check(app, Path(directory)), 'a' * 40)
                self.assertIn('a' * 40 + ':packages/js/design/controls/package.json',
                              read.call_args.args[0])
            with patch('check_core_pins.subprocess.check_output', return_value=
                       json.dumps({'name': '@fpl/controls', 'version': '0.2.0'})):
                with self.assertRaisesRegex(ValueError, 'committed package differs'):
                    check(app, Path(directory))


if __name__ == '__main__':
    unittest.main()
