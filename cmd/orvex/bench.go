package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed bench.py
var benchScript string

func benchmarkCLI(args []string) error {
	if len(args) == 1 && args[0] == "pgstats" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if os.Getenv("ORVEX_BENCH_DB") == "" {
			return fmt.Errorf("set ORVEX_BENCH_DB")
		}
		db, err := pgx.Connect(ctx, os.Getenv("ORVEX_BENCH_DB"))
		if err != nil {
			return err
		}
		defer db.Close(ctx)
		var count int64
		if err = db.QueryRow(ctx, "SELECT xact_commit+xact_rollback FROM pg_stat_database WHERE datname=current_database()").Scan(&count); err != nil {
			return err
		}
		fmt.Println(count)
		return nil
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.Command("python3", append([]string{"-I", "-c", benchScript, bin}, args...)...)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	return child.Run()
}
