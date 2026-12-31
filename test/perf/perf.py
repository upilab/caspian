#!/usr/bin/env python3
"""Run repeatable Linux benchmarks without changing the Phase 1 tests.

Usage: perf.py {check,run,compare} --help
"""

import argparse
import contextlib
import datetime
import errno
import fcntl
import hashlib
import html
import http.client
import http.server
import json
import math
import mmap
import os
import platform
import re
import resource
import selectors
import shutil
import signal
import statistics
import subprocess
import sys
import tempfile
import threading
import time
from collections.abc import Callable, Iterator
from pathlib import Path
from typing import BinaryIO

SCHEMA = 1
METHOD = 2
MIB = 1 << 20
ZSTD = "zstd-1.5.7"
ARCHIVE = ZSTD + ".tar.gz"
ARCHIVE_URL = f"https://github.com/facebook/zstd/releases/download/v{ZSTD.removeprefix('zstd-')}/{ARCHIVE}"
ARCHIVE_SHA256 = "eb33e51f49a15e023950cd7825ca74a4a2b43db8354825ac24fc1b7ee09e6fa3"
TOOLS = ("gcc", "make", "ld", "as", "ar", "tar", "gzip")
ZSTD_FLAGS = ("CC=gcc", "AR=ar", "HAVE_PTHREAD=1", "HAVE_ZLIB=0", "HAVE_LZMA=0", "HAVE_LZ4=0", "ZSTD_LEGACY_SUPPORT=0")
ZSTD_TARGETS = ("lib-release", "zstd-release")
LIMIT = 256 * 1024
BUILD_TIMEOUT = 7200
SETUP_TIMEOUT = 1800
SAMPLE_TIMEOUT = 180
PORT = 18080


class ProbeError(Exception):
    """A check failed and can be recorded without stopping unrelated checks."""


class SkipProbe(ProbeError):
    """A prerequisite is unavailable or the filesystem does not support a mode."""


def clean(text: str) -> str:
    """Keep terminal control characters out of messages and rendered reports."""
    return "".join(c if c.isprintable() or c in "\n\t" else "?" for c in text)


def file_text(path: str) -> str | None:
    """Read an optional Linux system information file."""
    try:
        return Path(path).read_text(errors="replace").strip()
    except OSError:
        return None


def command(
    argv: list[str],
    timeout: float = 30,
    *,
    env: dict | None = None,
    source: BinaryIO | None = None,
    log: Path | None = None,
    separate_stderr: bool = False,
) -> str:
    """Drain bounded output and stop the process group on timeout or interrupt."""
    with (
        subprocess.Popen(
            argv,
            env=env,
            stdin=source or subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE if separate_stderr else subprocess.STDOUT,
            start_new_session=True,
        ) as proc,
        selectors.DefaultSelector() as selector,
    ):
        streams = {"stdout": bytearray(), "stderr": bytearray()}
        truncated = set()
        for name in streams:
            if pipe := getattr(proc, name):
                selector.register(pipe, selectors.EVENT_READ, name)
        deadline = time.monotonic() + timeout
        try:
            while selector.get_map():
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise subprocess.TimeoutExpired(argv, timeout)
                for key, _ in selector.select(remaining):
                    if not (chunk := os.read(key.fd, 65536)):
                        selector.unregister(key.fileobj)
                        continue
                    dest = streams[key.data]
                    dest.extend(chunk)
                    if len(dest) > LIMIT:
                        del dest[: len(dest) - LIMIT]
                        truncated.add(key.data)
            status = proc.wait(timeout=max(0, deadline - time.monotonic()))
        except BaseException:
            with contextlib.suppress(ProcessLookupError):
                os.killpg(proc.pid, signal.SIGTERM)
            try:
                proc.wait(timeout=2)
            except subprocess.TimeoutExpired:
                pass
            with contextlib.suppress(ProcessLookupError):
                os.killpg(proc.pid, signal.SIGKILL)
            raise
        finally:
            if log is not None:
                log.write_text(clean((streams["stdout"] + streams["stderr"]).decode(errors="replace")))
        text = streams["stdout"].decode(errors="replace")
        if status:
            message = f"exit {status} (see {log.name})" if log else f"exit {status}: {clean(text[-320:]).strip()}"
            raise ProbeError(message)
        if separate_stderr and "stdout" in truncated:
            raise ProbeError("structured command output exceeded the limit")
        return text.strip()


def digest(path: Path) -> str:
    """Return the SHA-256 of a file without loading it into memory."""
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def version(*argv: str) -> str | None:
    """Report a tool version when the tool is available."""
    try:
        return clean(command(list(argv))).split("\n", 1)[0][:200]
    except (OSError, ProbeError, subprocess.TimeoutExpired):
        return None


