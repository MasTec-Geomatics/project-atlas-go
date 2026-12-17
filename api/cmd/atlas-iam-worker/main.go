package main

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/clerkadmin"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbaccess"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbtarget"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/iamhandoff"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/iamqueue"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if err := run(); err != nil {
		slog.Error("iam_worker_stopped", "error", err)
		os.Exit(1)
	}
}

func config(dsn, name string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	invalid := errors.New("IAM worker requires restricted credentials and verify-full database TLS")
	if err != nil || dsn == "" {
		return nil, invalid
	}
	c := cfg.ConnConfig
	if c.Database != name || c.User != "atlas_iam_worker" || c.Password == "" || c.Password != os.Getenv("PGPASSWORD") || c.TLSConfig == nil || c.TLSConfig.InsecureSkipVerify || c.TLSConfig.ServerName == "" || len(c.Fallbacks) != 0 || c.DefaultQueryExecMode == pgx.QueryExecModeSimpleProtocol {
		return nil, invalid
	}
	c.ConnectTimeout = 5 * time.Second
	return cfg, nil
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a, err := config(os.Getenv("ATLAS_DATABASE_URL"), "atlas")
	if err != nil {
		return err
	}
	j, err := config(os.Getenv("REFERENCE_DATABASE_URL"), "reference")
	if err != nil {
		return err
	}
	e := j.Copy()
	e.ConnConfig.User = os.Getenv("ATLAS_EXECUTOR_USER")
	e.ConnConfig.Password = os.Getenv("ATLAS_EXECUTOR_PASSWORD")
	if e.ConnConfig.User != "atlas_iam_executor" || e.ConnConfig.Password == "" || e.ConnConfig.Password == j.ConnConfig.Password {
		return errors.New("distinct IAM executor credentials required")
	}
	if secret := os.Getenv("ATLAS_IAM_WORKER_AUTHORITY_PASSWORD"); secret == "" || secret == a.ConnConfig.Password || secret == e.ConnConfig.Password {
		return errors.New("distinct worker authority credentials required")
	}
	var pools []*pgxpool.Pool
	for _, cfg := range []*pgxpool.Config{a, j, e} {
		db, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			return errors.New("initialize IAM database pool")
		}
		defer db.Close()
		pools = append(pools, db)
	}
	atlas, jobs, executor := pools[0], pools[1], pools[2]
	execute := func(ctx context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		return dbtarget.Apply(ctx, executor, r)
	}
	verifier, err := identity.ConfiguredVerifier()
	if err != nil {
		return err
	}
	authorizer := identity.NewAuthorizer(verifier, atlas)
	handler := iamhandoff.Handler(func(ctx context.Context, header string, r dbaccess.Redemption, v string) (dbaccess.Status, error) {
		actor, err := authorizer.Check(ctx, header, "use_application")
		if err != nil {
			return dbaccess.Status{}, err
		}
		result, err := dbaccess.Redeem(ctx, atlas, actor, r, v, execute)
		if err != nil && !errors.Is(err, dbaccess.ErrConflict) && !errors.Is(err, dbaccess.ErrInvalid) && !errors.Is(err, dbaccess.ErrDenied) && !errors.Is(err, identity.ErrUnauthenticated) {
			slog.Error("iam_credential_unverified")
		}
		return result, err
	})
	tlsConfig, err := iamhandoff.ServerTLS()
	if err != nil {
		return err
	}
	addr := os.Getenv("ATLAS_IAM_ADDR")
	if addr == "" {
		addr = ":8443"
	}
	srv := &http.Server{Addr: addr, Handler: handler, TLSConfig: tlsConfig, ReadTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	provider := clerkadmin.New(os.Getenv("CLERK_ISSUER"), os.Getenv("CLERK_SECRET_KEY"))
	var wg sync.WaitGroup
	wg.Go(func() {
		repeat(ctx, "iam_queue_unavailable", 5*time.Second, func() error { return iamqueue.Run(ctx, jobs, atlas, execute) })
	})
	wg.Go(func() {
		repeat(ctx, "iam_provider_unverified", time.Minute, func() error { return lifecycle.Reconcile(ctx, atlas, provider) })
	})
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServeTLS("", "") }()
	select {
	case listenerErr := <-done:
		if !errors.Is(listenerErr, http.ErrServerClosed) {
			err = errors.New("IAM credential listener stopped")
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if srv.Shutdown(shutdown) != nil {
			_ = srv.Close()
			err = errors.New("IAM credential shutdown unconfirmed")
		}
	}
	stop()
	wg.Wait()
	return err
}

func repeat(ctx context.Context, event string, delay time.Duration, work func() error) {
	for ctx.Err() == nil {
		if work() != nil && ctx.Err() == nil {
			slog.Error(event)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
