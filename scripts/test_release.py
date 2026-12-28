"""Release decisions exercised before any credentials or uploads are available."""
import hashlib
import os
import unittest
from unittest.mock import patch

import release

from release import build_targets, plan, expected_assets, verify_existing, verify_manifest


class Publication(unittest.TestCase):
    def version(self, value="0.2.0", ref="refs/heads/main", event="push", tag=""):
        return plan(value, value, value, value, ref, event, tag)

    def test_main_and_tag_publish_one_canonical_version(self):
        for ref in ("refs/heads/main", "refs/tags/v0", "refs/tags/v0.2", "refs/tags/v0.2.0"):
            self.assertEqual(self.version(ref=ref), ("v0.2.0", True))
        self.assertEqual(self.version("1.2.3-rc.1", "refs/tags/v1.2.3-rc.1"), ("v1.2.3-rc.1", True))

    def test_manual_runs_never_publish_even_at_a_tag(self):
        self.assertEqual(len(build_targets("push", True)), 5)
        self.assertEqual(len(build_targets("workflow_dispatch", False)), 5)
        self.assertEqual([t["goos"] for t in build_targets("workflow_dispatch", True)], ["windows"])
        for ref in ("refs/heads/main", "refs/tags/v0.2.0", "refs/heads/test"):
            self.assertEqual(self.version(ref=ref, event="workflow_dispatch"), ("v0.2.0", False))
        self.assertEqual(self.version(event="workflow_dispatch", tag="v0.2.0"), ("v0.2.0", False))
        self.assertFalse(self.version(ref="refs/heads/other")[1])

    def test_main_retries_an_unclaimed_version_and_skips_tagged_versions(self):
        metadata = ["0.2.0"] * 4
        self.assertTrue(plan(*metadata, "refs/heads/main", "push", "", claimed=False)[1])
        self.assertFalse(plan(*metadata, "refs/heads/main", "push", "", claimed=True)[1])
        self.assertTrue(plan(*metadata, "refs/tags/v0.2.0", "push", "", claimed=True)[1])
        self.assertFalse(plan(*metadata, "refs/heads/main", "workflow_dispatch", "", claimed=False)[1])

    def test_rerunning_the_commit_that_claimed_the_tag_can_finish_it(self):
        old, new = "a" * 40, "b" * 40
        self.assertFalse(release.claimed_elsewhere("v0.2.0", old, []))
        with patch.object(release, "command", return_value=old):
            self.assertFalse(release.claimed_elsewhere("v0.2.0", old, ["v0.2.0"]))
            self.assertTrue(release.claimed_elsewhere("v0.2.0", new, ["v0.2.0"]))
        with patch.object(release, "command", return_value=new) as command:
            self.assertFalse(release.superseded("example/repo", "0.2.0", old, tagged=True))
            command.assert_not_called()

    def test_pre_tag_check_uses_live_main_not_event_checkout(self):
        old, new = "a" * 40, "b" * 40
        with patch.dict(os.environ, GITHUB_REF="refs/heads/main"):
            with patch.object(release, "command", side_effect=[new, "0.2.0"]) as command:
                self.assertTrue(release.superseded("example/repo", "0.2.0", old, tagged=False))
                self.assertIn("repos/example/repo/git/ref/heads/main", command.call_args_list[0].args)
                self.assertIn("?ref=" + new, " ".join(command.call_args_list[1].args))
            with patch.object(release, "command", return_value=old):
                self.assertFalse(release.superseded("example/repo", "0.2.0", old, tagged=False))
            with patch.object(release, "command", side_effect=[new, "0.3.0"]):
                self.assertFalse(release.superseded("example/repo", "0.2.0", old, tagged=False))

    def test_wrong_versions_never_change_artifact_identity(self):
        versions = ["0.2.0"] * 4
        for i in range(4):
            skewed = versions[:]
            skewed[i] = "0.2.1"
            with self.assertRaises(ValueError):
                plan(*skewed, "refs/heads/main", "push", "")
        for name in ("v0.2.1", "v0.1", "v3", "v0.2.0-pre", "vx", "v0.2.0\nx=bad"):
            with self.assertRaises(ValueError):
                self.version(ref="refs/tags/" + name)
        for version in ("0.2", "0.2.0/../dist", "0.2.0-", "02.4.0", "0.2.0\nx=y"):
            with self.assertRaises(ValueError):
                self.version(value=version)
        with self.assertRaises(ValueError):
            self.version(event="workflow_dispatch", tag="v1.9.0")

    def test_never_overwrite_a_release(self):
        files = expected_assets("0.2.0") | {"SHA256SUMS.txt"}
        self.assertEqual(len(files), 9)
        self.assertIn("Aperture-0.2.0-Windows-x64-unsigned.zip", files)
        release = {"draft": False, "assets": [{"name": f, "state": "uploaded", "size": 100} for f in files]}
        verify_existing(release, files)
        for change in ({"draft": True}, {"assets": []}, {"assets": release["assets"][:-1]}):
            with self.assertRaises(ValueError):
                verify_existing({**release, **change}, files)

    def test_desktop_inventory_is_bound_to_its_source(self):
        build = {"version": "0.2.0", "revision": "abcd", "platform": "darwin/amd64", "dirty": False}
        files = {"Contents/MacOS/Aperture": b"test"}
        item = {"path": next(iter(files)), "sha256": hashlib.sha256(b"test").hexdigest(), "bytes": 4}
        manifest = {"build": build, "files": [item]}
        verify_manifest(manifest, files, "0.2.0", "abcd")
        for bad in ({"revision": "other"}, {"dirty": True}, {"version": "0.1.0"}):
            with self.assertRaises(ValueError):
                verify_manifest({**manifest, "build": {**build, **bad}}, files, "0.2.0", "abcd")
        with self.assertRaises(ValueError):
            verify_manifest(manifest, {**files, "workspace.key": b"x"}, "0.2.0", "abcd")
        with self.assertRaises(ValueError):
            verify_manifest(manifest, {item["path"]: b"edit"}, "0.2.0", "abcd")


if __name__ == "__main__":
    unittest.main()
