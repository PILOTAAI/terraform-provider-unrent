package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestDatabaseControlPlaneDataSources(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	siteA := "site_aaaaaaaaaaaaaaaaaaaa"
	siteB := "site_bbbbbbbbbbbbbbbbbbbb"
	f.handle("listDatabaseSites", func(_ *fakeAPI, r req) (int, any) {
		if r.Q.Get("limit") != "200" {
			t.Fatalf("limit = %q", r.Q.Get("limit"))
		}
		if r.Q.Get("after") == "" {
			return 200, map[string]any{"records": []any{map[string]any{"id": siteA, "country": "NG"}}, "next": siteA}
		}
		if r.Q.Get("after") != siteA {
			t.Fatalf("after = %q", r.Q.Get("after"))
		}
		return 200, map[string]any{"records": []any{map[string]any{"id": siteB, "country": "NG"}}, "next": nil}
	})
	for _, operation := range []string{"listDatabaseEvidence", "listDatabaseEngineCapabilities", "listDatabaseResidencyPolicies", "listDatabaseConnectionIntents", "listDatabaseTopologyIntents", "listDatabaseProtectionPolicies", "listDatabaseMigrationIntents", "listDatabaseAssuranceResults"} {
		f.handle(operation, func(_ *fakeAPI, _ req) (int, any) { return 200, map[string]any{"records": []any{}, "next": nil} })
	}
	f.handle("getDatabaseSite", func(_ *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"v": 1, "id": r.P["dbsite"], "country": "NG", "generation": 2}
	})
	f.handle("evaluateDatabaseResidency", func(_ *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"database": r.P["env"] + "/" + r.P["db"], "status": "pass", "claim_ready": true}
	})
	f.handle("getDatabaseReplica", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["db"] != "core" {
			t.Errorf("wrong replica path: %v", r.P)
		}
		return 200, map[string]any{"primary_agent": "writer", "replica": map[string]any{"state": "ready"}}
	})
	f.handle("reconcileDatabaseConnection", func(_ *fakeAPI, r req) (int, any) {
		if r.P["dbconnection"] == "cni_bbbbbbbbbbbbbbbbbbbb" {
			return 200, map[string]any{"connection": r.P["dbconnection"], "status": "blocked", "provider_route_kind": "aws_instance_route",
				"provider_routes": nil, "aws_pending_peering": map[string]string{
					"id": "pcx-0123456789abcdef0", "requester": "target", "expires_at": "2026-11-28T12:00:00.000Z",
					"route_references": "present", "requester_multipath": "enabled",
				}}
		}
		return 200, map[string]any{"connection": r.P["dbconnection"], "status": "drifted", "drift": true, "server_identity": "verified",
			"provider_route_kind": "azure_effective_route", "provider_routes": map[string]string{"source_to_target": "active", "target_to_source": "blackhole"}}
	})
	f.handle("planDatabaseHaPlacement", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["db"] != "core" || r.P["dbtopology"] != "dbt_aaaaaaaaaaaaaaaaaaaa" ||
			r.Q.Get("version") != "18" || r.Q.Get("memory_mb") != "1024" || r.Q.Get("storage_id") != "sto_aaaaaaaaaaaaaaaaaaaa" {
			t.Errorf("wrong placement path or options: %v %v", r.P, r.Q)
		}
		return 200, map[string]any{"generation": 4, "plan_digest": "sha256:" + strings.Repeat("a", 64)}
	})

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `
data "unrent_database_control_plane" "all" {}
data "unrent_database_control_record" "site" {
  record_kind = "site"
  id = "site_aaaaaaaaaaaaaaaaaaaa"
}
data "unrent_database_residency_evaluation" "core" {
  environment = "production"
  database = "core"
}
data "unrent_database_replica" "core" {
  environment = "production"
  database = "core"
}
data "unrent_database_connection_reconciliation" "core" {
  environment = "production"
  database = "core"
  connection_id = "cni_aaaaaaaaaaaaaaaaaaaa"
}
data "unrent_database_connection_reconciliation" "pending" {
  environment = "production"
  database = "core"
  connection_id = "cni_bbbbbbbbbbbbbbbbbbbb"
}
data "unrent_database_ha_placement" "core" {
  environment = "production"
  database = "core"
  topology_id = "dbt_aaaaaaaaaaaaaaaaaaaa"
  postgres_version = "18"
  memory_mb = 1024
  storage_id = "sto_aaaaaaaaaaaaaaaaaaaa"
}
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr("data.unrent_database_control_plane.all", "sites_json", regexp.MustCompile(`site_aaaaaaaaaaaaaaaaaaaa.*site_bbbbbbbbbbbbbbbbbbbb`)),
					resource.TestCheckResourceAttr("data.unrent_database_control_plane.all", "evidence_json", "[]"),
					resource.TestMatchResourceAttr("data.unrent_database_control_record.site", "document_json", regexp.MustCompile(`"generation":2.*"id":"site_aaaaaaaaaaaaaaaaaaaa"`)),
					resource.TestMatchResourceAttr("data.unrent_database_residency_evaluation.core", "result_json", regexp.MustCompile(`"claim_ready":true`)),
					resource.TestMatchResourceAttr("data.unrent_database_replica.core", "result_json", regexp.MustCompile(`"primary_agent":"writer".*"state":"ready"`)),
					resource.TestMatchResourceAttr("data.unrent_database_connection_reconciliation.core", "result_json", regexp.MustCompile(`"provider_route_kind":"azure_effective_route".*"target_to_source":"blackhole".*"server_identity":"verified".*"status":"drifted"`)),
					resource.TestMatchResourceAttr("data.unrent_database_connection_reconciliation.pending", "result_json", regexp.MustCompile(`"aws_pending_peering":\{.*"requester_multipath":"enabled","route_references":"present"\}.*"status":"blocked"`)),
					resource.TestMatchResourceAttr("data.unrent_database_ha_placement.core", "result_json", regexp.MustCompile(`"generation":4.*"plan_digest":"sha256:a{64}"`)),
				),
			},
			{
				Config: f.providerConfig() + `
