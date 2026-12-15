package acquisition

import (
	"os"
	"syscall"
	"testing"
)

func TestStorageExhaustion(t *testing.T) {
	for _, cause := range []error{syscall.ENOSPC, syscall.EDQUOT} {
		failure := classify(t.Context(), &os.PathError{Op: "write", Path: "/tmp/private", Err: cause})
		if failure.Kind != "storage_full" || failure.Retryable {
			t.Fatalf("unexpected failure %v", failure)
		}
	}
}
