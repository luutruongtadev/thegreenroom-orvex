package cast

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store keeps the execution log in SQLite and the bytes of results in
// files: each tool call's result, for replay, and each run's whole result,
// which the agent reads back through a handle.
type Store struct {
	db  *sql.DB
	dir string
}

// Keep is how long executions and their results stay in the store.
const Keep = 30 * 24 * time.Hour

const schema = `
CREATE TABLE IF NOT EXISTS executions (
  id TEXT PRIMARY KEY,
  started TEXT NOT NULL,
  code TEXT NOT NULL,
  status TEXT NOT NULL,
  error TEXT NOT NULL DEFAULT '',
  logs TEXT NOT NULL DEFAULT '[]',
  calls INTEGER NOT NULL DEFAULT 0,
  tool_bytes INTEGER NOT NULL DEFAULT 0,
  result_bytes INTEGER NOT NULL DEFAULT 0,
  truncated INTEGER NOT NULL DEFAULT 0,
  ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS executions_started ON executions(started);
CREATE TABLE IF NOT EXISTS calls (
  execution TEXT NOT NULL REFERENCES executions(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  connector TEXT NOT NULL,
  method TEXT NOT NULL,
  args TEXT NOT NULL,
  bytes INTEGER NOT NULL,
  ms INTEGER NOT NULL,
  error TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (execution, seq)
);
CREATE TABLE IF NOT EXISTS snippets (
  id TEXT PRIMARY KEY,
  shape TEXT NOT NULL UNIQUE,
  name TEXT UNIQUE,
  status TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  params TEXT NOT NULL,
  tools TEXT NOT NULL,
  code TEXT NOT NULL,
  fn TEXT NOT NULL,
  members TEXT NOT NULL,
  tests TEXT NOT NULL,
  created TEXT NOT NULL,
  decided TEXT NOT NULL DEFAULT ''
);
`

// columns P2 added to calls: how the call was decided, a person's note,
// the calls a cast.step made, and whether the call ran.
var callColumns = []string{
	"decision TEXT NOT NULL DEFAULT ''",
	"reason TEXT NOT NULL DEFAULT ''",
	"note TEXT NOT NULL DEFAULT ''",
	"span INTEGER NOT NULL DEFAULT 0",
	"done INTEGER NOT NULL DEFAULT 1",
}

// OpenStore opens castwork.db in dir, made readable by the user only, and
// drops executions older than Keep.
func OpenStore(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "results"), 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "castwork.db")
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		f.Close()
	}
	uri := (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	db, err := sql.Open("sqlite", "file:"+uri+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := addColumns(db, "executions", []string{"shape TEXT NOT NULL DEFAULT ''"}); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := addColumns(db, "calls", callColumns); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s := &Store{db: db, dir: dir}
	s.prune(time.Now().Add(-Keep))
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) prune(before time.Time) {
	rows, err := s.db.Query(`SELECT id FROM executions WHERE started < ?`, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		os.RemoveAll(s.results(id))
		s.db.Exec(`DELETE FROM executions WHERE id = ?`, id)
	}
}

// addColumns adds the columns a table lacks.
func addColumns(db *sql.DB, table string, columns []string) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		have[n] = true
	}
	rows.Close()
	for _, c := range columns {
		name, _, _ := strings.Cut(c, " ")
		if !have[name] {
			if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + c); err != nil {
				return err
			}
		}
	}
	return nil
}

var executionID = regexp.MustCompile(`^[0-9a-f]{16}$`)

func (s *Store) results(id string) string { return filepath.Join(s.dir, "results", id) }

// begin records a run as it starts, so a crash still leaves its calls.
func (s *Store) begin(id string, started time.Time, code string) error {
	if err := os.MkdirAll(s.results(id), 0o700); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO executions (id, started, code, status) VALUES (?, ?, ?, 'running')`,
		id, started.UTC().Format(time.RFC3339Nano), code)
	return err
}

// call records one tool call and, once it ran without error, the value it
// returned. A call recorded again, as when an approved call runs, is
// updated in place.
func (s *Store) call(id string, c CallRecord, out string) error {
	if c.Done && c.Error == "" {
		if err := os.WriteFile(filepath.Join(s.results(id), strconv.Itoa(c.Seq)+".json"), []byte(out), 0o600); err != nil {
			return err
		}
	}
	_, err := s.db.Exec(`INSERT INTO calls (execution, seq, connector, method, args, bytes, ms, error, decision, reason, note, span, done)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (execution, seq) DO UPDATE SET bytes = excluded.bytes, ms = excluded.ms, error = excluded.error,
  decision = excluded.decision, reason = excluded.reason, note = excluded.note, span = excluded.span, done = excluded.done`,
		id, c.Seq, c.Connector, c.Method, string(c.Args), c.Bytes, c.Millis, c.Error, c.Decision, c.Reason, c.Note, c.Span, boolInt(c.Done))
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// decide records a person's decision on the call a paused run waits on and
// marks the run as running again, so only one resume takes it.
func (s *Store) decide(id string, approve bool, note string) (Execution, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Execution{}, err
	}
	defer tx.Rollback()
	var status string
	err = tx.QueryRow(`SELECT status FROM executions WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return Execution{}, fmt.Errorf("no execution %q", id)
	}
	if err != nil {
		return Execution{}, err
	}
	if status != "paused" {
		return Execution{}, fmt.Errorf("execution %s is %s, not paused", id, status)
	}
	decision := "rejected"
	if approve {
		decision = "approved"
	}
	res, err := tx.Exec(`UPDATE calls SET decision = ?, note = ? WHERE execution = ? AND decision = 'pending'`, decision, note, id)
	if err != nil {
		return Execution{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return Execution{}, fmt.Errorf("execution %s has no call waiting for approval", id)
	}
	if _, err := tx.Exec(`UPDATE executions SET status = 'running' WHERE id = ?`, id); err != nil {
		return Execution{}, err
	}
	if err := tx.Commit(); err != nil {
		return Execution{}, err
	}
	return s.Execution(id)
}

