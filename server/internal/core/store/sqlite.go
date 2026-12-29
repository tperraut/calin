package store

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"

	"github.com/mattn/go-sqlite3"

	"calin/internal/core"
)

// value is a statement's argument; nil is NULL.
type value = driver.Value

func text[S ~string | ~[]byte](s S) value { return string(s) }

func texts(all []string) []value {
	args := make([]value, len(all))
	for i := range all {
		args[i] = text(all[i])
	}
	return args
}

func integer[N ~int | ~int64 | ~uint32 | ~uint64](n N) value { return int64(n) }

func double(f float64) value { return f }

func boolean(b bool) value {
	if b {
		return int64(1)
	}
	return int64(0)
}

func optional[T any](v *T, convert func(T) value) value {
	if v == nil {
		return nil
	}
	return convert(*v)
}

func optionalText[S ~string](s *S) value { return optional(s, text[S]) }

type database struct {
	conn       *sqlite3.SQLiteConn
	statements map[string]*statement
}

type statement struct {
	prepared *sqlite3.SQLiteStmt
	args     []driver.NamedValue
	columns  []driver.Value
}

type row struct {
	columns []driver.Value
	err     error
}

func openDatabase(path string) (*database, error) {
	conn, err := (&sqlite3.SQLiteDriver{}).Open(path)
	if err != nil {
		return nil, core.IndexFailure(err)
	}
	return &database{conn.(*sqlite3.SQLiteConn), make(map[string]*statement)}, nil
}

func (db *database) close() error {
	for _, s := range db.statements {
		s.prepared.Close()
	}
	clear(db.statements)
	return core.IndexFailure(db.conn.Close())
}

func (db *database) script(sql string) error {
	_, err := db.conn.Exec(sql, nil)
	return core.IndexFailure(err)
}

func (db *database) prepare(sql string) (*statement, error) {
	if s := db.statements[sql]; s != nil {
		return s, nil
	}
	prepared, err := db.conn.Prepare(sql)
	if err != nil {
		return nil, core.IndexFailure(err)
	}
	s := &statement{prepared: prepared.(*sqlite3.SQLiteStmt)}
	s.args = make([]driver.NamedValue, s.prepared.NumInput())
	for i := range s.args {
		s.args[i].Ordinal = i + 1
	}
	db.statements[sql] = s
	return s, nil
}

// start uses the driver's query path for writes too: it binds and steps in one call into C, where
// its exec path makes one call per argument.
func (db *database) start(sql string, args []value) (*statement, driver.Rows, error) {
	s, err := db.prepare(sql)
	if err != nil {
		return nil, nil, err
	}
	if len(args) != len(s.args) {
		return nil, nil, core.IndexFailure(fmt.Errorf("%d arguments for %d parameters", len(args), len(s.args)))
	}
	for i, arg := range args {
		s.args[i].Value = arg
	}
	rows, err := s.prepared.QueryContext(context.Background(), s.args)
	if err != nil {
		return nil, nil, core.IndexFailure(err)
	}
	return s, rows, nil
}

func (db *database) exec(sql string, args ...value) error {
	_, _, err := db.start(sql, args)
	return err
}

// query calls each for every row until it returns false.
func (db *database) query(sql string, each func(*row) bool, args ...value) error {
	s, rows, err := db.start(sql, args)
	if err != nil {
		return err
	}
	defer rows.Close()
	if s.columns == nil {
		s.columns = make([]driver.Value, len(rows.Columns()))
	}
	r := row{columns: s.columns}
	for {
		if err := rows.Next(r.columns); err == io.EOF {
			return nil
		} else if err != nil {
			return core.IndexFailure(err)
		}
		if !each(&r) || r.err != nil {
			return r.err
		}
	}
}

var errNoRow = errors.New("the query returned no row")

func (db *database) queryOne(sql string, read func(*row), args ...value) (found bool, err error) {
	err = db.query(sql, func(r *row) bool {
		read(r)
		found = true
		return false
	}, args...)
	return found, err
}

func queryAll[T any](db *database, sql string, read func(*row) T, args ...value) ([]T, error) {
	var all []T
	err := db.query(sql, func(r *row) bool {
		all = append(all, read(r))
		return true
	}, args...)
	return all, err
}

// queryText is the first column of the row the query finds; nil when it finds none, or NULL.
func (db *database) queryText(sql string, args ...value) (*string, error) {
	var found *string
	_, err := db.queryOne(sql, func(r *row) { found = r.optionalText(0) }, args...)
	return found, err
}

// transaction commits what do did, or nothing when it fails.
func (db *database) transaction(do func() error) error {
	if err := db.exec("BEGIN DEFERRED"); err != nil {
		return err
	}
	if err := do(); err != nil {
		return errors.Join(err, db.exec("ROLLBACK"))
	}
	if err := db.exec("COMMIT"); err != nil {
		return errors.Join(err, db.exec("ROLLBACK"))
	}
	return nil
}

func (r *row) isNull(column int) bool { return r.columns[column] == nil }

func (r *row) text(column int) string {
	s, ok := r.columns[column].(string)
	if !ok {
		r.fail(column, "not a text")
	}
	return s
}

func (r *row) integer(column int) int64 {
	n, ok := r.columns[column].(int64)
	if !ok {
		r.fail(column, "not an integer")
	}
	return n
}

func (r *row) double(column int) float64 {
	switch v := r.columns[column].(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	default:
		r.fail(column, "not a real")
		return 0
	}
}

func (r *row) fail(column int, problem any) {
	if r.err == nil {
		r.err = core.IndexFailure(fmt.Errorf("column %d: %v", column, problem))
	}
}

func (r *row) optionalText(column int) *string {
	if r.isNull(column) {
		return nil
	}
	s := r.text(column)
	return &s
}

func (r *row) optionalInteger(column int) *int64 {
	if r.isNull(column) {
		return nil
	}
	n := r.integer(column)
	return &n
}

func (r *row) optionalDouble(column int) *float64 {
	if r.isNull(column) {
		return nil
	}
	f := r.double(column)
	return &f
}

func (r *row) boolean(column int) bool { return r.integer(column) != 0 }

func (r *row) optionalBoolean(column int) *bool {
	if r.isNull(column) {
		return nil
	}
	b := r.boolean(column)
	return &b
}

func (r *row) unsigned(column int) uint64 {
	n := r.integer(column)
	if n < 0 {
		r.fail(column, "a negative count")
		return 0
	}
	return uint64(n)
}

func (r *row) optionalUnsigned(column int) *uint64 {
	if r.isNull(column) {
		return nil
	}
	n := r.unsigned(column)
	return &n
}

func (r *row) number(column int) uint32 {
	n := r.integer(column)
	if n < 0 || n > 1<<32-1 {
		r.fail(column, "out of range")
		return 0
	}
	return uint32(n)
}

func (r *row) optionalNumber(column int) *uint32 {
	if r.isNull(column) {
		return nil
	}
	n := r.number(column)
	return &n
}

func optionalWireName[S ~string](r *row, column int) *S {
	name := r.optionalText(column)
	if name == nil {
		return nil
	}
	wire := S(*name)
	return &wire
}
