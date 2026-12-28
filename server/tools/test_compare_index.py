import sqlite3
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


class CompareIndex(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.paths = [Path(directory.name, side) for side in ("left.db", "right.db")]
        self.seed("""
            CREATE TABLE events(session TEXT, seq INT, body, PRIMARY KEY(session, seq)) WITHOUT ROWID;
            INSERT INTO events VALUES ('private key', 1, 'private body'), ('private key', 2, NULL);
            CREATE VIRTUAL TABLE search USING fts5(body);
            INSERT INTO search VALUES ('private match');
        """)

    def seed(self, sql):
        for path in self.paths:
            self.write(path, sql)

    def write(self, path, sql):
        db = sqlite3.connect(path)
        with db:
            db.executescript(sql)
        db.close()

    def compare(self, code, sql=""):
        if sql:
            self.write(self.paths[1], sql)
        result = subprocess.run(
            [sys.executable, Path(__file__).with_name("compare_index.py"), *self.paths],
            capture_output=True, text=True,
        )
        self.assertNotIn("private", result.stdout + result.stderr)
        self.assertEqual(result.returncode, code, result.stderr)
        self.assertEqual(result.stderr, "")
        return result.stdout

    def test_equal_including_full_text_and_shadows(self):
        output = self.compare(0)
        self.assertIn("events 2 2", output)
        self.assertIn("search 1 1", output)
        self.assertIn("search_data ", output)

    def test_changed_column_and_key_names_only(self):
        output = self.compare(1, "UPDATE events SET body = 'private replacement' WHERE seq = 2")
        self.assertIn("events key=session,seq columns=body", output)

    def test_missing_row(self):
        self.assertIn("events 2 1", self.compare(1, "DELETE FROM events WHERE seq = 1"))

    def test_extra_last_row(self):
        self.assertIn("events 2 3", self.compare(
            1, "INSERT INTO events VALUES ('private key', 3, NULL)"
        ))

    def test_mixed_key_types(self):
        self.seed("CREATE TABLE data(k PRIMARY KEY); INSERT INTO data VALUES (NULL), (1), (2.5)")
        self.compare(1, "DELETE FROM data WHERE k IS NULL")
        self.compare(1, "DELETE FROM data WHERE k = 1")

    def test_missing_row_does_not_hide_an_update(self):
        output = self.compare(1, "DELETE FROM events WHERE seq=1; UPDATE events SET body=42")
        self.assertIn("events key=session,seq columns=body", output)

    def test_explicit_rowid_column(self):
        self.seed("CREATE TABLE data(rowid TEXT); INSERT INTO data VALUES ('private')")
        self.compare(1, "UPDATE data SET _rowid_ = 7")

    def test_storage_class(self):
        self.write(self.paths[0], "UPDATE events SET body = 1")
        self.compare(1, "UPDATE events SET body = 1.0")

    def test_full_text(self):
        output = self.compare(1, "UPDATE search SET body = 'private change'")
        self.assertIn("search key=rowid columns=body", output)

    def test_empty_table(self):
        output = self.compare(1, "CREATE TABLE extra(value)")
        self.assertIn("extra", output)
        self.assertNotIn("incompatible columns", output)

    def test_incompatible_columns(self):
        output = self.compare(1, "ALTER TABLE events ADD COLUMN other TEXT")
        self.assertIn("events incompatible columns", output)

    def test_index_definition(self):
        self.write(self.paths[0], "CREATE INDEX lookup ON events(seq)")
        self.assertIn("lookup", self.compare(1, "CREATE INDEX lookup ON events(body)"))

    def test_version(self):
        self.assertIn("user_version", self.compare(1, "PRAGMA user_version=9"))


if __name__ == "__main__":
    unittest.main()