def system(scratch: Path) -> dict:
    """Describe the machine as visible to this process, without names or serial numbers."""
    cpu = file_text("/proc/cpuinfo") or ""
    mem = dict(re.findall(r"^(MemTotal|MemAvailable|SwapTotal):\s+(\d+) kB", file_text("/proc/meminfo") or "", re.M))
    cgroup = re.search(r"^0::(/.*)$", file_text("/proc/self/cgroup") or "", re.M)
    limits = {}
    if cgroup:
        base = Path("/sys/fs/cgroup")
        leaf = base / cgroup[1].lstrip("/")
        # Report visible ancestor constraints too; a parent can limit the leaf.
        paths = [leaf, *(p for p in leaf.parents if p == base or base in p.parents)]
        for name in ("memory.max", "memory.swap.max", "cpu.max"):
            limits[name] = [value for p in paths if (value := file_text(str(p / name))) is not None]
    distro = re.search(r"^PRETTY_NAME=(.*)$", file_text("/etc/os-release") or "", re.M)
    release = platform.release().lower()
    wsl = "microsoft" in release
    virtualization = version("systemd-detect-virt")
    if wsl:
        virtualization = "wsl2" if "wsl2" in release or "microsoft-standard" in release else "wsl"
    return {
        "distro": distro[1].strip('"') if distro else None,
        "kernel": platform.release(),
        "architecture": platform.machine(),
        "cpu_model": next(iter(re.findall(r"^model name\s*:\s*(.+)", cpu, re.M)), None),
        "online_cpus": os.cpu_count(),
        "available_cpus": len(os.sched_getaffinity(0)),
        "memory_bytes": {k: int(v) * 1024 for k, v in mem.items()},
        "cgroup_v2_visible_limits": limits,
        "virtualization": virtualization,
        "wsl_networking": version("wslinfo", "--networking-mode") if wsl else None,
        "filesystem": version("findmnt", "-n", "-o", "FSTYPE", "-T", str(scratch)),
        "free_bytes": shutil.disk_usage(scratch).free,
        "load_average": os.getloadavg(),
        "python": platform.python_version(),
        "caspian": version("caspian", "--version"),
    }


def measurement(
    location: str,
    workload: str,
    unit: str,
    parameters: dict,
    samples: list[float],
    *,
    status: str = "ok",
    reason: str = "",
) -> dict:
    """Keep measurements and missing results in one versioned format."""
    return {
        "location": location,
        "workload": workload,
        "unit": unit,
        "parameters": parameters,
        "samples": samples,
        "median": statistics.median(samples) if samples else None,
        "min": min(samples) if samples else None,
        "max": max(samples) if samples else None,
        "status": status,
        "reason": clean(reason),
    }


def repeated(
    location: str,
    workload: str,
    unit: str,
    parameters: dict,
    count: int,
    probe: Callable[[], float],
) -> dict:
    """Run one untimed warm-up and retain each measured sample, even after a failure."""
    values = []
    parameters = {**parameters, "samples": count, "warmups": 1}
    try:
        for index in range(count + 1):
            with probe_deadline(SAMPLE_TIMEOUT):
                value = probe()
            if index:
                values.append(value)
        return measurement(location, workload, unit, parameters, values)
    except (ProbeError, OSError, http.client.HTTPException) as exc:
        return measurement(
            location,
            workload,
            unit,
            parameters,
            values,
            status="skipped" if isinstance(exc, SkipProbe) else "failed",
            reason=str(exc),
        )


@contextlib.contextmanager
def probe_deadline(seconds: int) -> Iterator[None]:
    """Bound a synchronous probe, including stalled filesystem or HTTP operations."""

    def expired(_signal: int, _frame: object) -> None:
        """Abort the current sample."""
        raise ProbeError(f"probe exceeded {seconds} seconds")

    saved = signal.signal(signal.SIGALRM, expired)
    signal.setitimer(signal.ITIMER_REAL, seconds)
    try:
        yield
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, saved)


def sequential(path: Path, payload: mmap.mmap, size: int, phase: str) -> float:
    """Measure synchronized writes or aligned direct reads, never an implicit fallback."""
    direct = phase == "direct_read"
    reading = direct or phase == "buffered_read"
    flags = os.O_RDONLY if reading else os.O_WRONLY
    if direct:
        flags |= os.O_DIRECT
    if phase == "write_sync":
        flags |= os.O_CREAT | os.O_EXCL
    try:
        fd = os.open(path, flags, 0o600)
        try:
            start = time.monotonic()
            for _ in range(size // len(payload)):
                done = os.readv(fd, [payload]) if reading else os.write(fd, payload)
                if done != len(payload):
                    raise ProbeError("short disk I/O")
            if not reading:
                os.fdatasync(fd)
            return size / MIB / (time.monotonic() - start)
        finally:
            os.close(fd)
    except OSError as exc:
        if direct and exc.errno in (errno.EINVAL, errno.EOPNOTSUPP, errno.ENOSYS):
            raise SkipProbe("aligned O_DIRECT read is not supported on this filesystem") from exc
        raise


def disk(location: str, root: Path, smoke: bool, count: int) -> Iterator[dict]:
    """Measure simple sequential and small-file filesystem workloads."""
    size = (4 if smoke else 128) * MIB
    path = root / "sequential.bin"
    with mmap.mmap(-1, MIB) as buffer:
        buffer[:] = os.urandom(MIB)

        def large(phase: str) -> float:
            """Prepare the input outside the timed interval when it is needed."""
            if phase == "write_sync":
                path.unlink(missing_ok=True)
            elif not path.exists() or path.stat().st_size != size:
                path.unlink(missing_ok=True)
                sequential(path, buffer, size, "write_sync")
            return sequential(path, buffer, size, phase)

        for phase in ("write_sync", "rewrite_sync", "direct_read", "buffered_read"):
            yield repeated(
                location,
                "disk." + phase,
                "MiB/s",
                {"bytes": size, "block_bytes": MIB},
                count,
                lambda phase=phase: large(phase),
            )
    path.unlink(missing_ok=True)
    files = 40 if smoke else 20000
    tree = root / "small"
    data = os.urandom(4096)

    def create() -> None:
        """Use a fixed directory fanout and no per-file sync."""
        tree.mkdir()
        for i in range(0, files, 100):
            folder = tree / str(i)
            folder.mkdir()
            for j in range(i, min(i + 100, files)):
                (folder / str(j)).write_bytes(data)

    def small(phase: str) -> float:
        """Measure one operation with the same input tree each time."""
        if tree.exists():
            shutil.rmtree(tree)
        if phase != "create":
            create()
        start = time.monotonic()
        if phase == "delete":
            shutil.rmtree(tree)
        elif phase == "create":
            create()
        else:
            for folder in tree.iterdir():
                for entry in folder.iterdir():
                    entry.stat() if phase == "list_stat" else entry.read_bytes()
        return files / (time.monotonic() - start)

    for phase in ("create", "list_stat", "read", "delete"):
        yield repeated(
            location,
            "disk.small_" + phase,
            "files/s",
            {"files": files, "file_bytes": len(data)},
            count,
            lambda phase=phase: small(phase),
        )


class HTTPProbe(http.server.BaseHTTPRequestHandler):
    """Serve only fixed benchmark payloads, never files from the machine."""

    payload = b""

    def do_GET(self) -> None:
        """Send the payload with a known length."""
        if self.path not in ("/small", "/large"):
            self.send_error(404)
            return
        data = self.payload if self.path == "/large" else self.payload[:32]
        self.send_response(200)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, _format: str, *_args: object) -> None:
        """Do not log individual requests."""