// finish records how a run ended and keeps its whole result.
func (s *Store) finish(o Outcome, result, shape string) error {
	if o.Status == "completed" {
		if err := os.WriteFile(filepath.Join(s.results(o.ExecutionID), "result.json"), []byte(result), 0o600); err != nil {
			return err
		}
	}
	logs, _ := json.Marshal(o.Logs)
	truncated := 0
	if o.Truncated {
		truncated = 1
	}
	_, err := s.db.Exec(`UPDATE executions SET status = ?, error = ?, logs = ?, calls = ?, tool_bytes = ?, result_bytes = ?, truncated = ?, ms = ?, shape = ? WHERE id = ?`,
		o.Status, o.Error, string(logs), o.Stats.Calls, o.Stats.ToolBytes, o.Stats.ResultBytes, truncated, o.Stats.Millis, shape, o.ExecutionID)
	return err
}

// Result is the whole JSON result of a completed run, by its handle: the
// run's executionId.
func (s *Store) Result(handle string) ([]byte, error) {
	if !executionID.MatchString(handle) {
		return nil, fmt.Errorf("no result %q: a handle is the executionId of a completed run", handle)
	}
	data, err := os.ReadFile(filepath.Join(s.results(handle), "result.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no result %q: the run did not complete or is older than %d days", handle, int(Keep.Hours()/24))
	}
	return data, err
}

// CallResult is the value one tool call of a run returned.
func (s *Store) CallResult(id string, seq int) ([]byte, error) {
	if !executionID.MatchString(id) {
		return nil, fmt.Errorf("no execution %q", id)
	}
	return os.ReadFile(filepath.Join(s.results(id), strconv.Itoa(seq)+".json"))
}

// Execution is a run as the log keeps it.
type Execution struct {
	ID        string       `json:"executionId"`
	Started   time.Time    `json:"started"`
	Status    string       `json:"status"`
	Error     string       `json:"error,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
	Stats     Stats        `json:"stats"`
	Code      string       `json:"code,omitempty"`
	Logs      []string     `json:"logs,omitempty"`
	Calls     []CallRecord `json:"calls,omitempty"`
}

// Executions lists the latest runs, newest first, without code or calls.
func (s *Store) Executions(limit int) ([]Execution, error) {
	rows, err := s.db.Query(`SELECT id, started, status, error, calls, tool_bytes, result_bytes, truncated, ms FROM executions ORDER BY started DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Execution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func scanExecution(row interface{ Scan(...any) error }, more ...any) (Execution, error) {
	var e Execution
	var started string
	var truncated int
	dest := append([]any{&e.ID, &started, &e.Status, &e.Error, &e.Stats.Calls, &e.Stats.ToolBytes, &e.Stats.ResultBytes, &truncated, &e.Stats.Millis}, more...)
	if err := row.Scan(dest...); err != nil {
		return e, err
	}
	e.Started, _ = time.Parse(time.RFC3339Nano, started)
	e.Truncated = truncated == 1
	return e, nil
}

// Execution reads one run with its code, logs and calls.
func (s *Store) Execution(id string) (Execution, error) {
	var code, logs string
	e, err := scanExecution(s.db.QueryRow(`SELECT id, started, status, error, calls, tool_bytes, result_bytes, truncated, ms, code, logs FROM executions WHERE id = ?`, id), &code, &logs)
	if errors.Is(err, sql.ErrNoRows) {
		return e, fmt.Errorf("no execution %q", id)
	}
	if err != nil {
		return e, err
	}
	e.Code = code
	_ = json.Unmarshal([]byte(logs), &e.Logs)
	rows, err := s.db.Query(`SELECT seq, connector, method, args, bytes, ms, error, decision, reason, note, span, done FROM calls WHERE execution = ? ORDER BY seq`, id)
	if err != nil {
		return e, err
	}
	defer rows.Close()
	for rows.Next() {
		var c CallRecord
		var args string
		var done int
		if err := rows.Scan(&c.Seq, &c.Connector, &c.Method, &args, &c.Bytes, &c.Millis, &c.Error, &c.Decision, &c.Reason, &c.Note, &c.Span, &done); err != nil {
			return e, err
		}
		c.Done = done == 1
		c.Args = json.RawMessage(args)
		e.Calls = append(e.Calls, c)
	}
	return e, rows.Err()
}
