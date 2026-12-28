import io
import itertools
import json
import subprocess
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import patch

import compare_store


class CompareStore(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.snapshot = Path(directory.name, "snapshot")
        session = self.snapshot / "sessions" / "example"
        session.mkdir(parents=True)
        (session / "events.ndjson").write_bytes(b"a\nb\n")
        (session / "session.json").write_text("{}")
        (session / "private").write_text("private")
        self.calls = []
        self.homes = []
        self.times = iter([999, 888, 20, 30, 10, 70])
        self.samples = 10

    def bench(self, command, **kwargs):
        index = command.index("--home")
        side, measure = Path(command[index - 2]).name, command[index - 1]
        home = Path(command[index + 1])
        self.calls.append((side, measure))
        if measure == "rebuild":
            self.assertFalse((home / "appended").exists())
            self.assertFalse((home / "sessions/example/private").exists())
            self.homes.append(home)
            data = dict(sessions=1, events=2, peak_kib=42, rebuild_ns=next(self.times),
                        rebuild_cpu_ns=1000 if side == "rust" else 2000)
        elif measure == "read":
            self.assertEqual(home, self.homes[-1])
            data = dict(sessions=1, events=2, log_bytes=4, list_ns=50, replay_ns=70,
                        list_cpu_ns=3000, replay_cpu_ns=4000)
        else:
            self.assertEqual(home, self.homes[-1])
            self.assertEqual(command[-2:], ["--count", "10"])
            (home / "appended").touch()
            data = dict(one=dict(samples=self.samples, median_ns=3, p99_ns=5,
                                 wall_ns=10_000, cpu_ns=5000),
                        ten=dict(samples=100, median_ns=8, p99_ns=19,
                                 wall_ns=20_000, cpu_ns=6000))
        return subprocess.CompletedProcess(command, 0, json.dumps(data))

    def invoke(self, *extra):
        output = io.StringIO()
        with patch("compare_store.subprocess.run", side_effect=self.bench) as run, \
                patch("compare_store.cpu_ns", side_effect=itertools.count(0, 7)):
            with redirect_stdout(output):
                compare_store.main(["rust", "go", "--snapshot", str(self.snapshot),
                                    "--runs", "2", "--count", "10", *extra])
        return run.call_args_list, output.getvalue()

    def test_alternates_and_discards_the_warmup(self):
        commands, output = self.invoke()
        self.assertEqual(self.calls, [(side, op) for side in ["rust", "go"] * 3
                                      for op in ("rebuild", "read", "append")])
        self.assertTrue(all(call.args[0][0] != "taskset" for call in commands))
        self.assertTrue(all(not path.exists() for path in self.homes))
        self.assertFalse((self.snapshot / "appended").exists())
        row = next(row for row in output.splitlines() if row.startswith("rebuild_ns"))
        self.assertEqual(list(map(float, row.split()[1:])), [15, 10, 20, 50, 30, 70])
        row = next(row for row in output.splitlines() if row.startswith("rebuild_process_cpu_ns"))
        self.assertEqual(list(map(float, row.split()[1:])), [7] * 6)

    def test_optional_affinity_applies_to_both(self):
        commands, _ = self.invoke("--cpus", "0,2")
        self.assertTrue(all(call.args[0][:3] == ["taskset", "-c", "0,2"] for call in commands))

    def test_cpu_and_append_phase_wall_spreads(self):
        _, output = self.invoke()
        rows = {line.split()[0]: line.split()[1:] for line in output.splitlines()}
        self.assertEqual(list(map(float, rows["rebuild_cpu_ns"])), [1000] * 3 + [2000] * 3)
        for key, value in (("list_cpu_ns", 3000), ("replay_cpu_ns", 4000),
                           ("one_cpu_ns", 5000), ("ten_cpu_ns", 6000),
                           ("one_wall_ns", 10_000), ("ten_wall_ns", 20_000)):
            self.assertEqual(list(map(float, rows[key])), [value] * 6)

    def test_refuses_partial_results(self):
        self.samples = 9
        with self.assertRaisesRegex(ValueError, "samples"):
            self.invoke()

    def test_refuses_a_link_to_another_store(self):
        sessions = self.snapshot / "sessions"
        sessions.rename(self.snapshot / "original")
        sessions.symlink_to(self.snapshot / "original")
        with self.assertRaisesRegex(ValueError, "symlink"):
            self.invoke()
        self.assertEqual(self.calls, [])

    def test_refuses_a_torn_log_before_invoking_either_binary(self):
        (self.snapshot / "sessions/example/events.ndjson").write_bytes(b"a\nb")
        with self.assertRaisesRegex(ValueError, "partial"):
            self.invoke()
        self.assertEqual(self.calls, [])


if __name__ == "__main__":
    unittest.main()
