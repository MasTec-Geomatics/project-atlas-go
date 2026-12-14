package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(); err != nil {
		logger.Error("migration_failed", "error", err)
		os.Exit(1)
	}
	logger.Info("migration_complete", "database", os.Args[1])
}

func run() error {
	if len(os.Args) != 2 {
		return fmt.Errorf("usage: atlas-migrate atlas|reference")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	target := os.Args[1]
	switch target {
	case migrations.Atlas:
		return migrations.Up(ctx, target, os.Getenv("ATLAS_DATABASE_URL"))
	case migrations.Reference:
		return migrations.Up(ctx, target, os.Getenv("REFERENCE_DATABASE_URL"))
	default:
		return fmt.Errorf("migration target must be atlas or reference")
	}
}
