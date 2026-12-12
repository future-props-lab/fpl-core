import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'scripts'))
from check_core_pins import check


class CorePinsTest(unittest.TestCase):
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
