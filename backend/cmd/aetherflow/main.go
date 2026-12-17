package main

import (
	"context"
	"github.com/reuien/aetherflow/internal/safelog"
	"os"
	"os/signal"
	"syscall"

	"github.com/reuien/aetherflow/internal/app"
)

func main() {
	logger := safelog.New(os.Stdout)
	safelog.Install(logger)

	config, err := app.LoadConfig(os.LookupEnv)
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx, config, logger); err != nil {
		logger.Error("AetherFlow stopped unexpectedly", "error", err)
		os.Exit(1)
	}
}
