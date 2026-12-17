package main

import (
	"context"

	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/worker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"time"
)

// runCommandWorker runs the steps of the project in root as commands, for the
// engine at grpcAddr, until ctx ends.
func runCommandWorker(ctx context.Context, root, grpcAddr, tenant string, logf func(string, ...any)) error {
	conn, err := grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	r := &devkit.Runner{Root: root, Logf: logf}
	return worker.Run(ctx, workerpb.NewWorkerClient(conn), worker.Options{
		Tenant: tenant, Worker: devkit.Worker, Concurrency: 4, Lease: time.Minute, Logf: logf,
	}, r.Handle)
}