def http_server(port: int, size: int) -> http.server.HTTPServer:
    """Listen on IPv4 loopback only."""
    handler = type("Payload", (HTTPProbe,), {"payload": os.urandom(size)})
    return http.server.HTTPServer(("127.0.0.1", port), handler)


def http_request(port: int, path: str, size: int) -> None:
    """Read one complete bounded response without proxies or redirects."""
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=3)
    try:
        conn.request("GET", path)
        response = conn.getresponse()
        if response.status != 200 or response.getheader("Content-Length") != str(size):
            raise ProbeError("unexpected HTTP status or payload length")
        remaining = size
        deadline = time.monotonic() + 10
        while remaining:
            if time.monotonic() >= deadline:
                raise ProbeError("HTTP response exceeded its deadline")
            block = response.read1(min(65536, remaining))
            if not block:
                raise ProbeError("short HTTP response")
            remaining -= len(block)
    finally:
        conn.close()


def network(location: str, port: int, payload_bytes: int, count: int) -> Iterator[dict]:
    """Measure fresh connections for both latency and transfer rate."""
    for path, size, requests, unit in (("/small", 32, 10, "ms"), ("/large", payload_bytes, 4, "MiB/s")):

        def transfer(path: str = path, size: int = size, requests: int = requests) -> float:
            """Time the same request sequence on host, VM or forwarded paths."""
            start = time.monotonic()
            for _ in range(requests):
                http_request(port, path, size)
            elapsed = time.monotonic() - start
            return elapsed * 1000 / requests if path == "/small" else size * requests / MIB / elapsed

        workload = "latency" if path == "/small" else "throughput"
        yield repeated(location, "http." + workload, unit, {"bytes": size, "requests": requests}, count, transfer)


def archive_path(inputs: Path | None) -> Path:
    """Accept only the reference archive verified against the runner's pinned hash."""
    if inputs is None or not (archive := inputs / ARCHIVE).is_file():
        raise SkipProbe(f"{ARCHIVE} was not staged")
    verify_archive(archive)
    return archive


def verify_archive(archive: Path) -> None:
    """Refuse to extract or stage a file that differs from the pinned release."""
    if digest(archive) != ARCHIVE_SHA256:
        raise ProbeError(f"SHA-256 mismatch for {ARCHIVE}")


def download_archive(inputs: Path, timeout: int) -> Path:
    """Publish the archive for VM staging only after a bounded, verified download."""
    archive = inputs / ARCHIVE
    pending = archive.with_suffix(".part")
    print(f"host: downloading {ARCHIVE}", file=sys.stderr, flush=True)
    command(
        [
            "curl",
            "--disable",
            "--fail",
            "--silent",
            "--show-error",
            "--location",
            "--proto",
            "=https",
            "--proto-redir",
            "=https",
            "--max-filesize",
            str(4 * MIB),
            "--output",
            str(pending),
            ARCHIVE_URL,
        ],
        timeout,
    )
    verify_archive(pending)
    return pending.replace(archive)


def build_preflight(*, download: bool = False) -> None:
    """Catch missing build tools, including curl if the host must fetch the source."""
    tools = (*TOOLS, "curl") if download else TOOLS
    missing = [tool for tool in tools if not shutil.which(tool)]
    if missing:
        raise SkipProbe("missing build prerequisites: " + ", ".join(missing))