data "unrent_database_control_record" "bad" {
  record_kind = "policy"
  id = "site_aaaaaaaaaaaaaaaaaaaa"
}`,
				ExpectError: regexp.MustCompile(`Record kind and id disagree`),
			},
		},
	})
}

func TestDatabaseRouteChangeDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const change = "c85dbf17-4739-4074-8bd7-36b759bd7769"
	const otherChange = "9477cf92-60ee-4c94-9b10-0360f4df7d4a"
	for operation, state := range map[string]string{
		"getAwsDatabaseRouteChange": "pending_approval", "getGcpDatabasePeeringChange": "unverified", "getAzureDatabasePeeringChange": "applied",
	} {
		f.handle(operation, func(_ *fakeAPI, r req) (int, any) {
			if r.P["env"] != "production" || r.P["db"] != "orders" || r.P["dbconnection"] != "cni_aaaaaaaaaaaaaaaaaaaa" ||
				(r.P["dbroutechange"] != change && r.P["dbroutechange"] != otherChange) {
				t.Errorf("wrong route change path: %v", r.P)
			}
			return 200, map[string]any{"change": change, "state": state, "approve_url": "https://console.invalid/private-review"}
		})
	}
	const config = `
data "unrent_database_route_change" "route" {
  environment   = "production"
  database      = "orders"
  connection_id = "cni_aaaaaaaaaaaaaaaaaaaa"
  change_id     = "c85dbf17-4739-4074-8bd7-36b759bd7769"
  provider_kind = "PROVIDER"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: f.providerConfig() + strings.Replace(config, "PROVIDER", "invalid", 1),
				ExpectError: regexp.MustCompile(`Attribute provider_kind value must be one of`)},
			{Config: f.providerConfig() + strings.NewReplacer("PROVIDER", "azure", change, otherChange).Replace(config),
				ExpectError: regexp.MustCompile(`Invalid database route status`)},
			{Config: f.providerConfig() + strings.Replace(config, "PROVIDER", "aws", 1),
				Check: resource.TestCheckResourceAttr("data.unrent_database_route_change.route", "state", "pending_approval")},
			{Config: f.providerConfig() + strings.Replace(config, "PROVIDER", "gcp", 1),
				Check: resource.TestCheckResourceAttr("data.unrent_database_route_change.route", "state", "unverified")},
			{Config: f.providerConfig() + strings.Replace(config, "PROVIDER", "azure", 1),
				Check: resource.TestCheckResourceAttr("data.unrent_database_route_change.route", "state", "applied")},
		},
	})
}

func TestDatabaseMigrationCutoverDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const migration = "dbm_aaaaaaaaaaaaaaaaaaaa"
	const other = "dbm_bbbbbbbbbbbbbbbbbbbb"
	const config = `
data "unrent_database_migration_cutover" "cutover" {
  environment  = "production"
  database     = "orders"
  migration_id = "dbm_aaaaaaaaaaaaaaaaaaaa"
}`
	f.handle("getDatabaseMigrationCutover", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["db"] != "orders" || (r.P["dbmigration"] != migration && r.P["dbmigration"] != other) {
			t.Errorf("wrong migration cutover scope: %v", r.P)
		}
		return 200, map[string]any{"migration": migration, "state": "soak", "source_storage": "fixture-private-archive",
			"finalization": map[string]any{"state": "held", "evidence": "fixture-private-evidence"}}
	})
	const address = "data.unrent_database_migration_cutover.cutover"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: f.providerConfig() + strings.Replace(config, migration, other, 1), ExpectError: regexp.MustCompile(`Invalid database cutover status`)},
			{Config: f.providerConfig() + config, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(address, "state", "soak"),
				resource.TestCheckResourceAttr(address, "finalization_state", "held"),
				resource.TestCheckNoResourceAttr(address, "source_storage"),
				resource.TestCheckNoResourceAttr(address, "evidence"),
			)},
		},
	})
}

func TestPostgresFailbackDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const promotion = "job_01M8VPJWEQX5WNRYETT4F740T2"
	const other = "job_01M8VPJWEQX5WNRYETT4F740T3"
	const config = `
data "unrent_postgres_failback" "orders" {
  environment  = "production"
  database     = "orders"
  promotion_id = "job_01M8VPJWEQX5WNRYETT4F740T2"
}`
	f.handle("getPostgresFailback", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["db"] != "orders" {
			t.Errorf("wrong failback scope: %v", r.P)
		}
		return 200, map[string]any{"promotion": promotion, "state": "rolled_back", "source": "fixture-private-source",
			"target": "fixture-private-target", "job_id": "fixture-private-job"}
	})
	const address = "data.unrent_postgres_failback.orders"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: f.providerConfig() + config, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(address, "state", "rolled_back"),
				resource.TestCheckNoResourceAttr(address, "source"),
				resource.TestCheckNoResourceAttr(address, "target"),
				resource.TestCheckNoResourceAttr(address, "job_id"),
			)},
			{Config: f.providerConfig() + strings.Replace(config, promotion, other, 1), ExpectError: regexp.MustCompile(`Invalid PostgreSQL failback status`)},
		},
	})
}

func TestDatabaseProviderVolumeGrowthDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const change = "c85dbf17-4739-4074-8bd7-36b759bd7769"
	for operation, state := range map[string]string{"getDatabaseAzureVolumeGrowth": "applied", "getDatabaseGcpVolumeGrowth": "unverified"} {
		f.handle(operation, func(_ *fakeAPI, r req) (int, any) {
			if r.P["env"] != "production" || r.P["db"] != "orders" || r.P["dbroutechange"] != change {
				t.Errorf("wrong provider growth path: %v", r.P)
			}
			return 200, map[string]any{"change": change, "state": state}
		})
	}
	const config = `
data "unrent_database_provider_volume_growth" "disk" {
  environment   = "production"
  database      = "orders"
  provider_kind = "PROVIDER"
  change_id     = "c85dbf17-4739-4074-8bd7-36b759bd7769"
  lifecycle {
    postcondition {
      condition     = self.state == "applied"
      error_message = "Provider disk growth is unresolved."
    }
  }
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: f.providerConfig() + strings.Replace(config, "PROVIDER", "gcp", 1),
				ExpectError: regexp.MustCompile(`Provider disk growth is unresolved`)},
			{Config: f.providerConfig() + strings.Replace(config, "PROVIDER", "azure", 1),
				Check: resource.TestCheckResourceAttr("data.unrent_database_provider_volume_growth.disk", "state", "applied")},
		},
	})
}

func TestDatabaseVolumeDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	f.handle("getDatabaseVolume", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" {
			t.Errorf("wrong database volume environment: %v", r.P)
		}
		switch r.P["db"] {
		case "orders":
			return 200, map[string]any{"encrypted": true, "disk_gb": 24, "reported_at": 1_800_000_000_000}
		case "unknown":
			return 200, map[string]any{"encrypted": nil, "disk_gb": nil, "reported_at": nil}
		default:
			return 404, map[string]any{"error": "not found"}
		}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `
data "unrent_database_volume" "orders" {
  environment = "production"
  database    = "orders"
}
data "unrent_database_volume" "unknown" {
  environment = "production"
  database    = "unknown"
}`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.unrent_database_volume.orders", "encrypted", "true"),
				resource.TestCheckResourceAttr("data.unrent_database_volume.orders", "disk_gb", "24"),
				resource.TestCheckResourceAttr("data.unrent_database_volume.orders", "reported_at", "1800000000000"),
				resource.TestCheckNoResourceAttr("data.unrent_database_volume.unknown", "disk_gb"),
				resource.TestCheckNoResourceAttr("data.unrent_database_volume.unknown", "encrypted"),
			),
		}},
	})
}

func TestDatabaseVolumeGrowthLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeJobs(f)
	const address = "unrent_database_volume_growth.orders"
	volume := map[string]any{"encrypted": true, "disk_gb": float64(12), "reported_at": 1_800_000_000_000}
	f.coll("encrypted-volumes")["production/orders"] = volume
	f.handle("getDatabaseVolume", func(f *fakeAPI, r req) (int, any) {
		if v, ok := f.coll("encrypted-volumes")[r.P["env"]+"/"+r.P["db"]]; ok {
			return 200, v
		}
		return notFound()
	})
	f.handle("growDatabaseVolume", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		v := f.coll("encrypted-volumes")[key]
		want, _ := r.Body["disk_gb"].(float64)
		if key != "production/orders" || v == nil || want <= v["disk_gb"].(float64) {
			t.Errorf("invalid growth request: %s, %v", key, r.Body)
			return 400, map[string]any{"error": "invalid growth request"}
		}
		job := svcJob(f, "db.volume.grow", 1, func(*fakeAPI) { v["disk_gb"] = want })
		return 202, svcApproval(job, "db.volume.grow", key)
	})
	config := func(gib int) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_database_volume_growth" "orders" {
  environment = "production"
  database    = "orders"
  disk_gb     = %d
}
`, gib)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			v, ok := f.get("encrypted-volumes", "production/orders")
			if !ok || v["disk_gb"] != float64(48) || svcCalls(f, "growDatabaseVolume") != 2 {
				return fmt.Errorf("expected the original database volume at 48 GiB after exactly two growth requests and outside growth: %v", v)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: config(24), Check: resource.TestCheckResourceAttr(address, "disk_gb", "24")},
			{Config: config(32), Check: resource.TestCheckResourceAttr(address, "disk_gb", "32")},
			{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateId: "production/orders"},
			{Config: config(24), PlanOnly: true, ExpectError: regexp.MustCompile(`(?i)cannot shrink`)},
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					volume["disk_gb"] = float64(48)
				},
				Config: config(32), PlanOnly: true, ExpectError: regexp.MustCompile(`(?i)cannot shrink`),
			},
		},
	})
}
