package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	apply := flag.Bool("apply", false, "import into the configured reference database")
	actor := flag.String("actor", "", "attribute imported revisions to this migration identity")
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(logger, *apply, *actor); err != nil {
		logger.Error("catalog_import_failed", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, apply bool, actor string) error {
	if flag.NArg() != 0 {
		return errors.New("pass the exported JSON catalog on standard input")
	}
	const maxCatalogBytes = 32 << 20
	reader := &io.LimitedReader{R: os.Stdin, N: maxCatalogBytes + 1}
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	var sources []registry.LegacySource
	if err := decoder.Decode(&sources); err != nil {
		var syntax *json.SyntaxError
		var mismatch *json.UnmarshalTypeError
		switch {
		case errors.As(err, &syntax):
			return fmt.Errorf("invalid catalog JSON syntax at byte %d", syntax.Offset)
		case errors.As(err, &mismatch):
			return fmt.Errorf("invalid catalog value type at byte %d", mismatch.Offset)
		default:
			return fmt.Errorf("invalid catalog JSON near byte %d", decoder.InputOffset())
		}
	}
	if err := decoder.Decode(new(any)); err != io.EOF || reader.N == 0 {
		return errors.New("expected one catalog JSON array within the size limit")
	}
	if err := registry.ValidateLegacy(sources); err != nil {
		return err
	}
	if !apply {
		logger.Info("catalog_validation_complete", "sources", len(sources))
		return nil
	}
	if strings.TrimSpace(actor) == "" {
		return errors.New("apply mode requires a migration actor")
	}
	dsn := os.Getenv("REFERENCE_DATABASE_URL")
	if dsn == "" {
		return errors.New("REFERENCE_DATABASE_URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return errors.New("invalid reference database configuration")
	}
	defer pool.Close()
	var target string
	if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&target); err != nil {
		return fmt.Errorf("connect to reference database: %s", database.FailureKind(err))
	}
	if target != "reference" {
		return errors.New("catalog import requires the reference database")
	}
	result, err := registry.NewStore(pool).ImportLegacy(ctx, actor, sources)
	if err != nil {
		return importFailure(err)
	}
	logger.Info("catalog_import_complete", "inserted", result.Inserted, "existing", result.Existing)
	return nil
}

func importFailure(err error) error {
	category := "transaction"
	var reason string
	if errors.Is(err, registry.ErrSourceConfiguration) {
		category = "configuration"
		reason = "invalid_source_configuration"
	} else {
		reason = database.FailureKind(err)
	}
	var source *registry.ImportError
	if errors.As(err, &source) {
		return fmt.Errorf("catalog %s failed for source %d: %s", category, source.SourceID, reason)
	}
	return fmt.Errorf("catalog %s failed: %s", category, reason)
}
