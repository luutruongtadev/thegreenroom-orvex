//go:build !js

package cast

import (
	"database/sql"
	"net/url"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// openDB opens the SQLite file at path, waiting up to five seconds for a
// lock, in WAL mode and with foreign keys on.
func openDB(path string) (*sql.DB, error) {
	uri := (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	return sql.Open("sqlite", "file:"+uri+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
}
