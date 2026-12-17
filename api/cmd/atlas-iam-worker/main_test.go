package main

import (
	"strings"
	"testing"
)

func TestRejectUnsafeWorkerConfig(t *testing.T) {
	t.Setenv("PGUSER", "atlas_iam_worker")
	t.Setenv("PGPASSWORD", "fixture")
	for _, suffix := range []string{"disable", "require", "prefer", "verify-ca", "verify-full&default_query_exec_mode=simple_protocol"} {
		if _, err := config("postgres://localhost/reference?sslmode="+suffix, "reference"); err == nil {
			t.Fatal("accepted", suffix)
		}
	}
	for _, dsn := range []string{"postgres://admin:canary@localhost/reference?sslmode=verify-full", "postgres://localhost/atlas?sslmode=verify-full", "canary"} {
		if _, err := config(dsn, "reference"); err == nil || strings.Contains(err.Error(), "canary") {
			t.Fatal("unsafe database URL handling")
		}
	}
	if _, err := config("postgres://localhost/reference?sslmode=verify-full", "reference"); err != nil {
		t.Fatal(err)
	}
}
