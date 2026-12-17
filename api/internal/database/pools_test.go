package database

import (
	"strings"
	"testing"
)

func TestIAMPoolCredentials(t *testing.T) {
	const atlas = "postgres://reader:ordinary-canary@localhost/atlas?sslmode=disable"
	const reference = "postgres://reader:ordinary-canary@localhost/reference?sslmode=disable"
	for _, tc := range []struct{ user, password string }{
		{"", "iam-canary"}, {"writer", ""}, {"reader", "iam-canary"}, {"writer", "ordinary-canary"},
	} {
		pools, err := Open(t.Context(), atlas, reference, tc.user, tc.password)
		if err == nil {
			pools.Close()
			t.Fatal("accepted missing or shared IAM credentials")
		}
		if strings.Contains(err.Error(), "canary") {
			t.Fatal("credential in pool error")
		}
	}
	pools, err := Open(t.Context(), atlas, reference, "writer", "iam-canary:@/")
	if err != nil {
		t.Fatal(err)
	}
	defer pools.Close()
	reader, writer := pools.Atlas.Config().ConnConfig, pools.IAM.Config().ConnConfig
	if reader.User != "reader" || reader.Password != "ordinary-canary" || writer.User != "writer" || writer.Password != "iam-canary:@/" ||
		writer.Database != reader.Database || writer.Host != reader.Host || pools.Reference.Config().ConnConfig.User != "reader" {
		t.Fatal("expected independent IAM credentials on the same atlas database")
	}
}
