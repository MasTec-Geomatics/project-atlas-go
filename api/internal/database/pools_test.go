package database

import (
	"strings"
	"testing"
)

func TestAdminPoolCredentials(t *testing.T) {
	const atlas = "postgres://reader:ordinary-canary@localhost/atlas?sslmode=disable"
	const reference = "postgres://reader:ordinary-canary@localhost/reference?sslmode=disable"
	for _, password := range []string{"", "ordinary-canary"} {
		pools, err := Open(t.Context(), atlas, reference, password)
		if err == nil {
			pools.Close()
			t.Fatal("accepted missing or shared Admin credentials")
		}
		if strings.Contains(err.Error(), "canary") {
			t.Fatal("credential in pool error")
		}
	}
	pools, err := Open(t.Context(), atlas, reference, "admin-canary:@/")
	if err != nil {
		t.Fatal(err)
	}
	defer pools.Close()
	reader, writer := pools.Atlas.Config().ConnConfig, pools.Admin.Config().ConnConfig
	if reader.User != "reader" || reader.Password != "ordinary-canary" || writer.User != "atlas_admin" || writer.Password != "admin-canary:@/" ||
		writer.Database != reader.Database || writer.Host != reader.Host || pools.Reference.Config().ConnConfig.User != "reader" {
		t.Fatal("expected independent Admin credentials on the same atlas database")
	}
}
