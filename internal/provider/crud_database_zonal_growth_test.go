package provider

import (
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestDatabaseZonalGrowthRequestResource(t *testing.T) {
	acceptanceBinary(t)
	for _, provider := range []struct{ kind, api, volume, capacity, action, diskProvider string }{
		{"azure", "AzureVolumeGrowth", "orders-data", "size_gib", "database.azure.volume.grow", "azure"},
		{"gcp", "GcpVolumeGrowth", "orders-data", "size_gib", "database.gcp.volume.grow", "gcp"},
		{"aws", "EbsGrowth", "vol-0123456789abcdef0", "size_gib", "database.ebs.grow", ""},
		{"hetzner", "HetznerVolumeGrowth", "2705", "size_gb", "database.hetzner.volume.grow", ""},
	} {
		t.Run(provider.kind, func(t *testing.T) {
			f := newFakeAPI(t)
			const change = "c85dbf17-4739-4074-8bd7-36b759bd7769"
			const agent = "agt_aaaaaaaaaaaaaaaaaaaa"
			const key = "orders-128-change-v1"
			const address = "unrent_database_zonal_growth_request.orders"
			var requests atomic.Int64
			var applied atomic.Bool
			var missing atomic.Bool
			answer := func(size int) map[string]any {
				state := "pending_approval"
				if applied.Load() {
					state = "applied"
				}
				disk := map[string]any{"volume": provider.volume, provider.capacity: size}
				if provider.diskProvider != "" {
					disk["provider"] = provider.diskProvider
				}
				return map[string]any{"change": change, "state": state, "approve_url": "https://app.unrent.dev/org_test/database-control",
					"review": map[string]any{"id": change, "action": provider.action, "env": "production", "database": "orders", "agent": agent, "disk": disk}}
			}
			f.handle("requestDatabase"+provider.api, func(_ *fakeAPI, r req) (int, any) {
				requests.Add(1)
				if r.P["env"] != "production" || r.P["db"] != "orders" || r.Body["agent_id"] != agent || r.Body["volume_id"] != provider.volume || r.Body["idempotency_key"] != key ||
					r.Body[provider.capacity] != float64(128) || len(r.Body) != 4 {
					t.Errorf("wrong native growth request: %v %v", r.P, r.Body)
				}
				return 202, answer(128)
			})
			f.handle("getDatabase"+provider.api, func(_ *fakeAPI, r req) (int, any) {
				if r.P["env"] != "production" || r.P["db"] != "orders" || r.P["dbroutechange"] != change {
					t.Errorf("wrong native growth lookup: %v", r.P)
				}
				if missing.Load() {
					return 404, map[string]any{"error": "not found"}
				}
				return 200, answer(128)
			})
			config := f.providerConfig() + fmt.Sprintf(`
resource "unrent_database_zonal_growth_request" "orders" {
  environment     = "production"
  database        = "orders"
  provider_kind   = %q
  agent_id        = %q
  volume_id       = %q
  %s        = 128
  idempotency_key = %q
}`, provider.kind, agent, provider.volume, provider.capacity, key)
			wrongUnits := "size_gb"
			if provider.capacity == "size_gb" {
				wrongUnits = "size_gib"
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: protoV6Factories(),
				Steps: []resource.TestStep{
					{Config: strings.Replace(config, provider.capacity+"        =", wrongUnits+"        =", 1), ExpectError: regexp.MustCompile(`Invalid native volume capacity`)},
					{Config: config, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(address, "id", change), resource.TestCheckResourceAttr(address, "state", "pending_approval"))},
					{PreConfig: func() { applied.Store(true) }, Config: config, Check: resource.TestCheckResourceAttr(address, "state", "applied")},
					{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateId: provider.kind + "/production/orders/" + change + "/" + key},
					{PreConfig: func() { missing.Store(true) }, Config: config, ExpectError: regexp.MustCompile(`Native volume growth review not found`)},
					{PreConfig: func() { missing.Store(false) }, Config: f.providerConfig()},
				},
			})
			if requests.Load() != 1 {
				t.Errorf("expected one request, got %d", requests.Load())
			}
		})
	}
}

func TestDatabaseZonalGrowthRequestRejectsContradictoryReview(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const change = "c85dbf17-4739-4074-8bd7-36b759bd7769"
	f.handle("requestDatabaseAzureVolumeGrowth", func(*fakeAPI, req) (int, any) {
		return 202, map[string]any{"change": change, "state": "pending_approval", "approve_url": "https://app.unrent.dev/org_test/database-control",
			"review": map[string]any{"id": change, "action": "database.azure.volume.grow", "env": "production", "database": "orders", "agent": "agt_aaaaaaaaaaaaaaaaaaaa",
				"disk": map[string]any{"provider": "azure", "volume": "replacement", "size_gib": 128}}}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{Config: f.providerConfig() + `
resource "unrent_database_zonal_growth_request" "orders" {
  environment     = "production"
  database        = "orders"
  provider_kind   = "azure"
  agent_id        = "agt_aaaaaaaaaaaaaaaaaaaa"
  volume_id       = "orders-data"
  size_gib        = 128
  idempotency_key = "orders-128-change-v1"
}`, ExpectError: regexp.MustCompile(`Invalid native volume growth review`)}},
	})
}
