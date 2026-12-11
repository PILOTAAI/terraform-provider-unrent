package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// envsFakeSandboxes: the organisation's sandbox settings (a singleton in "sandbox" under "settings"; GET and PUT
// answer {settings, servers}, PUT merges the fields sent, as the API does) and the open sandboxes (listSandboxes).
func envsFakeSandboxes(f *fakeAPI) {
	f.coll("sandbox")["settings"] = map[string]any{"servers": []any{}, "max_open": 0, "per_project": 3, "ttl_hours": 4, "max_hours": 72}
	servers := []any{
		map[string]any{"id": "agt_aaaaaaaaaaaaaaaa", "name": "sbx-1", "problem": nil, "budget_mb": 8192, "planned_mb": 1536, "free_mb": 6656, "open": 2},
		map[string]any{"id": "agt_cccccccccccccccc", "name": nil, "problem": "runs production-tier environment live-eu", "budget_mb": nil, "planned_mb": 0, "free_mb": nil, "open": 0},
	}
	f.handle("getSandboxSettings", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"settings": f.coll("sandbox")["settings"], "servers": servers}
	})
	f.handle("setSandboxSettings", func(f *fakeAPI, r req) (int, any) {
		s := f.coll("sandbox")["settings"]
		merge(s, r.Body, "servers", "max_open", "per_project", "ttl_hours", "max_hours")
		return 200, map[string]any{"settings": s, "servers": servers}
	})
	f.handle("listSandboxes", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"servers": servers, "sandboxes": []any{
			map[string]any{"id": "sbx_00000000000000000002", "env": "sbx-fix-login-2b7c", "project": "prj_shop0001", "task": "fix the login redirect", "source": "staging",
				"server": "agt_aaaaaaaaaaaaaaaa", "state": "open", "status": "live", "client": "Claude Code", "expires_at": 1767240000000,
				"services": []any{map[string]any{"name": "web", "url": "https://web-sbx-fix-login-2b7c.example.dev", "live": true}, map[string]any{"name": "worker", "url": nil, "live": false}}},
			map[string]any{"id": "sbx_00000000000000000001", "env": "sbx-docs-9a1f", "project": "prj_default", "task": "docs preview", "source": "dev",
				"server": "agt_aaaaaaaaaaaaaaaa", "state": "preparing", "status": "preparing", "client": nil, "expires_at": nil, "services": []any{}},
		}}
	})
}

func TestSandboxSettingsLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	envsFakeSandboxes(f)
	cfg := func(body string) string {
		return f.providerConfig() + "resource \"unrent_sandbox_settings\" \"s\" {\n" + body + "\n}\n"
	}
	v1 := cfg(`  server_ids = ["agt_aaaaaaaaaaaaaaaa"]`)
	v2 := cfg(`  server_ids  = ["agt_bbbbbbbbbbbbbbbb", "agt_aaaaaaaaaaaaaaaa"]
  max_open    = 10
  per_project = 4
  ttl_hours   = 8`)
	settings := func() map[string]any { s, _ := f.get("sandbox", "settings"); return s }
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			s := settings()
			if sv, _ := s["servers"].([]any); len(sv) != 0 || s["max_open"] != float64(0) {
				t.Errorf("destroy did not turn sandboxes off: %v", s)
			}
			if s["per_project"] != float64(4) || s["ttl_hours"] != float64(8) {
				t.Errorf("destroy changed the other caps: %v", s)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_sandbox_settings.s", "id", fakeOrg+"/sandbox-settings"),
					resource.TestCheckResourceAttr("unrent_sandbox_settings.s", "server_ids.#", "1"),
					resource.TestCheckResourceAttr("unrent_sandbox_settings.s", "max_open", "5"),
					resource.TestCheckResourceAttr("unrent_sandbox_settings.s", "max_hours", "72"),
					func(*terraform.State) error {
						if s := settings(); s["max_open"] != float64(5) || len(s["servers"].([]any)) != 1 {
							t.Errorf("fake after create: %v", s)
						}
						return nil
					},
				),
			},
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_sandbox_settings.s", "id", fakeOrg+"/sandbox-settings"),
					resource.TestCheckTypeSetElemAttr("unrent_sandbox_settings.s", "server_ids.*", "agt_bbbbbbbbbbbbbbbb"),
					resource.TestCheckResourceAttr("unrent_sandbox_settings.s", "max_open", "10"),
					func(*terraform.State) error {
						// The PUT sends the servers sorted (the whole list replaces the old one).
						s := settings()
						sv, _ := s["servers"].([]any)
						if len(sv) != 2 || sv[0] != "agt_aaaaaaaaaaaaaaaa" || s["per_project"] != float64(4) || s["ttl_hours"] != float64(8) {
							t.Errorf("fake after update: %v", s)
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_sandbox_settings.s", ImportState: true, ImportStateId: fakeOrg + "/sandbox-settings", ImportStateVerify: true, Config: v2},
			// Changed in the console: a server removed, the cap lowered.
			{
				PreConfig: func() {
					s := settings()
					s["servers"], s["max_open"] = []any{"agt_aaaaaaaaaaaaaaaa"}, 1
				},
				Config: v2,
				Check: func(*terraform.State) error {
					if s := settings(); len(s["servers"].([]any)) != 2 || s["max_open"] != float64(10) {
						t.Errorf("the console change was not corrected: %v", s)
					}
					return nil
				},
			},
		},
	})
}

func TestSandboxesDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	envsFakeSandboxes(f)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `
data "unrent_sandboxes" "all" {}
data "unrent_sandboxes" "shop" { project_id = "prj_shop0001" }
`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.unrent_sandboxes.all", "sandboxes.#", "2"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.all", "sandboxes.1.state", "preparing"),
				resource.TestCheckNoResourceAttr("data.unrent_sandboxes.all", "sandboxes.1.client"),
				resource.TestCheckNoResourceAttr("data.unrent_sandboxes.all", "sandboxes.1.expires_at"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "sandboxes.#", "1"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "sandboxes.0.id", "sbx_00000000000000000002"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "sandboxes.0.environment", "sbx-fix-login-2b7c"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "sandboxes.0.server_id", "agt_aaaaaaaaaaaaaaaa"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "sandboxes.0.client", "Claude Code"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "sandboxes.0.expires_at", "2026-01-01T04:00:00Z"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "sandboxes.0.services.#", "2"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "sandboxes.0.services.0.url", "https://web-sbx-fix-login-2b7c.example.dev"),
				resource.TestCheckNoResourceAttr("data.unrent_sandboxes.shop", "sandboxes.0.services.1.url"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "servers.#", "2"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "servers.0.budget_mb", "8192"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "servers.0.free_mb", "6656"),
				resource.TestCheckNoResourceAttr("data.unrent_sandboxes.shop", "servers.0.problem"),
				resource.TestCheckResourceAttr("data.unrent_sandboxes.shop", "servers.1.problem", "runs production-tier environment live-eu"),
				resource.TestCheckNoResourceAttr("data.unrent_sandboxes.shop", "servers.1.budget_mb"),
				resource.TestCheckNoResourceAttr("data.unrent_sandboxes.shop", "servers.1.name"),
			),
		}},
	})
}
