package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// docs/postgres.md §13: a pooled link asks the API for the pool's names (an unpooled one sends exactly what it sent
// before), and the pooler's schema offers what db.pooler.set takes: no statement mode, the schema's bounds.
func TestDatabasePoolerSchemaAndPooledLink(t *testing.T) {
	plain := linkBody(&databaseLinkModel{Service: types.StringValue("web"), Pooled: types.BoolValue(false)})
	if len(plain) != 1 || plain["service"] != "web" {
		t.Fatalf("unpooled body: %v", plain)
	}
	if b := linkBody(&databaseLinkModel{Service: types.StringValue("web"), Pooled: types.BoolValue(true)}); b["pooled"] != true {
		t.Fatalf("pooled body: %v", b)
	}
	var resp resource.SchemaResponse
	newDatabasePoolerResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	for _, k := range []string{"environment", "database", "server_id", "upstream", "mode", "max_client_conn", "pool_size", "reserve_pool_size", "host", "port"} {
		if _, ok := resp.Schema.Attributes[k]; !ok {
			t.Fatalf("no attribute %s", k)
		}
	}
	if d := resp.Schema.Attributes["mode"].GetMarkdownDescription(); d == "" {
		t.Fatal("mode undocumented")
	}
}
