"""Checks for the helpers that engine exporters share."""
import os
from pathlib import Path
import sys
import tempfile
import unittest

import export_common


class ExportCommonTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()

    @unittest.skipUnless(sys.platform == 'darwin', 'macOS exclusive rename primitive')
    def test_publication_never_replaces_existing_directory_or_symlink(self):
        staging = self.root / 'stage'
        staging.mkdir()
        (staging / 'payload').write_bytes(b'new')
        destination = self.root / 'export'
        destination.mkdir()
        with self.assertRaises(FileExistsError):
            export_common.publish_exclusive(staging, destination)
        self.assertEqual(list(destination.iterdir()), [])
        destination.rmdir()
        destination.symlink_to('absent')
        with self.assertRaises(FileExistsError):
            export_common.publish_exclusive(staging, destination)
        self.assertTrue(destination.is_symlink())
        destination.unlink()
        export_common.publish_exclusive(staging, destination)
        self.assertFalse(staging.exists())
        self.assertEqual((destination / 'payload').read_bytes(), b'new')

    def test_bundle_walk_rejects_links_outside_and_setuid_files(self):
        bundle = self.root / 'bundle'
        bundle.mkdir()
        (self.root / 'secret').write_text('outside')
        program = bundle / 'program'
        program.write_text('code')
        (bundle / 'link').symlink_to('program')
        self.assertEqual([entry[0] for entry in export_common.walk_bundle(bundle)], ['link', 'program'])
        for target in ('../secret', str(program)):
            with self.subTest(target=target):
                (bundle / 'bad').symlink_to(target)
                with self.assertRaises(RuntimeError):
                    list(export_common.walk_bundle(bundle))
                (bundle / 'bad').unlink()
        os.chmod(program, 0o4755)
        with self.assertRaises(RuntimeError):
            list(export_common.walk_bundle(bundle))


if __name__ == '__main__':
    unittest.main()
