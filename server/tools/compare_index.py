"""Compare two closed Calin indexes read-only. Exit 0 for equality, 1 for
differences or 2 for errors. Compare stored DDL verbatim, not physical root
page numbers. Include FTS rowids, visible columns and every shadow table.
Only key and column names are printed, never row values or SQL text.
"""

import argparse
import sqlite3
import sys
from contextlib import closing
from pathlib import Path


def open_index(path):
    db = sqlite3.connect(path.resolve().as_uri() + "?mode=ro", uri=True)
    db.execute("BEGIN")
    return db


def schema(db):
    objects = {(kind, name): (table, sql) for kind, name, table, sql in db.execute(
        "SELECT type, name, tbl_name, sql FROM sqlite_schema"
    )}
    for name in ("user_version", "application_id"):
        objects["pragma", name] = db.execute(f"PRAGMA {name}").fetchone()
    return objects


def quote(name):
    return '"' + name.replace('"', '""') + '"'


def columns(db, table):
    info = db.execute("SELECT name, pk, hidden FROM pragma_table_xinfo(?)", (table,)).fetchall()
    visible = [name for name, _, hidden in info if hidden != 1]
    keys = [name for name, pk, _ in sorted(info, key=lambda col: col[1]) if pk]
    if not keys:
        taken = {name.lower() for name in visible}
        keys = [alias for alias in ("rowid", "_rowid_", "oid") if alias not in taken][:1]
        if not keys:
            raise sqlite3.Error("No accessible rowid")
        visible = keys + visible
    return keys, visible


def rows(db, table, keys, names):
    fields = ", ".join(map(quote, names))
    order = ", ".join(quote(k) + " COLLATE BINARY" for k in keys)
    return db.execute(f"SELECT {fields} FROM {quote(table)} ORDER BY {order}")


def compare_rows(left, right, table, keys, names):
    indices = [names.index(k) for k in keys]
    storage_order = {type(None): 0, int: 1, float: 1, str: 2, bytes: 3}

    def key(row):
        return tuple((storage_order[type(row[i])], row[i]) for i in indices)

    first = rows(left, table, keys, names)
    second = rows(right, table, keys, names)
    a, b = next(first, None), next(second, None)
    changed = set()
    while a and b:
        ka, kb = key(a), key(b)
        if ka == kb:
            changed.update(
                name for name, x, y in zip(names, a, b)
                if type(x) is not type(y) or x != y
            )
        else:
            changed.update(keys)
        if ka <= kb:
            a = next(first, None)
        if kb <= ka:
            b = next(second, None)
    if a or b:
        changed.update(keys)
    return sorted(changed)


def count(db, objects, table):
    if ("table", table) in objects:
        return db.execute(f"SELECT count(*) FROM {quote(table)}").fetchone()[0]
    return None


def compare(left, right):
    a, b = schema(left), schema(right)
    different = a != b
    for kind, name in sorted(a.keys() | b.keys()):
        if a.get((kind, name)) != b.get((kind, name)):
            print("schema", kind, name)
    print("Excludes physical root pages and hidden virtual-table control columns.")
    print("table left right")
    tables = sorted(name for kind, name in a.keys() | b.keys() if kind == "table")
    for table in tables:
        n = count(left, a, table)
        m = count(right, b, table)
        print(table, n, m)
        if n is None or m is None:
            continue
        keys, names = columns(left, table)
        if (keys, names) != columns(right, table):
            print(table, "incompatible columns")
            continue
        changed = compare_rows(left, right, table, keys, names)
        if changed:
            print(table, "key=" + ",".join(keys), "columns=" + ",".join(changed))
            different = True
    return int(different)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("left", type=Path)
    parser.add_argument("right", type=Path)
    args = parser.parse_args()
    try:
        with closing(open_index(args.left)) as left, closing(open_index(args.right)) as right:
            return compare(left, right)
    except (sqlite3.Error, OSError, UnicodeError) as error:
        print("Cannot compare indexes:", type(error).__name__, file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
