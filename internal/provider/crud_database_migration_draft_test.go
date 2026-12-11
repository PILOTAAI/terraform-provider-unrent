package provider

import (
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestDatabaseMigrationDraftLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const id = "dbm_aaaaaaaaaaaaaaaaaaaa"
	const address = "unrent_database_migration_draft.orders"
	var writes atomic.Int64
	var advanced, missing atomic.Bool
	record := func() map[string]any {
		phase, generation := "draft", 1
		if advanced.Load() {
			phase, generation = "discover", 2
		}
		return map[string]any{"id": id, "org": fakeOrg, "generation": generation, "phase": phase,
			"database": "production/orders", "target_database": "production/orders_next", "engine": "postgres",
			"source_site": "site_aaaaaaaaaaaaaaaaaaaa", "target_site": "site_bbbbbbbbbbbbbbbbbbbb",
			"residency_policy": "dbp_cccccccccccccccccccc", "protection_policy": "dpp_dddddddddddddddddddd"}
	}
	f.handle("putDatabaseMigrationIntent", func(_ *fakeAPI, r req) (int, any) {
		writes.Add(1)
		if r.P["dbmigration"] != id || r.Body["phase"] != "draft" || r.Body["generation"] != float64(1) ||
			r.Body["phase_generation"] != float64(1) || r.Body["writer_generation"] != float64(1) || r.Body["target_database"] != "production/orders_next" {
			t.Errorf("unexpected draft request: %v %v", r.P, r.Body)
		}
		return 201, record()
	})
	f.handle("getDatabaseMigrationIntent", func(_ *fakeAPI, r req) (int, any) {
		if r.P["dbmigration"] != id {
			t.Errorf("unexpected draft read: %v", r.P)
		}
		if missing.Load() {
			return 404, map[string]any{"error": "not found"}
		}
		return 200, record()
	})
	config := f.providerConfig() + `
resource "unrent_database_migration_draft" "orders" {
  id                = "dbm_aaaaaaaaaaaaaaaaaaaa"
  database          = "production/orders"
  target_database   = "production/orders_next"
  engine            = "postgres"
  source_site       = "site_aaaaaaaaaaaaaaaaaaaa"
  target_site       = "site_bbbbbbbbbbbbbbbbbbbb"
  residency_policy  = "dbp_cccccccccccccccccccc"
  protection_policy = "dpp_dddddddddddddddddddd"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: config, Check: resource.TestCheckResourceAttr(address, "phase", "draft")},
			{Config: strings.Replace(config, "production/orders_next", "production/different", 1), ExpectError: regexp.MustCompile(`Migration drafts are immutable`)},
			{PreConfig: func() { advanced.Store(true) }, Config: config, Check: resource.TestCheckResourceAttr(address, "phase", "discover")},
			{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateId: id},
			// Forget the already deleted draft when its configuration is removed.
			{PreConfig: func() { missing.Store(true) }, Config: f.providerConfig()},
		},
	})
	if writes.Load() != 1 {
		t.Errorf("expected one draft write, got %d", writes.Load())
	}
}
