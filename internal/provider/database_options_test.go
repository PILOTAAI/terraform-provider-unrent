package provider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func extSet(t *testing.T, names ...string) types.Set {
	t.Helper()
	if names == nil {
		return types.SetNull(types.StringType)
	}
	v, d := types.SetValueFrom(context.Background(), types.StringType, names)
	if d.HasError() {
		t.Fatal(d)
	}
	return v
}

// docs/postgres.md §12.1: what Read keeps and what an apply sends.
func TestDatabaseOptionsDesiredState(t *testing.T) {
	ctx := context.Background()
	var o optionsAPI
	o.Requested.Extensions = []string{"earthdistance", "pgvector"}
	if got := fmt.Sprint(o.effectiveExtensions()); got != "[earthdistance pgvector]" {
		t.Fatalf("before a report: %s", got)
	}
	// A restore to before pgvector's add: the database no longer has it, so state drops it and a plan makes it again.
	o.Installed.Extensions = []struct {
		Name string `json:"name"`
	}{{"cube"}, {"earthdistance"}, {"hstore"}}
	if got := fmt.Sprint(o.effectiveExtensions()); got != "[earthdistance]" {
		t.Fatalf("drift: %s (cube and hstore, never requested, are not shown)", got)
	}
	st := &databaseModel{Name: types.StringValue("main"), Extensions: extSet(t, "earthdistance", "pgvector")}
	plan := &databaseModel{Name: types.StringValue("main"), Extensions: extSet(t, "earthdistance")}
	if b := optionsChange(ctx, plan, st); fmt.Sprint(b["extensions"]) != "[earthdistance]" {
		t.Fatalf("change: %v", b)
	}
	if w := optionsWarnings(ctx, plan, st); len(w) != 1 || !strings.Contains(w[0], "pgvector") || !strings.Contains(w[0], "RESTRICT") {
		t.Fatalf("warnings: %v", w)
	}
	// Removed from the config: Unrent's extensions are dropped (desired state), with the warning.
	if b := optionsChange(ctx, &databaseModel{Name: types.StringValue("main"), Extensions: extSet(t)}, st); fmt.Sprint(b["extensions"]) != "[]" {
		t.Fatalf("removed: %v", b)
	}
	if b := optionsChange(ctx, st, st); len(b) != 0 {
		t.Fatalf("no change: %v", b)
	}
	// Cache: only what changed; a weakening change is named.
	kst := &databaseModel{Name: types.StringValue("q"), CachePersistence: types.StringValue("aof"), MaxmemoryPolicy: types.StringValue("noeviction")}
	kplan := &databaseModel{Name: types.StringValue("q"), CachePersistence: types.StringValue("aof"), MaxmemoryPolicy: types.StringValue("allkeys-lru")}
	if b := optionsChange(ctx, kplan, kst); fmt.Sprint(b["cache"]) != "map[maxmemory_policy:allkeys-lru]" {
		t.Fatalf("cache change: %v", b)
	}
	if w := optionsWarnings(ctx, kplan, kst); len(w) != 1 || !strings.Contains(w[0], "delete keys") {
		t.Fatalf("cache warnings: %v", w)
	}
	if w := optionsWarnings(ctx, kst, kplan); len(w) != 0 {
		t.Fatalf("stronger needs no passkey: %v", w)
	}
}

// The provider's rule is the agent's (agent/internal/data/kvsettings_change_test.go TestKVWeakeningMatrix).
func TestCacheWeakensIsTheAgentsRule(t *testing.T) {
	c := func(p, m string) cacheAPI { return cacheAPI{p, m} }
	for _, tc := range []struct {
		from, to cacheAPI
		weaker   bool
	}{
		{c("aof+rdb", "noeviction"), c("aof", "noeviction"), false},
		{c("aof", "noeviction"), c("rdb", "noeviction"), true},
		{c("rdb", "noeviction"), c("none", "noeviction"), true},
		{c("none", "noeviction"), c("aof+rdb", "noeviction"), false},
		{c("aof", "noeviction"), c("aof", "volatile-lru"), true},
		{c("aof", "volatile-lru"), c("aof", "allkeys-lru"), true},
		{c("aof", "allkeys-lru"), c("aof", "volatile-ttl"), false},
	} {
		if got := cacheWeakens(tc.from, tc.to) != ""; got != tc.weaker {
			t.Errorf("%v → %v: weaker %v", tc.from, tc.to, got)
		}
	}
}

