// Package devstore gives the developer kit a database without asking for one.
// With DATABASE_URL set it uses that database. Otherwise it runs a PostgreSQL
// of its own under the home directory, bound to localhost, and keeps its data
// between runs.
package devstore

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	embedded "github.com/fergusstrange/embedded-postgres"
)

const (
	defaultPort = 54320
	database    = "orvex"
	user        = "orvex"
	password    = "orvex-dev"
)

// Store is a running database for local development.
type Store struct {
	URL      string // connection string for the engine
	Embedded bool   // true when this process started the database
	stop     func() error
}

// Home is where the developer kit keeps its state: ORVEX_HOME or ~/.orvex.
func Home() (string, error) {
	if h := os.Getenv("ORVEX_HOME"); h != "" {
		return h, nil
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(u, ".orvex"), nil
}

// Port is the TCP port of the embedded database: ORVEX_DEV_PG_PORT or 54320.
func Port() (int, error) {
	if v := os.Getenv("ORVEX_DEV_PG_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			return 0, fmt.Errorf("ORVEX_DEV_PG_PORT must be a port number, got %q", v)
		}
		return p, nil
	}
	return defaultPort, nil
}

// Start returns a database ready for the engine. The log receives the
// database's own output and may be io.Discard.
func Start(log io.Writer) (*Store, error) {
	if url := os.Getenv("DATABASE_URL"); url != "" {
		return &Store{URL: url, stop: func() error { return nil }}, nil
	}
	if os.Geteuid() == 0 {
		return nil, fmt.Errorf("PostgreSQL refuses to run as root: run as a normal user, or set DATABASE_URL")
	}
	home, err := Home()
	if err != nil {
		return nil, err
	}
	port, err := Port()
	if err != nil {
		return nil, err
	}
	if l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err != nil {
		return nil, fmt.Errorf("port %d is busy (another orvex dev running? set ORVEX_DEV_PG_PORT): %w", port, err)
	} else {
		l.Close()
	}
	dir := filepath.Join(home, "pg")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := holdChildren(); err != nil {
		return nil, fmt.Errorf("tie the database to this process: %w", err)
	}
	if bin := localBin(); bin != "" {
		return startLocal(bin, dir, port)
	}
	if runtime.GOOS == "windows" && runtime.GOARCH != "amd64" {
		// Maven Central has no embedded PostgreSQL for Windows on ARM.
		return nil, fmt.Errorf("no embedded PostgreSQL for windows/%s: install PostgreSQL (or set PG_BIN to its bin folder), or set DATABASE_URL", runtime.GOARCH)
	}
	cfg := embedded.DefaultConfig().
		Username(user).Password(password).Database(database).
		Port(uint32(port)).
		Version(embedded.V16).
		DataPath(filepath.Join(dir, "data")).
		RuntimePath(filepath.Join(dir, "run")).
		BinariesPath(filepath.Join(dir, "bin")).
		CachePath(filepath.Join(dir, "cache")).
		Logger(log)
	pg := embedded.NewDatabase(cfg)
	// The first run downloads PostgreSQL from Maven Central, which sometimes
	// answers 429 or 5xx: try a few times before giving up.
	for attempt := 1; ; attempt++ {
		err = pg.Start()
		if err == nil {
			break
		}
		if attempt == 6 {
			return nil, fmt.Errorf("start the embedded PostgreSQL (the first run downloads it): %w", err)
		}
		time.Sleep(time.Duration(attempt) * 3 * time.Second)
	}
	return &Store{
		URL:      fmt.Sprintf("postgres://%s:%s@127.0.0.1:%d/%s?sslmode=disable", user, password, port, database),
		Embedded: true,
		stop:     pg.Stop,
	}, nil
}

// Stop shuts down a database this process started; it is a no-op for
// DATABASE_URL.
func (s *Store) Stop() error {
	if s == nil || s.stop == nil {
		return nil
	}
	return s.stop()
}