def compile_project(
    location: str, root: Path, args: argparse.Namespace, download_dir: Path | None = None
) -> Iterator[dict]:
    """Compile the pinned Zstandard CLI and library offline."""
    name = "compile.zstd"
    params: dict = {
        "jobs": args.jobs,
        "architecture": platform.machine(),
        "source_sha256": ARCHIVE_SHA256,
        "targets": list(ZSTD_TARGETS),
        "make_flags": list(ZSTD_FLAGS),
    }
    phase = "clean"
    step = "preflight"
    try:
        build_preflight(download=download_dir is not None)
        check_space(root)
        step = "source"
        archive = download_archive(download_dir, args.setup_timeout) if download_dir else archive_path(args.inputs)
        params["toolchain"] = {tool: version(tool, "--version") for tool in ("gcc", "make", "ld", "as", "ar")}
        # Do not inherit compiler flags, Make flags, or compiler cache settings from the caller.
        env = {"PATH": os.environ["PATH"], "HOME": str(root), "LC_ALL": "C", "TZ": "UTC", "CCACHE_DISABLE": "1"}
        step = "extract"
        print(f"{location}: extracting the pinned Zstandard source", file=sys.stderr, flush=True)
        command(["tar", "-xf", str(archive), "-C", str(root)], args.setup_timeout, env=env, log=root / "extract.log")
        source = root / ZSTD
        cmd = ["make", "-C", str(source), f"-j{args.jobs}", *ZSTD_FLAGS, *ZSTD_TARGETS]
        gnu_time = Path("/usr/bin/time").is_file() and (version("/usr/bin/time", "--version") or "").startswith(
            "time (GNU"
        )
        for phase in ("clean", "rebuild"):
            step = phase
            timing = root / "time.txt"
            argv = ["/usr/bin/time", "-f", "%M", "-o", str(timing), *cmd] if gnu_time else cmd
            before = resource.getrusage(resource.RUSAGE_CHILDREN)
            print(f"{location}: {phase} build ({name.removeprefix('compile.')})", file=sys.stderr, flush=True)
            start = time.monotonic()
            command(argv, args.build_timeout, env=env, log=root / f"{phase}.log")
            elapsed = time.monotonic() - start
            after = resource.getrusage(resource.RUSAGE_CHILDREN)
            if not (source / "programs/zstd").is_file() or not (source / "lib/libzstd.a").is_file():
                raise ProbeError("the build did not produce the Zstandard CLI and static library")
            cpu = (after.ru_utime - before.ru_utime) + (after.ru_stime - before.ru_stime)
            yield measurement(location, f"{name}.{phase}.wall", "s", params, [elapsed])
            yield measurement(location, f"{name}.{phase}.cpu", "s", params, [cpu])
            if gnu_time:
                yield measurement(
                    location, f"{name}.{phase}.max_process_rss", "MiB", params, [int(timing.read_text().strip()) / 1024]
                )
            else:
                yield measurement(
                    location,
                    f"{name}.{phase}.max_process_rss",
                    "MiB",
                    params,
                    [],
                    status="skipped",
                    reason="GNU time is not installed",
                )
    except (OSError, ProbeError, subprocess.TimeoutExpired, ValueError) as exc:
        log = root / f"{step}.log"
        reason = f"{step}: {exc}"
        if log.is_file():
            reason += "\n" + log.read_text()[-2000:]
        status = "skipped" if isinstance(exc, SkipProbe) else "failed"
        yield measurement(location, f"{name}.{phase}.wall", "s", params, [], status=status, reason=reason)


def payload_size(args: argparse.Namespace) -> int:
    """Keep the payload identical on all paths within a profile."""
    return (1 if args.smoke else 16) * MIB


def local(report: dict, location: str, args: argparse.Namespace, download_dir: Path | None = None) -> None:
    """Run the same probes on native Linux, WSL2 or in the VM."""
    report["systems"][location] = system(args.scratch)
    with tempfile.TemporaryDirectory(prefix="lp-", dir=args.scratch) as work:
        root = Path(work)
        report["measurements"].extend(disk(location, root, args.smoke, args.samples))
        if location == "guest-shared":
            return
        with http_server(0, payload_size(args)) as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                report["measurements"].extend(network(location, server.server_port, payload_size(args), args.samples))
            finally:
                server.shutdown()
                thread.join()
        if not args.smoke:
            report["measurements"].extend(compile_project(location, root, args, download_dir))


def instance_preflight(args: argparse.Namespace) -> tuple[str, Path]:
    """Find the installation without looking at the developer's Caspian configuration."""
    exe = shutil.which(args.caspian_bin)
    if not exe:
        raise SkipProbe(f"Caspian executable not found: {args.caspian_bin}")
    try:
        fd = os.open("/dev/kvm", os.O_RDWR | os.O_CLOEXEC)
        try:
            if fcntl.ioctl(fd, 0xAE00) != 12:  # Linux KVM_GET_API_VERSION.
                raise SkipProbe("Caspian needs KVM API version 12")
        finally:
            os.close(fd)
    except OSError as exc:
        raise SkipProbe(f"Caspian cannot open the KVM interface: {exc.strerror}") from exc
    for tool in ("ssh", "scp", "cp"):
        if not shutil.which(tool):
            raise SkipProbe(f"Caspian mode needs {tool}")
    components = args.components or Path.home() / ".caspian/components"
    if not components.is_dir():
        raise SkipProbe("install the release components first or pass --components")
    if not args.containerfile.is_file():
        raise SkipProbe("stage the benchmark Containerfile beside perf.py or pass --containerfile")
    if not args.smoke and shutil.disk_usage(args.scratch).free < 16 * 1024 * MIB:
        raise SkipProbe("Caspian reference runs need 16 GiB of free host scratch space")
    return str(Path(exe).resolve()), components.resolve()


def read_json(text: str) -> dict:
    """Reject nonfinite numbers and other invalid JSON at report boundaries."""

    def invalid(value: str) -> None:
        """Refuse the nonstandard NaN and infinity tokens."""
        raise ValueError(f"not a JSON number: {value}")

    def finite(value: str) -> float:
        """Reject numbers that overflow the report's numeric representation."""
        n = float(value)
        if not math.isfinite(n):
            invalid(value)
        return n

    return json.loads(text, parse_constant=invalid, parse_float=finite)


