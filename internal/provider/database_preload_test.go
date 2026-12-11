package provider

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The provider's allow list is db.preload.set's (packages/schemas/jobs/db.preload.set.schema.json).
func TestPreloadAllowListIsTheJobSchemas(t *testing.T) {
	raw, err := os.ReadFile("../../../packages/schemas/jobs/db.preload.set.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Properties struct {
			Libraries struct {
				Items struct {
					Enum []string `json:"enum"`
				} `json:"items"`
			} `json:"libraries"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Properties.Libraries.Items.Enum, preloadAllowed) {
		t.Fatalf("the lists differ: %v and %v", s.Properties.Libraries.Items.Enum, preloadAllowed)
	}
}

// What the database preloads is what its server reports loaded, what was asked before its first report.
func TestPreloadEffective(t *testing.T) {
	a := preloadAPI{Wanted: []string{"pg_stat_statements"}}
	if fmt.Sprint(a.effective()) != "[pg_stat_statements]" {
		t.Fatal(a.effective())
	}
	a.Loaded = []string{}
	if len(a.effective()) != 0 {
		t.Fatal(a.effective())
	}
}

// docs/postgres.md §15: preload_libraries is sent with PUT …/preload after the database is made, and again only when it
// changes; an unknown library is refused by the plan.
func TestDatabasePreloadLibraries(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeDatabases(f)
	svcFakeDatabaseUpdate(f)
	f.handle("getDatabasePreload", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		v := f.coll("svc_preload")[key]
		libs, _ := v["libraries"].([]any)
		if libs == nil {
			libs = []any{}
		}
		return 200, map[string]any{"offered": true, "reason": nil, "capable": true, "allowed": preloadAllowed, "wanted": libs, "loaded": libs, "stage": "idle", "pending": nil}
	})
	f.handle("setDatabasePreload", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		f.coll("svc_preload_puts")[fmt.Sprint(len(f.coll("svc_preload_puts")))] = r.Body
		f.coll("svc_preload")[key] = map[string]any{"libraries": r.Body["libraries"]}
		return 201, map[string]any{"job_id": "job_preload", "state": "succeeded"}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: svcDatabaseConfig(f, "  preload_libraries = [\"pg_stat_statements\"]\n"),
				Check: func(*terraform.State) error {
					puts := f.coll("svc_preload_puts")
					if len(puts) != 1 || fmt.Sprint(puts["0"]["libraries"]) != "[pg_stat_statements]" {
						t.Errorf("setDatabasePreload: %v", puts)
					}
					return nil
				},
			},
			{Config: svcDatabaseConfig(f, "  preload_libraries = [\"pg_stat_statements\"]\n"), PlanOnly: true},
			{Config: svcDatabaseConfig(f, "  preload_libraries = [\"auto_explain\"]\n"), ExpectError: regexp.MustCompile(`(?s)value must be one of`)},
			{
				Config: svcDatabaseConfig(f, "  preload_libraries = []\n"),
				Check: func(*terraform.State) error {
					puts := f.coll("svc_preload_puts")
					if len(puts) != 2 || fmt.Sprint(puts["1"]["libraries"]) != "[]" {
						t.Errorf("setDatabasePreload: %v", puts)
					}
					return nil
				},
			},
		},
	})
}
