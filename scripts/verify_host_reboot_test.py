import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

try:
    from scripts import verify_host_reboot as reboot
except ModuleNotFoundError:
    import verify_host_reboot as reboot


def services():
    return {
        name: {
            "Service": name,
            "State": "exited" if name in reboot.INIT else "running",
            "ExitCode": 0,
            "Health": "healthy" if name in reboot.HEALTHY else "",
            "Image": name + "@sha256:" + "f" * 64,
        }
        for name in reboot.INIT | reboot.RUNNING
    }


def snapshot():
    return dict(machine="host", boot="a" * 64, time=500, environment="env",
                compose="config", cli="binary", launcher="launcher", images="pins")


class RebootTests(unittest.TestCase):
    def test_only_new_boot_on_same_unchanged_host_passes(self):
        baseline = snapshot()
        current = dict(baseline, boot="b" * 64, time=600)
        reboot.compare(baseline, current)
        for key in ("machine", "environment", "compose", "cli", "launcher", "images"):
            with self.subTest(key=key), self.assertRaisesRegex(reboot.CheckFailed, key):
                reboot.compare(baseline, dict(current, **{key: "changed"}))
        for bad in (baseline, dict(current, time=499), dict(current, time=87000)):
            with self.assertRaises(reboot.CheckFailed):
                reboot.compare(baseline, bad)
        for invalid in (None, {}, dict(baseline, boot=""), dict(baseline, time=True)):
            with self.assertRaises(reboot.CheckFailed):
                reboot.compare(invalid, current)

    def test_compose_formats_and_order_give_same_result(self):
        rows = list(services().values())
        expected = reboot.inventory(json.dumps(rows))
        self.assertEqual(expected, reboot.inventory("\n".join(map(json.dumps, reversed(rows)))))
        rows[0]["Image"] = "different@sha256:" + "e" * 64
        self.assertNotEqual(expected, reboot.inventory(json.dumps(rows)))

    def test_incomplete_or_unhealthy_compose_rejected(self):
        for name, changes in (
            ("postgres-migrations", dict(ExitCode=1)),
            ("ome-config", dict(State="running")),
            ("viewer", dict(State="exited")),
            ("transcoder-public", dict(Health="unhealthy")),
            ("bitriver-live", dict(Health="starting")),
            ("redis", dict(Health="")),
            ("ome", dict(Image="tag-only")),
        ):
            rows = services()
            rows[name].update(changes)
            with self.subTest(name=name), self.assertRaisesRegex(reboot.CheckFailed, name):
                reboot.inventory(json.dumps(list(rows.values())))
        rows = list(services().values())
        for invalid in (rows[1:], rows + rows[:1]):
            with self.assertRaises(reboot.CheckFailed):
                reboot.inventory(json.dumps(invalid))

    def test_private_command_diagnostics_stay_private(self):
        failure = subprocess.CalledProcessError(1, "private", output="private", stderr="private")
        with patch.object(subprocess, "run", side_effect=failure):
            with self.assertRaisesRegex(reboot.CheckFailed, "^smoke failed$"):
                reboot.run("smoke failed", "private")

    @unittest.skipUnless(sys.platform.startswith("linux"), "requires Linux file modes")
    def test_exclusive_private_state_and_no_symlink_reads(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "baseline"
            args = ["verify_host_reboot.py", "before", "--state", str(path)]
            with patch.object(sys, "argv", args), patch.object(reboot, "check_host", return_value=snapshot()):
                with patch("builtins.print") as output:
                    reboot.main()
                self.assertNotIn("binary", str(output.call_args))
                with self.assertRaisesRegex(SystemExit, "new baseline"):
                    reboot.main()
            self.assertEqual(reboot.load_baseline(path), snapshot())
            link = path.with_name("link")
            link.symlink_to(path)
            with self.assertRaises(OSError):
                reboot.load_baseline(link)
            os.chmod(path, 0o644)
            with self.assertRaises(reboot.CheckFailed):
                reboot.load_baseline(path)


if __name__ == "__main__":
    unittest.main()
