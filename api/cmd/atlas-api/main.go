package main

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/clerkadmin"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/httpapi"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/iamhandoff"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/monitor"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry/registrydb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/telemetry"
)

var version = "0.1.0"

func main() {
	if err := run(); err != nil {
		slog.Error("api_stopped", "error", err)
		os.Exit(1)
	}
}

func run() (result error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger, shutdownTelemetry, err := telemetry.Setup(ctx, "atlas-api", os.Getenv("APP_ENV"), version)
	if err != nil {
		return err
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		result = errors.Join(result, shutdownTelemetry(shutdown))
	}()
	instrument, err := telemetry.HTTP(logger)
	if err != nil {
		return err
	}

	pools, err := database.Open(ctx, os.Getenv("ATLAS_DATABASE_URL"), os.Getenv("REFERENCE_DATABASE_URL"),
		os.Getenv("ATLAS_IAM_USER"), os.Getenv("ATLAS_IAM_PASSWORD"))
	if err != nil {
		return err
	}
	defer pools.Close()

	verifier, err := identity.ConfiguredVerifier()
	if err != nil {
		return err
	}
	queue, err := execution.New(pools.Reference)
	if err != nil {
		return err
	}
	checks, err := monitor.New(pools.Reference)
	if err != nil {
		return err
	}
	store := registry.NewStore(pools.Reference)
	handoff, err := iamhandoff.ConfiguredClient()
	if err != nil {
		return err
	}
	catalog := httpapi.CatalogAccess{
		IAM: &httpapi.IAMAccess{
			Denials: pools.Atlas,
			Handoff: handoff,
			DB:      pools.IAM, Verifier: verifier,
			Provider: clerkadmin.New(os.Getenv("CLERK_ISSUER"), os.Getenv("CLERK_SECRET_KEY")),
		},
		Checks:  checks,
		Sources: httpapi.SourceAccess{Index: registrydb.New(pools.Reference), Store: &store},
		Loads:   httpapi.LoadAccess{Queries: executiondb.New(pools.Reference), Queue: queue},
		Reader:  registrydb.New(pools.Reference), Authorizer: identity.NewAuthorizer(verifier, pools.Atlas),
	}

	address := os.Getenv("ATLAS_HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8000"
	}
	server := &http.Server{
		Addr: address, Handler: httpapi.New(version, pools.Ready, catalog, instrument),
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second,
	}
	cert, key := os.Getenv("ATLAS_HTTPS_CERT"), os.Getenv("ATLAS_HTTPS_KEY")
	errs := make(chan error, 2)
	servers := []*http.Server{server}
	if cert != "" || key != "" {
		pair, err := tls.LoadX509KeyPair(cert, key)
		if err != nil {
			return errors.New("invalid HTTPS certificate or key")
		}
		secure := &http.Server{Addr: ":8444", Handler: server.Handler, ReadTimeout: 15 * time.Second, IdleTimeout: server.IdleTimeout, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}}
		servers = append(servers, secure)
		go func() { errs <- secure.ListenAndServeTLS("", "") }()
	}
	go func() { errs <- server.ListenAndServe() }()
	logger.Info("api_starting")
	var failure error
	select {
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			failure = err
		}
	case <-ctx.Done():
	}
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, srv := range servers {
		if err := srv.Shutdown(shutdown); err != nil {
			_ = srv.Close()
			failure = errors.Join(failure, err)
		}
	}
	return failure
}
