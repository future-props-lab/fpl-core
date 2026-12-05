"""All six public CLIs reject duplicate writers before touching business identity."""
import fcntl
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
PRODUCTS = [('visual-workshop','fpl_visual'),('video-editor','fpl_video'),
            ('presentation-workshop','fpl_presentation'),('thought-workshop','fpl_thought'),
            ('galgame-workshop','fpl_galgame'),('audio-annotation','fpl_annotation')]


class StorageEntrypoints(unittest.TestCase):
    def call(self, repo, module, *args, env=None):
        return subprocess.run([str(ROOT/"repos" / repo/'.runtime/venv/bin/python'),'-m',module+'.cli',*args],
            env={**os.environ,'PYTHONPATH':str(ROOT/"repos" / repo/'python')+':'+str(ROOT/'repos/fpl-core/python'),
                 'FPL_DESKTOP_LAUNCH_SECRET':'isolated-lock-test-secret-123456789',**(env or {})},
            capture_output=True,text=True,timeout=30)

    def test_lock_precedes_initialization(self):
        with tempfile.TemporaryDirectory() as temporary:
            for repo,module in PRODUCTS:
                with self.subTest(product=repo):
                    root=Path(temporary)/repo;(root/'application').mkdir(parents=True)
                    identity=root/'identity.json';identity.write_text('untouched sentinel')
                    with (root/'application/.service.lock').open('a+b') as stream:
                        fcntl.flock(stream,fcntl.LOCK_EX|fcntl.LOCK_NB)
                        result=self.call(repo,module,'desktop','--state-root',str(root))
                    self.assertNotEqual(result.returncode,0)
                    self.assertIn('另一个实例',result.stderr)
                    self.assertEqual(identity.read_text(),'untouched sentinel')
                    self.assertFalse((root/'embedded-core').exists())

    def test_retired_locator_cannot_recreate_source(self):
        with tempfile.TemporaryDirectory() as temporary:
            locator=Path(temporary)/'locator.json'
            locator.write_text(json.dumps({'version':1,'revision':1,'retired':True}));locator.chmod(0o600)
            for repo,module in PRODUCTS:
                with self.subTest(product=repo):
                    result=self.call(repo,module,'init',env={'DSH_FPL_STORAGE_CONFIG':str(locator)})
                    self.assertNotEqual(result.returncode,0)
                    self.assertIn('已退役',result.stderr)


if __name__ == '__main__':
    unittest.main()
