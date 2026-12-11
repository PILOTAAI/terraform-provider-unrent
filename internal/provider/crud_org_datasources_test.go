package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestCloudInventoryDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const connection = "pcn_aaaaaaaaaaaaaaaaaaaa"
	const deletedPageCursor = "psv_aaaaaaaaaaaaaaaaaaaa"
	f.handle("listCloudConnections", func(_ *fakeAPI, req req) (int, any) {
		if req.Q.Get("limit") != "1" || req.Q.Get("after") != "" {
			t.Errorf("unexpected connection page query: %v", req.Q)
		}
		return 200, map[string]any{"connections": []any{map[string]any{"id": connection, "provider": "azure", "name": "Lab Azure", "status": "pending",
			"credential": "federated", "token": "fixture-canary", "setup": map[string]any{"token": "nested-fixture-canary"},
			"error": "provider-fixture-canary"}}, "next_after": connection}
	})
	f.handle("listCloudServers", func(_ *fakeAPI, req req) (int, any) {
		switch req.Q.Get("after") {
		case deletedPageCursor:
			return 200, map[string]any{"servers": []any{}, "next_after": nil}
		case "":
			return 200, map[string]any{"servers": []any{map[string]any{"id": deletedPageCursor, "connection_id": connection, "provider": "azure",
				"name": "lab-vm", "status": "connected", "location": "westeurope", "azure_nvme_zone": "1", "server_type": "Standard_D2s_v6",
				"password": "server-fixture-canary", "error": "provider-fixture-canary"}}, "next_after": nil}
		default:
			t.Fatalf("unexpected server page query: %v", req.Q)
			return 500, nil
		}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `
data "unrent_cloud_inventory" "connections" {
  kind  = "connections"
  limit = 1
}
data "unrent_cloud_inventory" "servers" {
  kind  = "servers"
  after = "psv_aaaaaaaaaaaaaaaaaaaa"
}
data "unrent_cloud_inventory" "first_servers" {
  kind = "servers"
}
`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.unrent_cloud_inventory.connections", "records_json", `[{"id":"pcn_aaaaaaaaaaaaaaaaaaaa","provider":"azure","name":"Lab Azure","status":"pending","credential":"federated"}]`),
				resource.TestCheckResourceAttr("data.unrent_cloud_inventory.connections", "next_after", connection),
				resource.TestCheckResourceAttr("data.unrent_cloud_inventory.first_servers", "records_json", `[{"id":"psv_aaaaaaaaaaaaaaaaaaaa","provider":"azure","name":"lab-vm","status":"connected","connection_id":"pcn_aaaaaaaaaaaaaaaaaaaa","location":"westeurope","server_type":"Standard_D2s_v6","azure_nvme_zone":"1"}]`),
				resource.TestCheckResourceAttr("data.unrent_cloud_inventory.servers", "records_json", "[]"),
				resource.TestCheckNoResourceAttr("data.unrent_cloud_inventory.servers", "next_after"),
			),
		}},
	})
}

// Data sources unrent_servers, unrent_project and unrent_members against realistic lists.

func TestOrgServersDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	f.handle("listServers", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"servers": []map[string]any{
			{"id": "agt_00000000000000000101", "name": "web-1", "mode": "production", "version": "1.42.0", "os": "linux", "arch": "amd64", "connected": true, "last_seen": 1763600000000},
			{"id": "agt_00000000000000000102", "name": "db-1", "mode": "production", "version": "1.41.3", "os": "linux", "arch": "arm64", "connected": false, "last_seen": 1763500000000},
			// Enrolled but never connected: name, version, os and arch are unknown.
			{"id": "agt_00000000000000000103", "name": nil, "mode": "sandbox", "version": nil, "os": nil, "arch": nil, "connected": false, "last_seen": nil},
		}}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `
data "unrent_servers" "all" {}
data "unrent_servers" "web" { name = "web-1" }
data "unrent_servers" "none" { name = "nope" }
`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.unrent_servers.all", "servers.#", "3"),
				resource.TestCheckResourceAttr("data.unrent_servers.all", "servers.1.id", "agt_00000000000000000102"),
				resource.TestCheckResourceAttr("data.unrent_servers.all", "servers.1.arch", "arm64"),
				resource.TestCheckResourceAttr("data.unrent_servers.all", "servers.1.connected", "false"),
				resource.TestCheckResourceAttr("data.unrent_servers.all", "servers.2.mode", "sandbox"),
				resource.TestCheckNoResourceAttr("data.unrent_servers.all", "servers.2.name"),
				resource.TestCheckNoResourceAttr("data.unrent_servers.all", "servers.2.version"),
				resource.TestCheckResourceAttr("data.unrent_servers.web", "servers.#", "1"),
				resource.TestCheckResourceAttr("data.unrent_servers.web", "servers.0.id", "agt_00000000000000000101"),
				resource.TestCheckResourceAttr("data.unrent_servers.web", "servers.0.version", "1.42.0"),
				resource.TestCheckResourceAttr("data.unrent_servers.web", "servers.0.os", "linux"),
				resource.TestCheckResourceAttr("data.unrent_servers.web", "servers.0.connected", "true"),
				resource.TestCheckResourceAttr("data.unrent_servers.none", "servers.#", "0"),
			),
		}},
	})
}

func TestOrgProjectDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	f.handle("listProjects", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"projects": []map[string]any{
			{"id": "prj_default", "name": "Default", "default": true, "archived": false, "environments": []string{"production", "staging"}, "created_at": 1700000000000, "archived_at": nil},
			// An archived project with the same name as an active one: the data source finds the active one.
			{"id": "prj_00000000000000000007", "name": "shop", "default": false, "archived": true, "environments": []string{}, "created_at": 1700000001000, "archived_at": 1700000002000},
			{"id": "prj_00000000000000000008", "name": "shop", "default": false, "archived": false, "environments": []string{"shop-prod", "shop-staging", "shop-pr-12"}, "created_at": 1700000003000, "archived_at": nil},
			{"id": "prj_00000000000000000009", "name": "legacy", "default": false, "archived": true, "environments": []string{}, "created_at": 1700000004000, "archived_at": 1700000005000},
		}}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `
data "unrent_project" "by_name" { name = "shop" }
data "unrent_project" "by_id" { id = "prj_default" }
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.unrent_project.by_name", "id", "prj_00000000000000000008"),
					resource.TestCheckResourceAttr("data.unrent_project.by_name", "environments.#", "3"),
					resource.TestCheckResourceAttr("data.unrent_project.by_name", "environments.2", "shop-pr-12"),
					resource.TestCheckResourceAttr("data.unrent_project.by_id", "name", "Default"),
					resource.TestCheckResourceAttr("data.unrent_project.by_id", "environments.#", "2"),
					resource.TestCheckResourceAttr("data.unrent_project.by_id", "environments.0", "production"),
				),
			},
			// An archived project is not found, by name or by id.
			{Config: f.providerConfig() + `data "unrent_project" "p" { name = "legacy" }`, ExpectError: regexp.MustCompile(`No active project matches legacy`)},
			{Config: f.providerConfig() + `data "unrent_project" "p" { id = "prj_00000000000000000007" }`, ExpectError: regexp.MustCompile(`No active project matches`)},
			// Exactly one of id and name (not the last step: the post-test destroy runs the last configuration).
			{Config: f.providerConfig() + `data "unrent_project" "p" {}`, ExpectError: regexp.MustCompile(`Exactly one of these attributes must be configured`)},
			{Config: f.providerConfig() + `data "unrent_project" "p" { name = "Default" }`, Check: resource.TestCheckResourceAttr("data.unrent_project.p", "id", "prj_default")},
		},
	})
}

func TestOrgMembersDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	orgFakeMembers(f)
	owner, dev, viewer := orgSeedMembers(f)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `data "unrent_members" "m" {}`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.#", "3"),
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.0.id", owner),
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.0.role", "owner"),
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.0.approver", "true"),
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.0.email", "ada@acme.dev"),
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.1.id", dev),
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.1.name", "Dev Eloper"),
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.1.role", "developer"),
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.2.id", viewer),
				resource.TestCheckResourceAttr("data.unrent_members.m", "members.2.approver", "false"),
			),
		}},
	})
}
