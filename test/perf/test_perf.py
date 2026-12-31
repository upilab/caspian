"""Exercise the Linux benchmark contract without KVM, build tools, or downloads."""

import argparse
import errno
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import perf


class ReportTests(unittest.TestCase):
    """Reports preserve the method and do not manufacture comparable results."""

    def test_comparisons_require_identical_method_and_parameters(self) -> None:
        """A different duration unit, fixture, or method must not yield a ratio."""
        base = perf.new_report(argparse.Namespace(smoke=False))
        base["measurements"] = [perf.measurement("host", "compile.zstd.clean.wall", "s", {"jobs": 2}, [4.0])]
        other = perf.new_report(argparse.Namespace(smoke=False))
        row = perf.measurement("guest-work", "compile.zstd.clean.wall", "s", {"jobs": 2}, [5.0, 6.0, 7.0])
        other["measurements"] = [row]
        self.assertEqual(next(perf.comparisons(base, other, matched=True))[-1], "150.0%")
        row["parameters"] = {"jobs": 4}
        self.assertIn("Different workload", next(perf.comparisons(base, other, matched=True))[-1])
        other["method"] += 1
        self.assertIn("Different schema", next(perf.comparisons(base, other, matched=True))[-1])

    def test_guest_output_validates_summary(self) -> None:
        """A guest-provided median is not trusted and bad samples do not enter the report."""
        report = perf.new_report(argparse.Namespace(smoke=True))
        guest = perf.new_report(argparse.Namespace(smoke=True))
        with tempfile.TemporaryDirectory() as work:
            guest["systems"]["guest-shared"] = {}
            guest["measurements"] = list(perf.disk("guest-shared", Path(work), True, 1))
        guest["measurements"][0]["median"] = -1
        perf.add_guest(report, "guest-shared", json.dumps(guest))
        self.assertGreater(report["measurements"][0]["median"], 0)
        guest["measurements"][0]["samples"] = [-1]
        with self.assertRaises(perf.ProbeError):
            perf.add_guest(report, "guest-shared", json.dumps(guest))
        with self.assertRaises(ValueError):
            perf.read_json('{"invalid": 1e500}')

    def test_unavailable_direct_io_is_not_buffered_io(self) -> None:
        """Unsupported direct reads stay skipped while the buffered workload can run."""
        original = os.open

        def buffered_only(path: str, flags: int, mode: int = 0o777, *, dir_fd: int | None = None) -> int:
            """Simulate a filesystem rejecting direct I/O."""
            if flags & os.O_DIRECT:
                raise OSError(errno.EINVAL, "unsupported")
            return original(path, flags, mode, dir_fd=dir_fd)

        with tempfile.TemporaryDirectory() as work, patch.object(perf.os, "open", buffered_only):
            rows = {row["workload"]: row for row in perf.disk("host", Path(work), True, 1)}
        self.assertEqual(rows["disk.direct_read"]["status"], "skipped")
        self.assertEqual(rows["disk.buffered_read"]["status"], "ok")

    def test_bounded_subprocess_output(self) -> None:
        """A large structured response fails without consuming unlimited memory or writing a huge log."""
        with tempfile.TemporaryDirectory() as work:
            log = Path(work) / "output.log"
            with self.assertRaisesRegex(perf.ProbeError, "exceeded the limit"):
                perf.command([sys.executable, "-c", "print('a' * 1000000)"], separate_stderr=True, log=log)
            self.assertEqual(log.stat().st_size, perf.LIMIT)
        with self.assertRaises(subprocess.TimeoutExpired):
            perf.command([sys.executable, "-c", "import time; time.sleep(30)"], timeout=0.1)

    def test_wrong_archive_is_refused(self) -> None:
        """A correctly named file is not enough to start the Zstandard build."""
        with tempfile.TemporaryDirectory() as work:
            inputs = Path(work)
            (inputs / perf.ARCHIVE).write_bytes(b"not a Zstandard archive")
            with self.assertRaisesRegex(perf.ProbeError, "SHA-256 mismatch"):
                perf.archive_path(inputs)

    def test_download_stages_only_the_verified_source(self) -> None:
        """The download uses the setup time limit and never stages unverified bytes for the VM."""
        source = b"test fixture"

        def fetch(argv: list[str], timeout: int) -> str:
            """Stand in for curl without network access."""
            self.assertEqual(argv[-1], perf.ARCHIVE_URL)
            self.assertEqual(timeout, 12)
            Path(argv[argv.index("--output") + 1]).write_bytes(source)
            return ""

        with tempfile.TemporaryDirectory() as work, patch.object(perf, "command", side_effect=fetch):
            inputs = Path(work)
            with self.assertRaisesRegex(perf.ProbeError, "SHA-256 mismatch"):
                perf.download_archive(inputs, 12)
            self.assertFalse((inputs / perf.ARCHIVE).exists())
            with patch.object(perf, "ARCHIVE_SHA256", perf.hashlib.sha256(source).hexdigest()):
                archive = perf.download_archive(inputs, 12)
                self.assertEqual(archive, perf.archive_path(inputs))
                self.assertEqual(archive.read_bytes(), source)
                self.assertEqual(list(inputs.iterdir()), [archive])

    def test_build_tool_preflight_checks_only_the_tools_needed(self) -> None:
        """Offline builds need the compiler and archiver, but not curl or GNU time."""
        with patch.object(perf.shutil, "which", side_effect=lambda name: None if name in ("curl", "time") else name):
            perf.build_preflight()
            with self.assertRaisesRegex(perf.SkipProbe, "missing build prerequisites: curl"):
                perf.build_preflight(download=True)
        with (
            patch.object(perf.shutil, "which", side_effect=lambda name: None if name in ("gcc", "ar") else name),
            self.assertRaisesRegex(perf.SkipProbe, "missing build prerequisites: gcc, ar"),
        ):
            perf.build_preflight(download=True)

    def test_zstd_build_uses_pinned_targets_and_separate_budgets(self) -> None:
        """Run the same fixed Zstandard targets twice after untimed extraction."""
        args = argparse.Namespace(smoke=False, jobs=8, inputs=None, setup_timeout=1700, build_timeout=21600)
        with (
            tempfile.TemporaryDirectory() as work,
            patch.object(perf, "build_preflight"),
            patch.object(perf, "archive_path", return_value=Path(perf.ARCHIVE)),
            patch.object(perf, "version", return_value=None),
            patch.object(perf.shutil, "disk_usage") as usage,
            patch.object(perf, "command") as cmd,
        ):
            usage.return_value.free = 20 * 1024**3
            root = Path(work)
            for artifact in ("programs/zstd", "lib/libzstd.a"):
                path = root / perf.ZSTD / artifact
                path.parent.mkdir(parents=True, exist_ok=True)
                path.touch()
            rows = {row["workload"]: row for row in perf.compile_project("host", root, args)}
            self.assertEqual([call.args[1] for call in cmd.call_args_list], [1700, 21600, 21600])
            clean, rebuild = [call.args[0] for call in cmd.call_args_list[1:]]
            self.assertEqual(clean, rebuild)
            self.assertEqual(clean, ["make", "-C", str(root / perf.ZSTD), "-j8", *perf.ZSTD_FLAGS, *perf.ZSTD_TARGETS])
            self.assertEqual(rows["compile.zstd.clean.wall"]["status"], "ok")
            self.assertEqual(rows["compile.zstd.rebuild.wall"]["status"], "ok")

    def test_cli_writes_both_reports_and_cleans_scratch(self) -> None:
        """Exercise disk, HTTP, and comparison through the portable CLI without build tools."""
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            out = root / "results"
            cmd = [sys.executable, perf.__file__]
            subprocess.run(
                [*cmd, "run", "--host", "--smoke", "--scratch", work, "--samples", "1", "--output", str(out)],
                check=True,
                capture_output=True,
                timeout=30,
            )
            report = json.loads((out / "report.json").read_text())
            self.assertEqual(report["status"], "complete")
            rows = {row["workload"]: row for row in report["measurements"]}
            for name in ("disk.write_sync", "http.latency", "http.throughput"):
                self.assertEqual(rows[name]["status"], "ok")
                self.assertEqual(len(rows[name]["samples"]), 1)
            self.assertFalse(any(name.startswith("compile.") for name in rows))
            markdown = (out / "report.md").read_text()
            self.assertIn(f"Started (UTC): {report['started_utc']}", markdown)
            self.assertIn(f"Finished (UTC): {report['finished_utc']}", markdown)
            self.assertGreaterEqual(report["finished_utc"], report["started_utc"])
            self.assertEqual(report["mode"], "host")
            self.assertEqual(list(root.iterdir()), [out])
            compare = subprocess.run(
                [*cmd, "compare", out / "report.json", out / "report.json"],
                check=True,
                capture_output=True,
                text=True,
                timeout=10,
            )
            self.assertIn("100.0%", compare.stdout)

    def test_default_archive_directory_contains_location_and_date(self) -> None:
        """Use a dated directory without requiring the caller to choose its name."""
        with tempfile.TemporaryDirectory() as work, patch.object(perf, "local"):
            status = perf.main(
                [
                    "run",
                    "--host",
                    "--smoke",
                    "--label",
                    "linux-test",
                    "--scratch",
                    work,
                    "--output",
                    str(Path(work) / "explicit"),
                ]
            )
            self.assertEqual(status, 0)
            report = json.loads((Path(work) / "explicit/report.json").read_text())
            self.assertEqual(report["run_label"], "linux-test")
        with tempfile.TemporaryDirectory() as work:
            result = subprocess.run(
                [sys.executable, perf.__file__, "run", "--host", "--smoke", "--samples", "1", "--label", "linux-test"],
                cwd=work,
                capture_output=True,
                timeout=30,
            )
            self.assertEqual(result.returncode, 0)
            (directory,) = Path(work).iterdir()
            report = json.loads((directory / "report.json").read_text())
            stamp = perf.datetime.datetime.fromisoformat(report["started_utc"]).strftime("%Y%m%dT%H%M%S.%fZ")
            self.assertEqual(directory.name, f"perf-linux-test-host-smoke-{stamp}")

    def test_caspian_unavailable_preserves_host_results(self) -> None:
        """An explicit VM request must never silently pass with host-only results."""
        with tempfile.TemporaryDirectory() as work:
            out = Path(work) / "results"
            status = perf.main(
                [
                    "run",
                    "--caspian",
                    "--smoke",
                    "--samples",
                    "1",
                    "--scratch",
                    work,
                    "--caspian-bin",
                    str(Path(work) / "missing"),
                    "--output",
                    str(out),
                ]
            )
            report = json.loads((out / "report.json").read_text())
            self.assertEqual(status, 1)
            self.assertEqual(report["status"], "incomplete")
            self.assertIn("host", report["systems"])
            self.assertIn("executable not found", report["measurements"][-1]["reason"])
            checkpoint = json.loads((out / "host.partial.json").read_text())
            self.assertEqual(checkpoint["status"], "partial")
            self.assertEqual(checkpoint["measurements"], report["measurements"][:-1])
            self.assertIn("checkpoint_utc", checkpoint)

    def test_isolated_caspian_cleanup_after_start_failure(self) -> None:
        """Clean up the disposable instance even when start fails after create."""
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            outputs = root / "results"
            outputs.mkdir()
            args = argparse.Namespace(
                scratch=root,
                jobs=2,
                vm_memory=4,
                setup_timeout=1800,
                shared=True,
                containerfile=Path(perf.__file__).with_name("Containerfile"),
                smoke=True,
            )
            report = perf.new_report(args)
            report["systems"]["host"] = {}
            calls = []

            def fake_command(argv: list[str], *_args: object, **kwargs: dict) -> str:
                """Fail start and inspect the isolated HOME used by every Caspian call."""
                if argv[0] == "cp":
                    return ""
                env = kwargs["env"]
                self.assertEqual(Path(env["HOME"]).parent.parent, root)
                self.assertNotIn("GITLAB_TOKEN", env)
                action = argv[3:]
                calls.append(action)
                if action == ["start", "main"]:
                    raise perf.ProbeError("simulated start failure")
                if argv[1:] == ["--version"]:
                    return "caspian test"
                if action == ["image", "build"]:
                    host = Path(env["HOME"]) / ".caspian"
                    project = Path(argv[2])
                    self.assertIn("memory: 4GB", (host / "host.yaml").read_text())
                    config = (project / "caspian.yaml").read_text()
                    self.assertIn("org: personal", config)
                    self.assertIn("18080: auto", config)
                    self.assertIn("./share:/bench-shared", config)
                    self.assertTrue((project / "caspian/image/Containerfile").is_file())
                    self.assertFalse((project / "caspian.toml").exists())
                return ""

            with (
                patch.object(perf, "instance_preflight", return_value=("/mock/caspian", root)),
                patch.object(perf, "command", side_effect=fake_command),
                self.assertRaisesRegex(perf.ProbeError, "simulated start failure"),
            ):
                perf.caspian(report, args, outputs)
            self.assertEqual(calls[-1], ["rm", "main", "--force"])
            self.assertEqual(list(root.iterdir()), [outputs])
            self.assertEqual(report["measurements"][-1]["status"], "failed")
