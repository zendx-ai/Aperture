"""Exercise patch-series selection through the command without mutating source."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

COMMAND = Path(__file__).with_name('apply-series.py')


class ApplySeriesTests(unittest.TestCase):
    def run_series(self, root, *arguments):
        source = root / 'src'
        source.mkdir()
        patches = root / 'patches'
        patches.mkdir()
        (patches / 'series').write_text('# header\nfirst.patch # note\n\nsecond.patch\nthird.patch\n')
        for name in ('first.patch', 'second.patch', 'third.patch'):
            (patches / name).write_text(name)
        tools = root / 'bin'
        tools.mkdir()
        tool = tools / 'patch'
        tool.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$PATCH_CALLS"\n')
        tool.chmod(0o755)
        calls = root / 'calls'
        environment = {**os.environ, 'PATH': str(tools) + os.pathsep + os.environ['PATH'],
                       'PATCH_CALLS': str(calls)}
        result = subprocess.run([sys.executable, str(COMMAND), str(source), str(patches), *arguments],
                                env=environment, capture_output=True, text=True)
        return result, calls.read_text().splitlines() if calls.exists() else []

    def test_unknown_or_skipped_start_is_rejected_before_any_patch(self):
        for arguments in (('--start-at', 'typo.patch'),
                          ('--start-at', 'second.patch', '--skip', 'second.patch'),
                          ('--reverse', '--start-at', 'first.patch', '--skip', 'first.patch')):
            with self.subTest(arguments=arguments), tempfile.TemporaryDirectory() as directory:
                result, calls = self.run_series(Path(directory), *arguments)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('effective series', result.stderr)
                self.assertNotIn('SERIES COMPLETE', result.stdout)
                self.assertEqual(calls, [])

    def test_valid_start_preserves_dry_run_apply_order_and_reverse_selection(self):
        for reverse, expected in ((False, ['second.patch', 'third.patch']),
                                  (True, ['second.patch', 'first.patch'])):
            with self.subTest(reverse=reverse), tempfile.TemporaryDirectory() as directory:
                arguments = ['--start-at', 'second.patch'] + (['--reverse'] if reverse else [])
                result, calls = self.run_series(Path(directory), *arguments)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn('SERIES COMPLETE', result.stdout)
                self.assertEqual(len(calls), 2 * len(expected))
                for index, name in enumerate(expected):
                    dry_run, apply = calls[2 * index:2 * index + 2]
                    self.assertTrue(dry_run.endswith(name + ' --dry-run'))
                    self.assertTrue(apply.endswith(name))
                    self.assertIn('--reverse' if reverse else '--forward', apply)


if __name__ == '__main__':
    unittest.main()
