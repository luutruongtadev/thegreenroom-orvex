// Command agent-worker is a sample agent that reports what it does to
// Orvex and asks before it books anything. It handles the "invoice-agent"
// task of examples/agent-invoice.yaml and fakes the model and the tools
// with short pauses, so the Agent tab in Operations fills in while it runs.
// Entries above 20 million wait for an accountant in the Inbox. Replace the
// fakes with real calls and keep the worker.Start and worker.Gate lines.
//
//	ORVEX_DEV=1 ./orvex engine                # terminal 1
//	go run ./examples/agent-worker -tenant demo # terminal 2
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"math/rand/v2"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/worker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8789", "Orvex gRPC address")
	tenant := flag.String("tenant", "demo", "tenant")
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
	log.Printf("invoice agent waiting for jobs in tenant %s", *tenant)
	err = worker.Run(ctx, workerpb.NewWorkerClient(conn), worker.Options{
		Tenant: *tenant, Worker: "invoice-agent", Concurrency: 4, Lease: time.Minute, Logf: log.Printf,
	}, readInvoice)
	if err != nil {
		log.Fatal(err)
	}
}

// readInvoice is the agent loop: plan, read, look up, check, conclude.
func readInvoice(ctx context.Context, job *workerpb.Job) (map[string]any, error) {
	file := job.Variables.GetFields()["invoice"].GetStringValue()
	if file == "" {
		file = "invoice.pdf"
	}
	think(ctx, "plan", 900, 60)

	_, read := worker.Start(ctx, worker.File, file)
	read.Set("mode", "read")
	pause(400)
	read.Set("bytes", 48213).End(nil)

	_, mem := worker.Start(ctx, worker.Memory, "supplier:phuc-an")
	mem.Set("mode", "read").Set("scope", "tenant")
	pause(150)
	mem.Record("supplier:phuc-an", map[string]any{"terms": "30 days", "taxId": "0312345678"}).End(nil)

	amount := int64(5_000_000 + rand.N(40)*1_000_000)
	tool(ctx, "lookup_purchase_order", map[string]any{"po": "PO-881"}, nil)

	// A subagent checks the tax ID and retries a flaky registry once.
	sub, agent := worker.Start(ctx, worker.Subagent, "tax_check")
	agent.Set("goal", "verify supplier tax ID")
	think(sub, "plan", 300, 20)
	tool(sub, "lookup_tax_id", map[string]any{"taxId": "0312345678"}, errors.New("registry timeout"))
	tool(sub, "lookup_tax_id", map[string]any{"taxId": "0312345678"}, nil)
	agent.End(nil)

	think(ctx, "conclude", 700, 90)

	// Ask before the side effect. A denial or rejection is an outcome of
	// the step, not a failure: report it and let the process route on.
	post, call := worker.Start(ctx, worker.Tool, "post_journal_entry")
	args := map[string]any{"amount": amount, "supplier": "Phuc An", "invoice": file}
	if _, err := worker.Gate(post, "post_journal_entry", args); err != nil {
		call.End(err)
		if errors.Is(err, worker.ErrDenied) {
			return map[string]any{"amount": amount, "booked": false}, nil
		}
		return nil, err
	}
	pause(300)
	call.Record(args, map[string]any{"entry": "JE-" + job.BusinessKey}).End(nil)
	return map[string]any{"amount": amount, "booked": true}, nil
}

func think(ctx context.Context, name string, ms, out int64) {
	_, call := worker.Start(ctx, worker.Model, name)
	call.Set("model", "demo-model")
	pause(ms)
	in := 1200 + rand.N(int64(800))
	call.Usage(in, out, (in*3+out*15)/10).End(nil)
}

func tool(ctx context.Context, name string, args map[string]any, fail error) {
	_, call := worker.Start(ctx, worker.Tool, name)
	pause(300 + rand.N(int64(500)))
	call.Record(args, map[string]any{"ok": fail == nil}).End(fail)
}

func pause(ms int64) { time.Sleep(time.Duration(ms) * time.Millisecond) }
