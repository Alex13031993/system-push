// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"pushservice/internal/admincli"
	"pushservice/internal/core"
	"pushservice/internal/postgres"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL is required")
		os.Exit(2)
	}
	repository, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer repository.Close()
	if err := admincli.Run(ctx, os.Args[1:], os.Stdout, core.NewDeviceService(repository)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
