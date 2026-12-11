package provider

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// docs/postgres.md §12, docs/data-engines.md §8.1: extensions and cache settings reach POST /databases when the
// database is created, and a later change is made in place (docs/postgres.md §12.1: never a replacement, which would
// drop it).
func TestDatabaseExtensionsAndCacheAreSetAtCreate(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeDatabases(f)
	svcFakeDatabaseUpdate(f)
	create := f.handlers["createDatabase"]
	f.handle("createDatabase", func(f *fakeAPI, r req) (int, any) {
		f.coll("db_bodies")[fmt.Sprint(r.Body["name"])] = r.Body
		return create(f, r)
	})
	pg := "  extensions = [\"pg_trgm\", \"earthdistance\", \"uuid-ossp\"]\n"
	kv := f.providerConfig() + fmt.Sprintf(`resource "unrent_database" "queue" {
  environment       = "production"
  name              = "queue"
  server_id         = %q
  engine            = "valkey"
  version           = "9.1"
  cache_persistence = "aof"
  maxmemory_policy  = "noeviction"
}
`, svcAgent)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: svcDatabaseConfig(f, pg),
				Check: func(*terraform.State) error {
					b, _ := f.get("db_bodies", "main")
					if fmt.Sprint(b["extensions"]) != "[earthdistance pg_trgm uuid-ossp]" || b["cache"] != nil {
						t.Errorf("createDatabase body: %v", b)
					}
					return nil
				},
			},
			// docs/postgres.md §12.1: changed in place through PUT …/options (never a replacement).
			{
				Config: svcDatabaseConfig(f, "  extensions = [\"pg_trgm\", \"pgvector\"]\n"),
				Check: func(*terraform.State) error {
					puts := f.coll("svc_option_puts")
					if b := puts[fmt.Sprint(len(puts)-1)]; fmt.Sprint(b["extensions"]) != "[pg_trgm pgvector]" {
						t.Errorf("setDatabaseOptions body: %v", b)
					}
					if len(f.coll("svc_drops")) != 0 {
						t.Error("an extension change dropped the database")
					}
					return nil
				},
			},
			{Config: svcDatabaseConfig(f, "  extensions = [\"pg_stat_statements\"]\n"), ExpectError: regexp.MustCompile(`(?s)value must be one of`)},
			{
				Config: kv,
				Check: func(*terraform.State) error {
					b, _ := f.get("db_bodies", "queue")
					if c, _ := b["cache"].(map[string]any); c["persistence"] != "aof" || c["maxmemory_policy"] != "noeviction" {
						t.Errorf("createDatabase body: %v", b)
					}
					return nil
				},
			},
			{
				Config: strings.Replace(kv, `"aof"`, `"rdb"`, 1),
				Check: func(*terraform.State) error {
					puts := f.coll("svc_option_puts")
					if c, _ := puts[fmt.Sprint(len(puts)-1)]["cache"].(map[string]any); c["persistence"] != "rdb" {
						t.Errorf("setDatabaseOptions body: %v", puts)
					}
					return nil
				},
			},
		},
	})
}