def add_guest(report: dict, location: str, text: str) -> None:
    """Accept only report data from the VM, not paths or commands to use on the host."""
    try:
        data = read_json(text)
        rows = data["measurements"]
        if (
            data["runner_sha256"] != report["runner_sha256"]
            or data["schema"] != SCHEMA
            or data["method"] != METHOD
            or data["profile"] != report["profile"]
            or not isinstance(data["systems"][location], dict)
            or not 1 <= len(rows) <= 20
        ):
            raise ValueError
        ids = set()
        for row in rows:
            samples = row["samples"]
            if (
                row["location"] != location
                or not re.fullmatch(r"[a-z0-9_.]+", row["workload"])
                or row["workload"] in ids
                or row["status"] not in ("ok", "skipped", "failed")
                or row["unit"] not in ("s", "ms", "MiB", "MiB/s", "files/s")
                or not isinstance(row["parameters"], dict)
                or not isinstance(row["reason"], str)
                or not isinstance(samples, list)
                or len(samples) > 20
                or any(type(n) not in (int, float) or not 0 <= n < 1e15 for n in samples)
                or (row["status"] == "ok" and not samples)
            ):
                raise ValueError
            ids.add(row["workload"])
        expected = {
            "disk." + name
            for name in (
                "write_sync",
                "rewrite_sync",
                "direct_read",
                "buffered_read",
                "small_create",
                "small_list_stat",
                "small_read",
                "small_delete",
            )
        }
        if location == "guest-work":
            expected.update({"http.latency", "http.throughput"})
            if report["profile"] != "smoke":
                expected.add("compile.zstd.clean.wall")
        if not expected <= ids:
            raise ValueError
    except (ValueError, KeyError, TypeError, RecursionError) as exc:
        raise ProbeError("invalid benchmark report from the VM") from exc
    report["systems"][location] = data["systems"][location]
    for row in rows:
        keys = ("location", "workload", "unit", "parameters", "samples", "status", "reason")
        report["measurements"].append(measurement(**{key: row[key] for key in keys}))


def idle_rss(run_dir: Path, exe: str, settle: float) -> float:
    """Read only the host process's RSS, not the VM's memory or its helpers."""
    time.sleep(settle)
    pid = json.loads((run_dir / "state.json").read_text())["pid"]
    proc = Path("/proc") / str(pid)
    cmdline = (proc / "cmdline").read_bytes().split(b"\0")
    if (
        type(pid) is not int
        or (proc / "exe").resolve() != Path(exe)
        or b"internal-host" not in cmdline
        or os.fsencode(run_dir) not in cmdline
    ):
        raise ProbeError("the recorded Caspian host process is no longer running")
    status = (proc / "status").read_text()
    if not (rss := re.search(r"^VmRSS:\s+(\d+) kB", status, re.M)):
        raise ProbeError("host process RSS is unavailable")
    return int(rss[1]) / 1024


def forwarded(report: dict, shell: list[str], env: dict, port: int, args: argparse.Namespace) -> None:
    """Start the same HTTP server in the VM and measure it with the host client."""
    size = payload_size(args)
    with subprocess.Popen(
        [*shell, "python3", "/work/perf.py", "_serve", str(size)],
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        start_new_session=True,
    ) as server:
        try:
            for _ in range(20):
                if server.poll() is not None:
                    raise ProbeError("the VM HTTP server exited before it was ready")
                try:
                    http_request(port, "/small", 32)
                    break
                except (OSError, ProbeError, http.client.HTTPException):
                    time.sleep(0.2)
            else:
                raise ProbeError("the forwarded HTTP server did not become ready")
            report["measurements"].extend(network("host-forwarded", port, size, args.samples))
        finally:
            with contextlib.suppress(ProcessLookupError):
                os.killpg(server.pid, signal.SIGKILL)


def write_caspian_config(home: Path, project: Path, args: argparse.Namespace) -> None:
    """Create a standalone YAML project; allow the builder, but not the instance, to download packages."""
    config = home / ".caspian"
    config.mkdir(parents=True, exist_ok=True)
    (config / "host.yaml").write_text(f"limits:\n  memory: {max(4, args.vm_memory)}GB\n")
    image = project / "caspian/image"
    image.mkdir(parents=True)
    shutil.copyfile(args.containerfile, image / "Containerfile")
    mounts = ""
    if args.shared:
        (project / "share").mkdir()
        mounts = "mounts:\n  folders:\n    - ./share:/bench-shared\n"
    (project / "caspian.yaml").write_text(f"""\
project:
  org: personal
  name: perf
  image: "perf:1"
  containerfile: ./caspian/image/Containerfile
resources:
  cpu: {args.jobs}
  memory: {args.vm_memory}GB
  disk: 20GB
build:
  resources:
    cpu: {args.jobs}
    memory: 4GB
services:
  ubuntu: false
  pypi: false
  npm: false
  vscode: false
  benchmark:
    network:
      ports:
        {PORT}: auto
{mounts}""")


