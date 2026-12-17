// Command worker is a sample Orvex worker that runs in its own process. It
// handles the "pay" service task of examples/verify/before.yaml.
//
//	ORVEX_DEV=1 ./orvex engine            # terminal 1
//	go run ./examples/worker -tenant demo # terminal 2
//
// With OIDC, set ORVEX_TOKEN to a token with the worker role and use -tls.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/worker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8789", "Orvex gRPC address")
	tenant := flag.String("tenant", "demo", "tenant")
	name := flag.String("worker", "pay", "worker type of the service task")
	tls := flag.Bool("tls", false, "connect with TLS and send ORVEX_TOKEN")
	flag.Parse()
	opts := []grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())}
	if *tls {
		opts = []grpc.DialOption{
			grpc.WithTransportCredentials(credentials.NewTLS(nil)),
			grpc.WithPerRPCCredentials(worker.Bearer(os.Getenv("ORVEX_TOKEN"))),
		}
	}
	conn, err := grpc.NewClient(*addr, opts...)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("worker %s waiting for jobs in tenant %s", *name, *tenant)
	err = worker.Run(ctx, workerpb.NewWorkerClient(conn), worker.Options{
		Tenant: *tenant, Worker: *name, Concurrency: 4, Logf: log.Printf,
	}, func(ctx context.Context, job *workerpb.Job) (map[string]any, error) {
		amount := job.Variables.GetFields()["amount"].GetNumberValue()
		// Charge with job.IdempotencyKey so a repeated attempt charges once.
		log.Printf("charge %.0f for %s (key %s, attempt %d)", amount, job.BusinessKey, job.IdempotencyKey, job.Failures+1)
		return nil, nil
	})
	if err != nil {
		log.Fatal(err)
	}
}
