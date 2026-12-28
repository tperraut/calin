"""Alternate two store-only benchmarks using the store_bench --help contract.

Pass a frozen, private copy of sessions/*/{session.json,events.ndjson}. Each
side gets a fresh temporary home beside the snapshot. One warm-up pair precedes
the measured Rust/Go pairs. The default inherits the caller's CPU affinity.
The process CPU times cover the whole run of a subcommand, checks included.
"""

import argparse
import json
import math
import os
import resource
import shutil
import statistics
import subprocess
import tempfile
from pathlib import Path


def prepare(snapshot, seed):
    sessions = snapshot / "sessions"
    if sessions.is_symlink():
        raise ValueError("refusing a symlinked sessions directory")
    seed.mkdir(mode=0o700)
    logs = []
    for source in sessions.iterdir():
        target = seed / "sessions" / source.name
        target.mkdir(parents=True)
        for name in ("session.json", "events.ndjson"):
            path = source / name
            if source.is_symlink() or path.is_symlink() or not path.is_file():
                raise ValueError("expected regular snapshot files")
            shutil.copyfile(path, target / name)
        log = (target / "events.ndjson").read_bytes()
        if log and not log.endswith(b"\n"):
            raise ValueError("partial log line in snapshot")
        logs.append((len(log), source.name, log.count(b"\n")))
    if not logs:
        raise ValueError("empty snapshot")
    size, _, lines = max(logs)
    return len(logs), sum(n for _, _, n in logs), size, lines


def check(result, **expected):
    for key, value in expected.items():
        if result.get(key) != value:
            raise ValueError(f"unexpected {key} in benchmark result")


def cpu_ns():
    used = resource.getrusage(resource.RUSAGE_CHILDREN)
    return round((used.ru_utime + used.ru_stime) * 1e9)


def measure(command, home, count, expected):
    def run(operation, *flags):
        before = cpu_ns()
        result = subprocess.run(
            [*command, operation, "--home", str(home), *flags],
            capture_output=True, check=True, text=True,
        )
        return json.loads(result.stdout), cpu_ns() - before

    sessions, events, size, lines = expected
    rebuild, rebuild_cpu = run("rebuild")
    check(rebuild, sessions=sessions, events=events)
    read, _ = run("read")
    check(read, sessions=sessions, log_bytes=size, events=lines)
    append, append_cpu = run("append", "--count", str(count))
    values = {
        "rebuild_ns": rebuild["rebuild_ns"],
        "rebuild_process_cpu_ns": rebuild_cpu,
        "peak_kib": rebuild["peak_kib"],
        "list_ns": read["list_ns"],
        "replay_ns": read["replay_ns"],
        "append_process_cpu_ns": append_cpu,
    }
    for phase, writers in (("one", 1), ("ten", 10)):
        check(append[phase], samples=writers * count)
        for stat in ("median_ns", "p99_ns"):
            values[f"{phase}_{stat}"] = append[phase][stat]
    for key, value in values.items():
        if value is None and key == "peak_kib":
            continue
        if type(value) not in (int, float) or not math.isfinite(value) or value <= 0:
            raise ValueError(f"invalid {key} in benchmark result")
    return values


def spread(samples, key):
    values = [sample[key] for sample in samples]
    if all(value is None for value in values):
        return "n/a", "n/a", "n/a"
    return statistics.median(values), min(values), max(values)


def compare(args, seed):
    expected = prepare(args.snapshot, seed)
    prefix = ["taskset", "-c", args.cpus] if args.cpus else []
    rust, go = [], []
    loads = []
    for trial in range(args.runs + 1):
        for binary, samples in ((args.rust, rust), (args.go, go)):
            loads.append(os.getloadavg()[0])
            with tempfile.TemporaryDirectory(dir=seed.parent) as home:
                shutil.copytree(seed, home, dirs_exist_ok=True)
                values = measure([*prefix, str(binary)], home, args.count, expected)
                if trial:
                    samples.append(values)
    loads.append(os.getloadavg()[0])
    print(f"Measured pairs {args.runs} after warm-up, {args.count} appends/session, "
          f"CPUs {args.cpus or 'inherited'}, load {min(loads):.2f}–{max(loads):.2f}")
    print("metric rust_median rust_min rust_max go_median go_min go_max")
    for key in rust[0]:
        print(key, *spread(rust, key), *spread(go, key))


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("rust", type=Path)
    parser.add_argument("go", type=Path)
    parser.add_argument("--snapshot", type=Path, required=True)
    parser.add_argument("--runs", type=int, default=10, help="measured pairs (default 10)")
    parser.add_argument("--count", type=int, default=1000, help="appends per session (default 1000)")
    parser.add_argument("--cpus", help="optional taskset CPU list for both binaries, e.g. 0,2")
    args = parser.parse_args(argv)
    if args.runs < 1 or args.count < 1:
        parser.error("--runs and --count must be positive")
    args.snapshot = args.snapshot.resolve()
    if args.snapshot == (Path.home() / ".calin").resolve():
        parser.error("use a frozen snapshot, never the live home")
    args.rust, args.go = args.rust.resolve(), args.go.resolve()
    with tempfile.TemporaryDirectory(dir=args.snapshot.parent) as work:
        compare(args, Path(work) / "seed")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError) as error:
        raise SystemExit(f"Comparison failed: {error}") from None
