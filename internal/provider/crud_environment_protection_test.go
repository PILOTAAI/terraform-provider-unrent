package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// envsFakeProtection: GET answers {env, protection (null when off), servers}; PUT is a policy job per server, held
// for approver passkeys (202 approval_required with one job per server); {enabled: false} turns protection off.
// The fake keeps the last PUT body per environment in "protection_puts" for assertions.
func envsFakeProtection(f *fakeAPI) {
	envsFakeJobs(f)
	f.handle("getProtection", func(f *fakeAPI, r req) (int, any) {
		p, ok := f.coll("protection")[r.P["env"]]
		var view any
		if ok {
			view = p
		}
		return 200, map[string]any{"env": r.P["env"], "protection": view, "servers": []any{}, "rules_outside": []any{}}
	})
	f.handle("setProtection", func(f *fakeAPI, r req) (int, any) {
		env := r.P["env"]
		f.coll("protection_puts")[env] = r.Body
		if r.Body["enabled"] == false {
			delete(f.coll("protection"), env)
		} else {
			p := map[string]any{"repos": []any{"github:1"}, "max_depth": 2048}
			for k, v := range r.Body {
				p[k] = v
			}
			f.coll("protection")[env] = p
		}
		j1, j2 := f.id("job"), f.id("job")
		return 202, map[string]any{"status": "approval_required", "job_id": j1, "kind": "policy.refs.set", "class": "policy", "resource": env,
			"digest": "sha256:fake", "approve_url": "https://console.example/approve/" + j1, "approvals": map[string]any{"required": 1},
			"jobs": []any{map[string]any{"job_id": j1, "agent_id": "agt_aaaaaaaaaaaaaaaa"}, map[string]any{"job_id": j2, "agent_id": "agt_bbbbbbbbbbbbbbbb"}}}
	})
}

func TestEnvironmentProtectionLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	envsFakeProtection(f)
	v1 := f.providerConfig() + `
resource "unrent_environment_protection" "p" {
  environment        = "production"
  branches           = ["main"]
  images             = "deny"
  wait_timer_minutes = 5
  freeze {
    start_cron = "0 18 * * 5"
    end_cron   = "0 6 * * 1"
  }
}
`
	v2 := f.providerConfig() + `
resource "unrent_environment_protection" "p" {
  environment        = "production"
  branches           = ["main", "release/*"]
  tags               = ["v*"]
  semver             = ">=1.0.0 <2"
  promote_from       = ["staging"]
  images             = "deny"
  checks             = "required"
  wait_timer_minutes = 10
  bypass_approvals   = 1
  freeze {
    start_cron = "0 18 * * 5"
    end_cron   = "0 6 * * 1"
    timezone   = "Europe/Berlin"
  }
}
`
	jobsWaited := 0
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("protection", "production"); ok {
				t.Errorf("destroy did not turn the protection off")
			}
			if b, _ := f.get("protection_puts", "production"); b["enabled"] != false || len(b) != 1 {
				t.Errorf("destroy sent %v, want {enabled: false}", b)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "id", "production"),
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "branches.#", "1"),
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "checks", "none"),
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "prevent_self_approval", "true"),
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "bypass_approvals", "2"),
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "freeze.0.timezone", "UTC"),
					func(*terraform.State) error {
						p, _ := f.get("protection", "production")
						refs, _ := p["refs"].(map[string]any)
						if p["images"] != "deny" || p["wait_timer_min"] != float64(5) || len(refs["branches"].([]any)) != 1 {
							t.Errorf("fake protection after create: %v", p)
						}
						// Both servers' policy jobs were followed to the end (approval, then WaitJobs).
						if jobsWaited = envsCalls(f, "getJob"); jobsWaited < 2 {
							t.Errorf("the provider did not wait for the policy jobs: %d getJob calls", jobsWaited)
						}
						return nil
					},
				),
			},
			// In place: refs, promotions, the checks gate, the timer, break-glass, the freeze's time zone.
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "id", "production"),
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "tags.0", "v*"),
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "semver", ">=1.0.0 <2"),
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "freeze.0.timezone", "Europe/Berlin"),
					func(*terraform.State) error {
						p, _ := f.get("protection", "production")
						fr, _ := p["freeze"].([]any)
						if p["checks"] != "required" || p["bypass_approvals"] != float64(1) || len(fr) != 1 || fr[0].(map[string]any)["tz"] != "Europe/Berlin" {
							t.Errorf("fake protection after update: %v", p)
						}
						if envsCalls(f, "getJob") <= jobsWaited {
							t.Errorf("the update did not wait for its policy jobs")
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_environment_protection.p", ImportState: true, ImportStateId: "production", ImportStateVerify: true, Config: v2},
			// Loosened in the console: images allowed, no timer. The next apply puts the configuration back.
			{
				PreConfig: func() {
					p, _ := f.get("protection", "production")
					p["images"], p["wait_timer_min"] = "allow", 0
				},
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_environment_protection.p", "images", "deny"),
					func(*terraform.State) error {
						if p, _ := f.get("protection", "production"); p["images"] != "deny" || p["wait_timer_min"] != float64(10) {
							t.Errorf("the console change was not corrected: %v", p)
						}
						return nil
					},
				),
			},
			// Turned off in the console: the next plan creates it again.
			{
				PreConfig: func() {
					f.mu.Lock()
					delete(f.coll("protection"), "production")
					f.mu.Unlock()
				},
				Config: v2,
				Check: func(*terraform.State) error {
					if _, ok := f.get("protection", "production"); !ok {
						t.Errorf("protection turned off in the console was not restored")
					}
					return nil
				},
			},
		},
	})
}
