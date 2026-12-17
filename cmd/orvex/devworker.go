package main

import (
	"context"
	"os"

	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/worker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"time"

	"golang.org/x/sync/errgroup"
)

// runCommandWorker runs the steps of the project in root as commands, for the
// engine at grpcAddr, until ctx ends.
func runCommandWorker(ctx context.Context, root, grpcAddr, tenant string, workers []string, logf func(string, ...any)) error {
	conn, err := grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	r := &devkit.Runner{Root: root, Logf: logf}
	if exe, err := os.Executable(); err == nil {
		r.Hook = devkit.HookCommand(exe)
	}
	if len(workers) == 0 {
		workers = []string{devkit.Worker}
	}
	// One loop per worker name drawn in the flows, all running the same steps.
	var group errgroup.Group
	for _, name := range workers {
		group.Go(func() error {
			return worker.Run(ctx, workerpb.NewWorkerClient(conn), worker.Options{
				Tenant: tenant, Worker: name, Concurrency: 4, Lease: time.Minute, Logf: logf,
			}, r.Handle)
		})
	}
	return group.Wait()
}