// The provider's list is db.create's (packages/schemas/jobs/db.create.schema.json).
func TestPGExtensionsAreTheJobSchemas(t *testing.T) {
	raw, err := os.ReadFile("../../../packages/schemas/jobs/db.create.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	b := string(raw)
	for _, e := range pgExtensions {
		if !strings.Contains(b, `"`+e+`"`) {
			t.Errorf("%s is not in db.create's schema", e)
		}
	}
	if strings.Count(b, `"pgvector"`) != 1 || len(pgExtensions) != 15 {
		t.Errorf("the lists differ: %v", pgExtensions)
	}
}

// docs/postgres.md §12.2: Terraform owns only what it declared. The fake keeps owners as the API does (src/db-options/do.ts:
// a PUT from the provider, told apart by its User-Agent, is Terraform's declared set). An extension the console added
// is shown in unmanaged_extensions, makes no diff and is never dropped; declaring it adopts it without a drop; removing
// the extensions from the config drops only Terraform's; an import brings in only Terraform's.
func TestDatabaseExtensionsTerraformOwnsOnlyWhatItDeclared(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeDatabases(f)
	svcFakeDatabaseUpdate(f)
	const res = "unrent_database.main"
	requested := map[string]string{} // extension → owner
	var dropped []string
	create := f.handlers["createDatabase"]
	f.handle("createDatabase", func(f *fakeAPI, r req) (int, any) {
		if !strings.HasPrefix(r.H.Get("User-Agent"), "terraform-provider-unrent/") {
			t.Errorf("the provider did not identify itself: %q", r.H.Get("User-Agent"))
		}
		if v, ok := r.Body["extensions"].([]any); ok {
			for _, e := range v {
				requested[fmt.Sprint(e)] = "terraform"
			}
		}
		requested["citext"] = "console" // added in the console since
		return create(f, r)
	})
	view := func() map[string]any {
		names := []string{}
		for e := range requested {
			names = append(names, e)
		}
		sort.Strings(names)
		installed, owners, mine, others := []any{}, map[string]any{}, []any{}, []any{}
		for _, e := range names {
			installed = append(installed, map[string]any{"name": e, "version": "1.0"})
			owners[e] = requested[e]
			if requested[e] == "terraform" {
				mine = append(mine, e)
			} else {
				others = append(others, e)
			}
		}
		installed = append(installed, map[string]any{"name": "hstore", "version": "1.8"}) // the app made it itself
		others = append(others, "hstore")
		ext := []any{}
		for _, e := range names {
			ext = append(ext, e)
		}
		return map[string]any{"engine": "postgres", "requested": map[string]any{"extensions": ext, "cache": nil}, "installed": map[string]any{"extensions": installed, "cache": nil},
			"pending": []any{}, "capable": true, "owners": owners, "terraform": map[string]any{"extensions": mine, "others": others}}
	}
	f.handle("getDatabaseOptions", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("svc_databases")[r.P["env"]+"/"+r.P["db"]]; !ok {
			return notFound()
		}
		return 200, view()
	})
	f.handle("setDatabaseOptions", func(f *fakeAPI, r req) (int, any) {
		f.coll("svc_option_puts")[fmt.Sprint(len(f.coll("svc_option_puts")))] = r.Body
		declared := map[string]bool{}
		for _, e := range r.Body["extensions"].([]any) {
			declared[fmt.Sprint(e)] = true
		}
		for e, owner := range requested {
			if owner == "terraform" && !declared[e] {
				dropped = append(dropped, e)
				delete(requested, e)
			}
		}
		for e := range declared {
			requested[e] = "terraform"
		}
		return 200, map[string]any{"jobs": []any{}, "options": view()}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: svcDatabaseConfig(f, "  extensions = [\"pgvector\"]\n"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "extensions.#", "1"),
					resource.TestCheckTypeSetElemAttr(res, "extensions.*", "pgvector"),
					resource.TestCheckResourceAttr(res, "unmanaged_extensions.#", "2"),
					resource.TestCheckTypeSetElemAttr(res, "unmanaged_extensions.*", "citext"),
					resource.TestCheckTypeSetElemAttr(res, "unmanaged_extensions.*", "hstore"),
				),
			},
			// The console's citext and the app's hstore make no diff.
			{Config: svcDatabaseConfig(f, "  extensions = [\"pgvector\"]\n"), PlanOnly: true},
			// An import brings in only what Terraform owns.
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: svcDatabaseConfig(f, "  extensions = [\"pgvector\"]\n"), ImportStateVerifyIgnore: []string{"final_backup", "keep_days"}},
			// Adoption: declaring citext takes it over in place; nothing is dropped.
			{
				Config: svcDatabaseConfig(f, "  extensions = [\"citext\", \"pgvector\"]\n"),
				Check: func(*terraform.State) error {
					puts := f.coll("svc_option_puts")
					if b := puts[fmt.Sprint(len(puts)-1)]; fmt.Sprint(b["extensions"]) != "[citext pgvector]" || len(dropped) != 0 || requested["citext"] != "terraform" {
						t.Errorf("adoption: %v, dropped %v, owners %v", b, dropped, requested)
					}
					return nil
				},
			},
			// Removed from the config: Terraform's own are dropped (both, citext now included); the app's hstore stays.
			{
				Config: svcDatabaseConfig(f, ""),
				Check: func(s *terraform.State) error {
					sort.Strings(dropped)
					if fmt.Sprint(dropped) != "[citext pgvector]" {
						t.Errorf("dropped %v", dropped)
					}
					return resource.TestCheckResourceAttr(res, "unmanaged_extensions.#", "1")(s)
				},
			},
		},
	})
}