def caspian(report: dict, args: argparse.Namespace, output: Path) -> None:
    """Benchmark an isolated Caspian project, and clean it up without touching user state."""
    exe, components = instance_preflight(args)
    root = Path(tempfile.mkdtemp(prefix="cp-", dir=args.scratch))
    home = root / "home"
    runtime = root / "r"
    project = root / "project"
    env = {
        "PATH": os.environ["PATH"],
        "LC_ALL": "C",
        "NO_COLOR": "1",
        "HOME": str(home),
        "XDG_RUNTIME_DIR": str(runtime),
        "XDG_CACHE_HOME": str(root / "cache"),
        "XDG_STATE_HOME": str(root / "state"),
        "XDG_CONFIG_HOME": str(root / "config"),
    }
    prefix = [exe, "-C", str(project)]
    shell = [*prefix, "shell", "main", "--"]
    rows = report["measurements"]
    instance_may_exist = False
    resources = {
        "vcpus": args.jobs,
        "memory_gib": args.vm_memory,
        "work_disk_gib": 20,
        "dockerfile_sha256": digest(args.containerfile),
    }

    def timed(name: str, argv: list[str], timeout: int) -> str:
        """Keep one lifecycle sample and a bounded command log."""
        print(f"caspian: {name}", file=sys.stderr, flush=True)
        start = time.monotonic()
        try:
            text = command([*prefix, *argv], timeout, env=env, log=output / f"{name}.log")
        except (OSError, ProbeError, subprocess.TimeoutExpired) as exc:
            rows.append(measurement("caspian", name, "s", resources, [], status="failed", reason=str(exc)))
            raise
        rows.append(measurement("caspian", name, "s", resources, [time.monotonic() - start]))
        return text

    try:
        runtime.mkdir(mode=0o700)
        write_caspian_config(home, project, args)
        components_dir = home / ".caspian/components"
        command(["cp", "-aL", "--reflink=auto", str(components), str(components_dir)], args.setup_timeout)
        details = clean(command([exe, "--version"], env=env)).splitlines()
        report["systems"]["host"]["caspian"] = details[0] if details else None
        report["systems"]["host"]["caspian_version_details"] = details[1:]
        timed("image.fresh_org_cache", ["image", "build"], args.setup_timeout)
        timed("image.reused_org_cache", ["image", "build", "--force"], args.setup_timeout)
        command([*prefix, "image", "ls"], env=env, log=output / "image.list.log")
        instance_may_exist = True
        timed("instance.create", ["create", "main"], 180)
        result = timed("instance.start", ["start", "main"], 180)
        settle = 2 if args.smoke else 10
        try:
            rss = idle_rss(runtime / "caspian/personal/perf/main", exe, settle)
            rows.append(
                measurement("caspian", "instance.idle_host_rss", "MiB", {**resources, "settle_s": settle}, [rss])
            )
        except (OSError, ProbeError, ValueError, KeyError) as exc:
            rows.append(
                measurement(
                    "caspian", "instance.idle_host_rss", "MiB", resources, [], status="skipped", reason=str(exc)
                )
            )
        command([*prefix, "fs", "cp", str(Path(__file__).resolve()), "main:/work/perf.py"], 60, env=env)
        if not args.smoke:
            try:
                archive = archive_path(args.inputs)
                command([*prefix, "fs", "cp", str(archive), f"main:/work/{ARCHIVE}"], args.setup_timeout, env=env)
            except SkipProbe:
                pass  # The worker records the missing input as a skipped compilation.
        locations = [("guest-work", "/work")]
        if args.shared:
            locations.append(("guest-shared", "/bench-shared"))
        for location, scratch in locations:
            print(
                f"{location}: running disk, HTTP, and compilation probes"
                if location == "guest-work"
                else f"{location}: running disk probes",
                file=sys.stderr,
                flush=True,
            )
            argv = [
                *shell,
                "python3",
                "/work/perf.py",
                "_worker",
                location,
                "--scratch",
                scratch,
                "--inputs",
                "/work",
                "--samples",
                str(args.samples),
                "--jobs",
                str(args.jobs),
                "--build-timeout",
                str(args.build_timeout),
                "--setup-timeout",
                str(args.setup_timeout),
            ]
            if args.smoke:
                argv.append("--smoke")
            # The outer deadline must leave room for every bounded worker phase and cleanup.
            samples = 10 * (args.samples + 1) * SAMPLE_TIMEOUT
            budget = samples + 2 * (args.build_timeout + args.setup_timeout) + 600
            result_json = command(argv, budget, env=env, separate_stderr=True, log=output / f"{location}.log")
            add_guest(report, location, result_json)
        ports = re.findall(rf"\bForwarded\s+port {PORT}\s+to 127\.0\.0\.1:(\d{{1,5}})\b", result)
        if len(ports) != 1 or not 1 <= int(ports[0]) <= 65535:
            raise ProbeError("could not find the benchmark port in Caspian startup output")
        forwarded(report, shell, env, int(ports[0]), args)
    finally:
        try:
            if instance_may_exist:
                command([*prefix, "rm", "main", "--force"], 120, env=env, log=output / "instance.cleanup.log")
        except (OSError, ProbeError, subprocess.TimeoutExpired) as exc:
            rows.append(
                measurement(
                    "caspian",
                    "instance.cleanup",
                    "s",
                    {},
                    [],
                    status="failed",
                    reason=f"{exc}; isolated files retained at {root}",
                )
            )
        else:
            shutil.rmtree(root)


def new_report(args: argparse.Namespace) -> dict:
    """Create the report before any probes run so failures can preserve partial data."""
    return {
        "schema": SCHEMA,
        "method": METHOD,
        "profile": "smoke" if args.smoke else "reference",
        "started_utc": datetime.datetime.now(datetime.UTC).isoformat(),
        "runner_sha256": digest(Path(__file__)),
        "systems": {},
        "measurements": [],
    }


def comparisons(base: dict, other: dict, matched: bool = False) -> Iterator[tuple[str, str, str]]:
    """Only divide successful measurements with the same method, parameters and units."""
    if any(base[key] != other[key] for key in ("schema", "method", "profile")):
        yield ("—", "—", "Different schema, method, or profile")
        return
    indexed = {(row["location"], row["workload"]): row for row in base["measurements"]}
    for row in other["measurements"]:
        location, workload = row["location"], row["workload"]
        if matched and location not in ("guest-work", "guest-shared", "host-forwarded"):
            continue
        baseline = indexed.get(("host" if matched else location, workload))
        if workload.startswith("image."):
            outcome = "Not comparable: image provisioning can resolve different packages"
        elif not baseline:
            outcome = "No matching baseline"
        elif row["status"] != "ok" or baseline["status"] != "ok":
            outcome = "Incomplete measurement"
        elif any(row[key] != baseline[key] for key in ("parameters", "unit")):
            outcome = "Different workload parameters or units"
        elif not baseline["median"]:
            outcome = "Baseline is zero"
        else:
            outcome = f"{100 * row['median'] / baseline['median']:.1f}%"
        yield (location, workload, outcome)


