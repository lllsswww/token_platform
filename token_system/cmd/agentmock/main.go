// agentmock pulls one cluster's tasks from the control plane and writes a
// mock result. It does not create anything in Kubernetes.
//
//	go run ./cmd/agentmock --url http://127.0.0.1:8081 --token <cluster token> --once
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"token_system/internal/agentmock"
)

func main() {
	url := flag.String("url", "http://127.0.0.1:8081", "control plane base URL")
	token := flag.String("token", "", "bearer token enrolled for this cluster")
	owner := flag.String("owner", "agentmock", "lease owner reported with each claim")
	once := flag.Bool("once", false, "claim at most one task, then exit")
	every := flag.Duration("interval", 0, "pause between claims when not --once (default 2s)")
	flag.Parse()
	if *token == "" {
		log.Fatal("agentmock: --token is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := agentmock.Run(ctx, agentmock.Options{
		BaseURL:  *url,
		Token:    *token,
		Owner:    *owner,
		Once:     *once,
		Interval: *every,
	}); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
