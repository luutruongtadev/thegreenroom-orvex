//go:build js

package cast

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"syscall/js"
	"time"
)

// openDB opens the SQLite file at path through Node's node:sqlite, with the
// same settings as the native build. One connection: node:sqlite runs on
// Node's one thread anyway.
func openDB(path string) (*sql.DB, error) {
	db := sql.OpenDB(nodeConnector{path})
	db.SetMaxOpenConns(1)
	return db, nil
}

type nodeConnector struct{ path string }

func (c nodeConnector) Connect(context.Context) (driver.Conn, error) {
	var id int
	if err := jsTry(func() { id = jsHost().Get("sqlite").Call("open", c.path).Int() }); err != nil {
		return nil, fmt.Errorf("%s: %w", c.path, err)
	}
	return &nodeConn{id: id}, nil
}

func (c nodeConnector) Driver() driver.Driver { return nodeDriver{} }

type nodeDriver struct{}

func (nodeDriver) Open(name string) (driver.Conn, error) {
	return nodeConnector{name}.Connect(context.Background())
}

// jsTry turns a JavaScript exception into an error.
func jsTry(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(js.Error); ok {
				err = errors.New(e.Value.Get("message").String())
				return
			}
			err = fmt.Errorf("%v", r)
		}
	}()
	f()
	return nil
}

type nodeConn struct{ id int }

func (c *nodeConn) Prepare(query string) (driver.Stmt, error) {
	return &nodeStmt{c: c, sql: query}, nil
}

func (c *nodeConn) Close() error {
	return jsTry(func() { jsHost().Get("sqlite").Call("close", c.id) })
}

func (c *nodeConn) Begin() (driver.Tx, error) {
	if err := c.exec("BEGIN"); err != nil {
		return nil, err
	}
	return nodeTx{c}, nil
}

func (c *nodeConn) exec(query string) error {
	return jsTry(func() { jsHost().Get("sqlite").Call("exec", c.id, query) })
}

// Exec runs statements without parameters in one go, as a schema needs.
func (c *nodeConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if len(args) == 0 {
		return driver.RowsAffected(0), c.exec(query)
	}
	return (&nodeStmt{c: c, sql: query}).run(args)
}

func (c *nodeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return (&nodeStmt{c: c, sql: query}).query(args)
}

type nodeTx struct{ c *nodeConn }

func (t nodeTx) Commit() error   { return t.c.exec("COMMIT") }
func (t nodeTx) Rollback() error { return t.c.exec("ROLLBACK") }

type nodeStmt struct {
	c   *nodeConn
	sql string
}

func (s *nodeStmt) Close() error  { return nil }
func (s *nodeStmt) NumInput() int { return -1 }

func (s *nodeStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.run(named(args))
}

func (s *nodeStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.query(named(args))
}

func named(args []driver.Value) []driver.NamedValue {
	n := make([]driver.NamedValue, len(args))
	for i, v := range args {
		n[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return n
}

func params(args []driver.NamedValue) (js.Value, error) {
	a := js.Global().Get("Array").New(len(args))
	for i, nv := range args {
		switch v := nv.Value.(type) {
		case nil:
			a.SetIndex(i, js.Null())
		case int64:
			a.SetIndex(i, float64(v))
		case float64, bool, string:
			a.SetIndex(i, v)
		case []byte:
			a.SetIndex(i, jsArray(v))
		case time.Time:
			a.SetIndex(i, v.UTC().Format(time.RFC3339Nano))
		default:
			return js.Value{}, fmt.Errorf("sqlite: unsupported parameter %T", v)
		}
	}
	return a, nil
}

type nodeResult struct{ changes, last int64 }

func (r nodeResult) LastInsertId() (int64, error) { return r.last, nil }
func (r nodeResult) RowsAffected() (int64, error) { return r.changes, nil }

func (s *nodeStmt) run(args []driver.NamedValue) (driver.Result, error) {
	p, err := params(args)
	if err != nil {
		return nil, err
	}
	var r nodeResult
	err = jsTry(func() {
		v := jsHost().Get("sqlite").Call("run", s.c.id, s.sql, p)
		r = nodeResult{int64(v.Get("changes").Int()), int64(v.Get("last").Int())}
	})
	return r, err
}

func (s *nodeStmt) query(args []driver.NamedValue) (driver.Rows, error) {
	p, err := params(args)
	if err != nil {
		return nil, err
	}
	rows := &nodeRows{}
	err = jsTry(func() {
		v := jsHost().Get("sqlite").Call("query", s.c.id, s.sql, p)
		cols := v.Get("columns")
		for i := 0; i < cols.Length(); i++ {
			rows.columns = append(rows.columns, cols.Index(i).String())
		}
		all := v.Get("rows")
		for i := 0; i < all.Length(); i++ {
			row := all.Index(i)
			values := make([]driver.Value, row.Length())
			for j := range values {
				values[j] = goValue(row.Index(j))
			}
			rows.rows = append(rows.rows, values)
		}
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func goValue(v js.Value) driver.Value {
	switch v.Type() {
	case js.TypeNull, js.TypeUndefined:
		return nil
	case js.TypeNumber:
		f := v.Float()
		if f == float64(int64(f)) {
			return int64(f)
		}
		return f
	case js.TypeString:
		return v.String()
	case js.TypeBoolean:
		return v.Bool()
	}
	if v.InstanceOf(js.Global().Get("Uint8Array")) {
		return jsBytes(v)
	}
	return v.String()
}

type nodeRows struct {
	columns []string
	rows    [][]driver.Value
	next    int
}

func (r *nodeRows) Columns() []string { return r.columns }
func (r *nodeRows) Close() error      { return nil }

func (r *nodeRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}