def cell(value: object) -> str:
    """Put literal values in Markdown tables without interpreting tool or guest text."""
    text = html.escape(" ".join(clean(str(value)).split()), quote=False)
    return re.sub(r"[\\|`*_\[\]~]", lambda match: "\\" + match[0], text)


def comparison_table(rows: Iterator[tuple[str, str, str]]) -> list[str]:
    """Display comparison results without reversing time ratios."""
    return [
        "| Location | Workload | Result / baseline |",
        "| --- | --- | --- |",
        *("| " + " | ".join(map(cell, row)) + " |" for row in rows),
    ]


def markdown(report: dict) -> str:
    """Render the human report from the same data used by the comparison command."""
    lines = [
        "# Linux performance report",
        "",
        f"Profile: {report['profile']}. Status: {report['status']}.",
        "",
        f"- Run location: {cell(report['run_label'])}",
        f"- Started (UTC): {report['started_utc']}",
        f"- Finished (UTC): {report['finished_utc']}",
        "",
        "For elapsed time, latency, and memory, a smaller number means less. For rates, a larger number is faster.",
        "Read rates are guest-visible and can reflect lower-level caches.",
    ]
    for location, system_info in report["systems"].items():
        lines.extend(
            [
                "",
                f"## {cell(location)} system",
                "",
                "| Item | Value |",
                "| --- | --- |",
                *(f"| {cell(key)} | {cell(value)} |" for key, value in system_info.items()),
            ]
        )
    lines.extend(
        [
            "",
            "## Measurements",
            "",
            "| Location | Workload | Median | Range | Unit | Samples | Status |",
            "| --- | --- | ---: | --- | --- | ---: | --- |",
        ]
    )
    for row in report["measurements"]:
        median = "—" if row["median"] is None else f"{row['median']:.3f}"
        span = "—" if row["min"] is None else f"{row['min']:.3f}–{row['max']:.3f}"
        state = row["status"] + (f": {row['reason'][:320]}" if row["reason"] else "")
        cells = (row["location"], row["workload"], median, span, row["unit"], len(row["samples"]), state)
        lines.append("| " + " | ".join(map(cell, cells)) + " |")
    matched = list(comparisons(report, report, matched=True))
    if matched:
        lines.extend(["", "## Matched host baseline", "", *comparison_table(iter(matched))])
    return "\n".join(lines) + "\n"


def preflight(args: argparse.Namespace) -> int:
    """Explain what is missing without launching an instance or changing the machine."""
    probes = []
    if not args.smoke:
        probes.extend([lambda: build_preflight(download=args.inputs is None), lambda: check_space(args.scratch)])
        if args.inputs is not None:
            probes.append(lambda: archive_path(args.inputs))
    if args.caspian:
        probes.append(lambda: instance_preflight(args))
    failures = 0
    for probe in probes:
        try:
            probe()
        except (OSError, ProbeError, subprocess.TimeoutExpired) as exc:
            failures += 1
            print(f"Not ready: {clean(str(exc))}", file=sys.stderr)
    if not failures:
        print("Ready. Preflight does not build the image or boot a VM.")
    return int(bool(failures))


def check_space(path: Path) -> None:
    """Check scratch space before extracting and compiling the reference source."""
    if shutil.disk_usage(path).free < 512 * MIB:
        raise SkipProbe("the Zstandard build needs 512 MiB of free scratch space")


def run_report(args: argparse.Namespace) -> int:
    """Keep the host results even if a requested VM or reference build cannot run."""
    report = new_report(args)
    report["run_label"] = args.label or ("linux-wsl2" if "microsoft" in platform.release().lower() else "linux")
    report["mode"] = "caspian" if args.caspian else "host"
    report["build_timeout_s"] = args.build_timeout
    report["setup_timeout_s"] = args.setup_timeout
    stamp = datetime.datetime.fromisoformat(report["started_utc"]).strftime("%Y%m%dT%H%M%S.%fZ")
    default_output = Path(f"perf-{report['run_label']}-{report['mode']}-{report['profile']}-{stamp}")
    output = (args.output or default_output).resolve()
    output.mkdir(mode=0o700)
    interrupted = False
    stage = "host"
    try:
        with contextlib.ExitStack() as stack:
            download_dir = None
            if not args.smoke and args.inputs is None:
                download_dir = Path(
                    stack.enter_context(tempfile.TemporaryDirectory(prefix="lp-source-", dir=args.scratch))
                )
            local(report, stage, args, download_dir)
            if args.caspian:
                if download_dir is not None:
                    args.inputs = download_dir
                stage = "caspian"
                report["systems"]["host"]["caspian"] = version(args.caspian_bin, "--version")
                # Keep completed host results if the VM or the machine fails later.
                partial = {
                    **report,
                    "status": "partial",
                    "checkpoint_utc": datetime.datetime.now(datetime.UTC).isoformat(),
                }
                pending = output / ".host.partial.json.tmp"
                pending.write_text(json.dumps(partial, indent=2, allow_nan=False) + "\n")
                pending.replace(output / "host.partial.json")
                caspian(report, args, output)
    except (OSError, ProbeError, subprocess.TimeoutExpired, KeyboardInterrupt) as exc:
        interrupted = isinstance(exc, KeyboardInterrupt)
        status = "skipped" if isinstance(exc, SkipProbe) else "failed"
        report["measurements"].append(
            measurement(stage, "run", "s", {}, [], status=status, reason="interrupted" if interrupted else str(exc))
        )
    rows = report["measurements"]
    incomplete = any(
        row["status"] == "failed"
        or (
            row["status"] == "skipped"
            and (
                row["workload"] == "run" or row["workload"].startswith("compile.") and row["workload"].endswith(".wall")
            )
        )
        for row in rows
    )
    report["status"] = "incomplete" if incomplete else "complete"
    report["finished_utc"] = datetime.datetime.now(datetime.UTC).isoformat()
    (output / "report.json").write_text(json.dumps(report, indent=2, allow_nan=False) + "\n")
    (output / "report.md").write_text(markdown(report))
    print(f"{report['status'].capitalize()}: {clean(str(output / 'report.md'))}")
    return 130 if interrupted else int(incomplete)


