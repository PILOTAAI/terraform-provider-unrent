package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// envsFakeBranchEnvs: a project's rules as a whole. GET answers {project, rules, repos}; PUT replaces them, keeps the
// id of a rule sent with one and gives a new rule an id, and answers {project, rules}. Rules live in "branchenvs" by
// project, as {"rules": [...]}; a project not passed here is 404.
func envsFakeBranchEnvs(f *fakeAPI, projects ...string) {
	f.coll("branch_env_limits")["org"] = map[string]any{"max_open": float64(branchEnvironmentDefaultMaxOpen), "per_project": float64(20)}
	f.handle("getBranchEnvironmentLimit", func(f *fakeAPI, _ req) (int, any) {
		return 200, map[string]any{"limits": f.coll("branch_env_limits")["org"]}
	})
	f.handle("setBranchEnvironmentLimit", func(f *fakeAPI, r req) (int, any) {
		v := r.Body["max_open"]
		f.coll("branch_env_limits")["org"] = map[string]any{"max_open": v, "per_project": float64(20)}
		return 200, map[string]any{"limits": f.coll("branch_env_limits")["org"]}
	})
	for _, p := range projects {
		f.coll("branchenvs")[p] = map[string]any{"rules": []any{}}
	}
	f.handle("getBranchEnvironments", func(f *fakeAPI, r req) (int, any) {
		p, ok := f.coll("branchenvs")[r.P["project"]]
		if !ok {
			return notFound()
		}
		return 200, map[string]any{"project": r.P["project"], "rules": p["rules"], "repos": []any{map[string]any{"id": "github:4242", "full_name": "acme/shop"}}}
	})
	f.handle("setBranchEnvironments", func(f *fakeAPI, r req) (int, any) {
		p, ok := f.coll("branchenvs")[r.P["project"]]
		if !ok {
			return notFound()
		}
		in, _ := r.Body["rules"].([]any)
		out := []any{}
		for _, x := range in {
			rule := map[string]any{}
			for k, v := range x.(map[string]any) {
				rule[k] = v
			}
			if _, ok := rule["id"]; !ok {
				rule["id"] = f.id("ber")
			}
			rule["full_name"] = "acme/shop"
			out = append(out, rule)
		}
		p["rules"] = out
		return 200, map[string]any{"project": r.P["project"], "rules": out}
	})
}

func TestBranchEnvironmentLimitLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	envsFakeBranchEnvs(f)
	cfg := func(n int) string {
		return f.providerConfig() + fmt.Sprintf("resource \"unrent_branch_environment_limit\" \"org\" { max_open = %d }\n", n)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg(7), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_branch_environment_limit.org", "id", "branch-environment-limit"),
				resource.TestCheckResourceAttr("unrent_branch_environment_limit.org", "max_open", "7"),
				resource.TestCheckResourceAttr("unrent_branch_environment_limit.org", "per_project", "20"),
			)},
			{Config: cfg(3), Check: resource.TestCheckResourceAttr("unrent_branch_environment_limit.org", "max_open", "3")},
			{ResourceName: "unrent_branch_environment_limit.org", ImportState: true, ImportStateId: "branch-environment-limit", ImportStateVerify: true, Config: cfg(3)},
			{PreConfig: func() {
				f.mu.Lock()
				f.coll("branch_env_limits")["org"]["max_open"] = float64(99)
				f.mu.Unlock()
			}, Config: cfg(3), Check: resource.TestCheckResourceAttr("unrent_branch_environment_limit.org", "max_open", "3")},
		},
		CheckDestroy: func(*terraform.State) error {
			if got := f.coll("branch_env_limits")["org"]["max_open"]; got != float64(branchEnvironmentDefaultMaxOpen) {
				t.Errorf("destroy left max_open %v", got)
			}
			return nil
		},
	})
}

func envsBranchRule(f *fakeAPI, i int) map[string]any {
	p, _ := f.get("branchenvs", "prj_shop0001")
	rules, _ := p["rules"].([]any)
	if i >= len(rules) {
		return nil
	}
	return rules[i].(map[string]any)
}

func TestBranchEnvironmentsLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	envsFakeBranchEnvs(f, "prj_shop0001")
	rule := func(ttl string) string {
		return `
  rule {
    repo          = "github:4242"
    include       = ["feature/*", "fix/*"]
    exclude       = ["feature/wip-*"]
    from          = "staging"
    server_id     = "agt_aaaaaaaaaaaaaaaa"
    ttl_hours     = ` + ttl + `
    allow_secrets = ["STRIPE_TEST_KEY"]
  }`
	}
	cfg := func(rules string) string {
		return f.providerConfig() + "resource \"unrent_branch_environments\" \"b\" {\n  project_id = \"prj_shop0001\"" + rules + "\n}\n"
	}
	v1 := cfg(rule("72"))
	v2 := cfg(rule("24") + `
  rule {
    repo      = "github:4242"
    include   = ["release/*"]
    from      = "etp_00000000000000000042"
    server_id = "agt_bbbbbbbbbbbbbbbb"
    max_open  = 2
  }`)
	var ruleID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if r := envsBranchRule(f, 0); r != nil {
				t.Errorf("destroy left rules: %v", r)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_branch_environments.b", "id", "prj_shop0001"),
					resource.TestCheckResourceAttr("unrent_branch_environments.b", "rule.#", "1"),
					resource.TestMatchResourceAttr("unrent_branch_environments.b", "rule.0.id", regexpMust(`^ber_`)),
					resource.TestCheckResourceAttr("unrent_branch_environments.b", "rule.0.reset_on_push", "true"),
					resource.TestCheckResourceAttr("unrent_branch_environments.b", "rule.0.max_open", "5"),
					func(s *terraform.State) error {
						ruleID = s.RootModule().Resources["unrent_branch_environments.b"].Primary.Attributes["rule.0.id"]
						if r := envsBranchRule(f, 0); r["ttl_hours"] != float64(72) || r["server"] != "agt_aaaaaaaaaaaaaaaa" {
							t.Errorf("fake rule after create: %v", r)
						}
						return nil
					},
				),
			},
			// In place: the rule keeps its id (and its open environments) with a new time to live.
			{
				Config: cfg(rule("24")),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_branch_environments.b", "id", "prj_shop0001"),
					resource.TestCheckResourceAttr("unrent_branch_environments.b", "rule.0.ttl_hours", "24"),
					func(s *terraform.State) error {
						if a := s.RootModule().Resources["unrent_branch_environments.b"].Primary.Attributes; a["rule.0.id"] != ruleID {
							t.Errorf("the rule lost its id: %q, was %q", a["rule.0.id"], ruleID)
						}
						if r := envsBranchRule(f, 0); r["id"] != ruleID || r["ttl_hours"] != float64(24) {
							t.Errorf("fake rule after update: %v", r)
						}
						return nil
					},
				),
			},
			// A second rule added in one apply: its id is known only after apply (it used to be planned as null, the
			// first rule's missing prior element, and the apply failed "inconsistent result after apply").
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_branch_environments.b", "rule.#", "2"),
					resource.TestCheckNoResourceAttr("unrent_branch_environments.b", "rule.1.exclude.#"),
					func(s *terraform.State) error {
						a := s.RootModule().Resources["unrent_branch_environments.b"].Primary.Attributes
						if a["rule.0.id"] != ruleID || a["rule.1.id"] == "" || a["rule.1.id"] == ruleID {
							t.Errorf("rule ids: %q %q (first was %q)", a["rule.0.id"], a["rule.1.id"], ruleID)
						}
						if r := envsBranchRule(f, 1); r["from"] != "etp_00000000000000000042" || r["max_open"] != float64(2) {
							t.Errorf("fake second rule: %v", r)
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_branch_environments.b", ImportState: true, ImportStateId: "prj_shop0001", ImportStateVerify: true, Config: v2},
			// Changed in the console: the cap of the second rule and the first rule's source.
			{
				PreConfig: func() {
					f.mu.Lock()
					envsBranchRuleUnlocked(f, 0)["from"] = "production"
					envsBranchRuleUnlocked(f, 1)["max_open"] = 20
					f.mu.Unlock()
				},
				Config: v2,
				Check: func(*terraform.State) error {
					if a, b := envsBranchRule(f, 0), envsBranchRule(f, 1); a["from"] != "staging" || b["max_open"] != float64(2) {
						t.Errorf("the console change was not corrected: %v %v", a, b)
					}
					return nil
				},
			},
		},
	})
}

func envsBranchRuleUnlocked(f *fakeAPI, i int) map[string]any {
	return f.coll("branchenvs")["prj_shop0001"]["rules"].([]any)[i].(map[string]any)
}
