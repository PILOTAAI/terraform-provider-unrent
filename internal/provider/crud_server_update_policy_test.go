package provider

// P22 gaps: server-update-policy through OpenTofu against the fake API: create, an empty plan, an update in place
// (back to the organisation's channel, an opt-out), import, drift from the console corrected, the beta channel's
// deferral refused at plan time, and destroy giving the server back to the organisation's preferences. The fake keeps
// the organisation's preferences and answers `effective` as the Org DO computes it (src/server-update-policy-do.ts).

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const serverUpdatePolicyAgent = "agt_srvupd0000000000001"

// serverUpdatePolicyFakeAPI: one server's overrides in "update-policy" under its agent id (null fields follow the
// org), the org's preferences fixed at stable with a 3-day deferral. An unknown server is a 404, as the Org DO's.
func serverUpdatePolicyFakeAPI(f *fakeAPI) {
	org := map[string]any{"channel": "stable", "defer_days": 3}
	f.coll("update-policy")[serverUpdatePolicyAgent] = map[string]any{"channel": nil, "defer_days": nil, "automatic": true}
	view := func(agent string, p map[string]any) map[string]any {
		ch, _ := p["channel"].(string)
		if ch == "" {
			ch = org["channel"].(string)
		}
		var d any = org["defer_days"]
		if p["defer_days"] != nil {
			d = p["defer_days"]
		}
		if ch == "beta" {
			d = 0
		}
		return map[string]any{"agent_id": agent, "policy": p, "org": org, "effective": map[string]any{"channel": ch, "defer_days": d, "automatic": p["automatic"]}}
	}
	f.handle("getServerUpdatePolicy", func(f *fakeAPI, r req) (int, any) {
		p, ok := f.coll("update-policy")[r.P["agent"]]
		if !ok {
			return notFound()
		}
		return 200, view(r.P["agent"], p)
	})
	f.handle("setServerUpdatePolicy", func(f *fakeAPI, r req) (int, any) {
		p, ok := f.coll("update-policy")[r.P["agent"]]
		if !ok {
			return notFound()
		}
		for _, k := range []string{"channel", "defer_days", "automatic"} {
			if v, ok := r.Body[k]; ok {
				p[k] = v
			}
		}
		if p["channel"] == "beta" && p["defer_days"] != nil && p["defer_days"] != float64(0) {
			return 400, map[string]any{"error": "the beta channel takes releases first: it cannot also defer them"}
		}
		return 200, view(r.P["agent"], p)
	})
}

func TestServerUpdatePolicyLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	serverUpdatePolicyFakeAPI(f)
	cfg := func(body string) string {
		return f.providerConfig() + "resource \"unrent_server_update_policy\" \"s\" {\n  server_id = \"" + serverUpdatePolicyAgent + "\"\n" + body + "\n}\n"
	}
	v1 := cfg(`  channel    = "stable"
  defer_days = 7`)
	v2 := cfg(`  automatic = false`)
	policy := func() map[string]any { p, _ := f.get("update-policy", serverUpdatePolicyAgent); return p }
	const r = "unrent_server_update_policy.s"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if p := policy(); p["channel"] != nil || p["defer_days"] != nil || p["automatic"] != true {
				t.Errorf("destroy did not give the server back to the organisation: %v", p)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: cfg(`  channel    = "beta"
  defer_days = 2`), PlanOnly: true, ExpectError: regexp.MustCompile(`beta channel cannot defer`)},
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(r, "id", serverUpdatePolicyAgent),
					resource.TestCheckResourceAttr(r, "channel", "stable"),
					resource.TestCheckResourceAttr(r, "defer_days", "7"),
					resource.TestCheckResourceAttr(r, "automatic", "true"),
					resource.TestCheckResourceAttr(r, "effective_channel", "stable"),
					resource.TestCheckResourceAttr(r, "effective_defer_days", "7"),
					func(*terraform.State) error {
						if p := policy(); p["channel"] != "stable" || p["defer_days"] != float64(7) || p["automatic"] != true {
							t.Errorf("fake after create: %v", p)
						}
						return nil
					},
				),
			},
			{Config: v1, PlanOnly: true},
			// In place: channel and deferral back to the organisation's (null), opted out.
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(r, "id", serverUpdatePolicyAgent),
					resource.TestCheckNoResourceAttr(r, "channel"),
					resource.TestCheckNoResourceAttr(r, "defer_days"),
					resource.TestCheckResourceAttr(r, "automatic", "false"),
					resource.TestCheckResourceAttr(r, "effective_channel", "stable"),
					resource.TestCheckResourceAttr(r, "effective_defer_days", "3"),
					func(*terraform.State) error {
						if p := policy(); p["channel"] != nil || p["defer_days"] != nil || p["automatic"] != false {
							t.Errorf("fake after update: %v", p)
						}
						return nil
					},
				),
			},
			{ResourceName: r, ImportState: true, ImportStateId: serverUpdatePolicyAgent, ImportStateVerify: true, Config: v2},
			// Changed in the console: back to automatic on the beta channel; the next apply restores the configuration.
			{
				PreConfig: func() {
					p := policy()
					p["automatic"], p["channel"] = true, "beta"
				},
				Config: v2,
				Check: func(*terraform.State) error {
					if p := policy(); p["automatic"] != false || p["channel"] != nil {
						t.Errorf("the console change was not corrected: %v", p)
					}
					return nil
				},
			},
		},
	})
}

func TestServerUpdatePolicyUnknownServer(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	serverUpdatePolicyFakeAPI(f)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config:      f.providerConfig() + "resource \"unrent_server_update_policy\" \"s\" {\n  server_id = \"agt_otherorg00000000001\"\n  automatic = false\n}\n",
			ExpectError: regexp.MustCompile(`(?i)not.found`),
		}},
	})
}