def bounded_int(lower: int, upper: int) -> Callable[[str], int]:
    """Make numeric CLI limits explicit."""

    def parse(text: str) -> int:
        """Accept an integer in the requested range."""
        value = int(text)
        if not lower <= value <= upper:
            raise argparse.ArgumentTypeError(f"expected an integer from {lower} to {upper}")
        return value

    return parse


def common(parser: argparse.ArgumentParser) -> None:
    """Share the work parameters between host and VM invocations."""
    parser.add_argument("--scratch", type=Path, default=Path.cwd())
    parser.add_argument("--inputs", type=Path, help=f"directory with an offline copy of {ARCHIVE}")
    parser.add_argument("--jobs", type=bounded_int(1, 128), default=4)
    parser.add_argument(
        "--build-timeout",
        type=bounded_int(1, 43200),
        default=BUILD_TIMEOUT,
        metavar="SECONDS",
        help="time limit per clean build or rebuild (default: 7200 seconds)",
    )
    parser.add_argument(
        "--setup-timeout",
        type=bounded_int(1, 14400),
        default=SETUP_TIMEOUT,
        metavar="SECONDS",
        help="time limit per source preparation, staging, or image build step (default: 1800 seconds)",
    )
    parser.add_argument("--samples", type=bounded_int(1, 20), default=3)
    parser.add_argument("--smoke", action="store_true", help="small test fixture; not a reference benchmark")


def internal(argv: list[str]) -> int:
    """Run the VM worker or the forwarded HTTP server with no host automation."""
    if argv[0] == "_serve":
        if len(argv) != 2 or int(argv[1]) not in (MIB, 16 * MIB):
            return 2
        with http_server(PORT, int(argv[1])) as server:
            server.serve_forever()
        return 0
    parser = argparse.ArgumentParser()
    parser.add_argument("location", choices=("guest-work", "guest-shared"))
    common(parser)
    args = parser.parse_args(argv[1:])
    report = new_report(args)
    local(report, args.location, args)
    print(json.dumps(report, allow_nan=False))
    return 0


def interrupt(_signal: int, _frame: object) -> None:
    """Let SIGTERM use the same cleanup path as Ctrl-C."""
    raise KeyboardInterrupt


def main(argv: list[str]) -> int:
    """Parse one command and return its exit status."""
    if platform.system() != "Linux" or sys.version_info < (3, 11):
        print("This runner needs Linux and Python 3.11 or later.", file=sys.stderr)
        return 2
    signal.signal(signal.SIGTERM, interrupt)
    if argv and argv[0] in ("_worker", "_serve"):
        return internal(argv)
    parser = argparse.ArgumentParser(description=__doc__.split("\n", 1)[0])
    actions = parser.add_subparsers(dest="action", required=True)
    for action in ("check", "run"):
        sub = actions.add_parser(action)
        mode = sub.add_mutually_exclusive_group(required=True)
        mode.add_argument("--host", action="store_true")
        mode.add_argument("--caspian", action="store_true")
        common(sub)
        sub.add_argument("--caspian-bin", default="caspian")
        sub.add_argument("--components", type=Path)
        sub.add_argument("--containerfile", type=Path, default=Path(__file__).with_name("Containerfile"))
        sub.add_argument("--vm-memory", type=bounded_int(2, 256), default=8, metavar="GIB")
        sub.add_argument("--shared", action="store_true", help="also measure a disposable virtiofs mount")
        if action == "run":
            sub.add_argument("--output", type=Path, help="new results directory; defaults to a dated directory")
            sub.add_argument("--label", help="location label, such as wsl2-test or native-linux-lab")
    compare = actions.add_parser("compare")
    compare.add_argument("baseline", type=Path)
    compare.add_argument("candidate", type=Path)
    args = parser.parse_args(argv)
    try:
        if args.action == "compare":
            baseline, candidate = [read_json(path.read_text()) for path in (args.baseline, args.candidate)]
            print("\n".join(comparison_table(comparisons(baseline, candidate))))
            return 0
        args.scratch = args.scratch.resolve(strict=True)
        if not args.scratch.is_dir() or not os.access(args.scratch, os.W_OK | os.X_OK):
            raise ProbeError("choose a writable directory with --scratch")
        if args.shared and not args.caspian:
            parser.error("--shared requires --caspian")
        if args.action == "check":
            return preflight(args)
        if args.label is not None and not re.fullmatch(r"[a-z0-9][a-z0-9-]{0,47}", args.label):
            parser.error("--label uses 1–48 lowercase letters, digits, or hyphens and starts with a letter or digit")
        return run_report(args)
    except (OSError, ProbeError, ValueError, KeyError, TypeError, RecursionError) as exc:
        print(f"Error: {clean(str(exc))}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
