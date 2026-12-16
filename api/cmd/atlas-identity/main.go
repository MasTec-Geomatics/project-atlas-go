// Command atlas-identity performs one owner-reviewed operation on a trusted host.
// Both session proofs arrive via a protected pipe, never command-line arguments.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/provision"
	"github.com/jackc/pgx/v5/pgxpool"
)

type input struct {
	Request       provision.Request `json:"request"`
	Token         string            `json:"token"`
	ApproverToken string            `json:"approver_token"`
}

func main() {
	if len(os.Args) != 1 {
		slog.Error("provide one provisioning request on standard input")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	id, err := run(ctx, os.Stdin)
	stop()
	if err != nil {
		slog.Error("identity_provisioning_failed", "error", err)
		os.Exit(1)
	}
	slog.Info("identity_provisioned", "employee_id", id)
}

func run(ctx context.Context, r io.ReadCloser) (int64, error) {
	v, err := identity.ConfiguredVerifier()
	if err != nil || v == nil {
		return 0, errors.New("configure Clerk session verification")
	}
	dsn := os.Getenv("ATLAS_PROVISION_DATABASE_URL")
	if dsn == "" {
		return 0, errors.New("ATLAS_PROVISION_DATABASE_URL is required")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil || config.ConnConfig.Database != "atlas" {
		return 0, errors.New("provisioning requires an atlas connection")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	in, err := awaitInput(ctx, r)
	if err != nil {
		return 0, err
	}
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return 0, errors.New("initialize provisioning connection")
	}
	defer db.Close()
	now := time.Now()
	in.Request.Approver = proof(ctx, v, in.ApproverToken, now)
	// The service records a refusal for absent, stale or unverifiable proofs.
	return provision.Apply(ctx, db, in.Request, proof(ctx, v, in.Token, now))
}

func awaitInput(ctx context.Context, r io.ReadCloser) (input, error) {
	type result struct {
		in  input
		err error
	}
	done := make(chan result, 1)
	go func() {
		in, err := readInput(r)
		done <- result{in, err}
	}()
	select {
	case <-ctx.Done():
		// An inherited blocking descriptor can stall Close until the producer
		// writes. Let the one-shot command exit even in that case.
		go func() { _ = r.Close() }()
		return input{}, ctx.Err()
	case res := <-done:
		return res.in, res.err
	}
}

func readInput(r io.Reader) (input, error) {
	const limit = 64 << 10
	invalid := errors.New("expected one provisioning JSON object of at most 64 KiB")
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(data) > limit {
		return input{}, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var in *input
	if err := dec.Decode(&in); err != nil || in == nil || dec.Decode(new(any)) != io.EOF {
		return input{}, invalid
	}
	return *in, nil
}

func proof(ctx context.Context, v identity.Verifier, token string, now time.Time) identity.Subject {
	if token == "" {
		return identity.Subject{}
	}
	subject, err := v.Verify(ctx, token)
	if err != nil || !provision.Fresh(subject, now) {
		return identity.Subject{}
	}
	return subject
}