// docs/postgres.md §12.2: state holds only the extensions Terraform owns; the others are unmanaged_extensions, never
// dropped; declaring one of them adopts it (no drop: the warning says so); an import brings in none undeclared.
func TestDatabaseExtensionOwnership(t *testing.T) {
	ctx := context.Background()
	var o optionsAPI
	o.Requested.Extensions = []string{"hstore", "pg_trgm", "pgvector"}
	o.Installed.Extensions = []struct {
		Name string `json:"name"`
	}{{"cube"}, {"hstore"}, {"pg_trgm"}, {"pgvector"}}
	// An API before ownership: every requested one is Terraform's (as before), the app's own are unmanaged.
	if got := fmt.Sprint(o.effectiveExtensions(), o.unmanagedExtensions()); got != "[hstore pg_trgm pgvector] [cube]" {
		t.Fatalf("before owners: %s", got)
	}
	o.Owners = map[string]string{"hstore": "console", "pg_trgm": "terraform", "pgvector": "api"}
	o.Terraform = &struct {
		Extensions []string `json:"extensions"`
		Others     []string `json:"others"`
	}{Extensions: []string{"pg_trgm"}, Others: []string{"cube", "hstore", "pgvector"}}
	if got := fmt.Sprint(o.effectiveExtensions(), o.unmanagedExtensions()); got != "[pg_trgm] [cube hstore pgvector]" {
		t.Fatalf("owners: %s", got)
	}
	// An extension recorded before owners were kept is not Terraform's to drop.
	o.Owners["pg_trgm"] = "unknown"
	if got := fmt.Sprint(o.effectiveExtensions()); got != "[]" {
		t.Fatalf("unknown owner: %s", got)
	}
	o.Owners["pg_trgm"] = "terraform"

	// Read (refresh and import): only Terraform's in extensions, the rest in unmanaged_extensions.
	o.Engine = "postgres"
	m := &databaseModel{Name: types.StringValue("main"), Extensions: types.SetNull(types.StringType)}
	applyOptionsRead(ctx, &o, m)
	if fmt.Sprint(stringSet(ctx, m.Extensions), stringSet(ctx, m.UnmanagedExtensions)) != "[pg_trgm] [cube hstore pgvector]" {
		t.Fatalf("read: %v %v", m.Extensions, m.UnmanagedExtensions)
	}
	imported := &databaseModel{Name: types.StringValue("main"), Extensions: types.SetNull(types.StringType)}
	o.Owners["pg_trgm"] = "console"
	o.Terraform.Extensions, o.Terraform.Others = nil, []string{"cube", "hstore", "pg_trgm", "pgvector"}
	applyOptionsRead(ctx, &o, imported)
	if !imported.Extensions.IsNull() || len(stringSet(ctx, imported.UnmanagedExtensions)) != 4 {
		t.Fatalf("import of a database Terraform owns nothing of: %v %v", imported.Extensions, imported.UnmanagedExtensions)
	}
	// Another engine has no extensions to show.
	kv := &databaseModel{Name: types.StringValue("q")}
	applyOptionsRead(ctx, &optionsAPI{Engine: "valkey"}, kv)
	if !kv.UnmanagedExtensions.IsNull() {
		t.Fatalf("valkey: %v", kv.UnmanagedExtensions)
	}

	// Removing pg_trgm from the config drops only it (the API drops nothing Terraform does not own); the warning says
	// that unmanaged ones never are.
	st := &databaseModel{Name: types.StringValue("main"), Extensions: extSet(t, "pg_trgm"), UnmanagedExtensions: extSet(t, "cube", "hstore", "pgvector")}
	gone := &databaseModel{Name: types.StringValue("main"), Extensions: extSet(t)}
	if b := optionsChange(ctx, gone, st); fmt.Sprint(b["extensions"]) != "[]" {
		t.Fatalf("removed: %v", b)
	}
	if w := optionsWarnings(ctx, gone, st); len(w) != 1 || !strings.Contains(w[0], "drops the extensions pg_trgm") || !strings.Contains(w[0], "never are") {
		t.Fatalf("drop warning: %v", w)
	}
	// Declaring hstore (the console's) adopts it: sent as part of Terraform's set, with no drop, and the plan says so.
	adopt := &databaseModel{Name: types.StringValue("main"), Extensions: extSet(t, "hstore", "pg_trgm")}
	if b := optionsChange(ctx, adopt, st); fmt.Sprint(b["extensions"]) != "[hstore pg_trgm]" {
		t.Fatalf("adopt: %v", b)
	}
	if w := optionsWarnings(ctx, adopt, st); len(w) != 1 || !strings.Contains(w[0], "takes over the extensions hstore") || strings.Contains(w[0], "drops the extensions") {
		t.Fatalf("adopt warning: %v", w)
	}
}
