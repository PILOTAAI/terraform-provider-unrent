package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Helpers shared by the environments group's fake-API tests (crud_environment*_test.go, crud_variables_test.go,
// crud_branch_environments_test.go, crud_sandbox_settings_test.go). Prefixed envs… so they cannot clash.

// envsFakeJobs answers getJob as a finished, succeeded job. The harness's default answer has no `finished`, which
// client.WaitJobs needs (it would poll until job_timeout and fail), so resources that wait for policy jobs need this.
func envsFakeJobs(f *fakeAPI) {
	f.handle("getJob", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"job_id": r.P["job"], "id": r.P["job"], "kind": "policy.refs.set", "state": "succeeded", "finished": true}
	})
}

// envsBodies is every request body the fake received (re-encoded as JSON), in order.
type envsBodies struct {
	f   *fakeAPI
	all []string
}

// envsRecordBodies wraps every handler registered so far so that the body each one receives is recorded.
func envsRecordBodies(f *fakeAPI) *envsBodies {
	b := &envsBodies{f: f}
	for op, h := range f.handlers {
		op, h := op, h
		f.handlers[op] = func(f *fakeAPI, r req) (int, any) {
			if r.Body != nil {
				j, _ := json.Marshal(r.Body)
				b.all = append(b.all, op+" "+string(j))
			}
			return h(f, r)
		}
	}
	return b
}

// containing lists the recorded bodies that contain s.
func (b *envsBodies) containing(s string) []string {
	b.f.mu.Lock()
	defer b.f.mu.Unlock()
	var out []string
	for _, x := range b.all {
		if strings.Contains(x, s) {
			out = append(out, x)
		}
	}
	return out
}

func (b *envsBodies) count() int {
	b.f.mu.Lock()
	defer b.f.mu.Unlock()
	return len(b.all)
}

// envsCalls counts how often the provider called op.
func envsCalls(f *fakeAPI, op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == op {
			n++
		}
	}
	return n
}

// envsOpen decrypts an armored age ciphertext with the test's identity.
func envsOpen(t *testing.T, id *age.X25519Identity, sealed any) string {
	t.Helper()
	s, _ := sealed.(string)
	r, err := age.Decrypt(armor.NewReader(bytes.NewReader([]byte(s))), id)
	if err != nil {
		t.Errorf("cannot open the sealed value %q: %v", s, err)
		return ""
	}
	v, _ := io.ReadAll(r)
	return string(v)
}

// envsStateID reads a resource's id from the state.
func envsStateID(s *terraform.State, name string) string {
	if r, ok := s.RootModule().Resources[name]; ok {
		return r.Primary.ID
	}
	return ""
}

// envsNoSecretInState fails when a value of the resource's state contains secret, or secrets_wo is in the state.
func envsNoSecretInState(name string, secrets ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		r, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not in state", name)
		}
		for k, v := range r.Primary.Attributes {
			if strings.HasPrefix(k, "secrets_wo") && v != "0" {
				return fmt.Errorf("write-only secrets_wo is in the state: %s = %q", k, v)
			}
			for _, sec := range secrets {
				if strings.Contains(v, sec) {
					return fmt.Errorf("the secret's plaintext is in the state at %s", k)
				}
			}
		}
		return nil
	}
}

// ---------------------------------------------------------------- unrent_environment

var envsTierColour = map[string]string{"production": "red", "staging": "amber", "development": "blue"}

// envsEnvironment is an environment as listEnvironments shows it.
func envsEnvironment(name, tier string) map[string]any {
	approvals := 0
	if tier == "production" {
		approvals = 1
	}
	return map[string]any{"name": name, "kind": "custom", "approvals": approvals, "project": "prj_default", "network": "unrent-" + name, "tier": tier,
		"colour": envsTierColour[tier], "description": nil, "cloned_from": nil, "protected": false, "label": nil}
}

func envsTierRank(t any) int {
	return map[any]int{"production": 0, "staging": 1, "development": 2}[t]
}

// envsEnvView is the environment without the fake's bookkeeping, as the API answers it.
func envsEnvView(e map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range e {
		out[k] = v
	}
	return out
}

// envsFakeEnvironments: list (production tier first, as the API sorts), create (from a clone or a template, a tier),
// change (production ⇄ another tier answers 202 with pending_tier and approve_url, the tier unchanged), delete.
func envsFakeEnvironments(f *fakeAPI) {
	f.handle("listEnvironments", func(f *fakeAPI, r req) (int, any) {
		out := []map[string]any{}
		for _, e := range f.coll("environments") {
			out = append(out, envsEnvView(e))
		}
		sort.Slice(out, func(i, j int) bool {
			if a, b := envsTierRank(out[i]["tier"]), envsTierRank(out[j]["tier"]); a != b {
				return a < b
			}
			return out[i]["name"].(string) < out[j]["name"].(string)
		})
		return 200, map[string]any{"environments": out, "max": 20}
	})
	f.handle("createEnvironment", func(f *fakeAPI, r req) (int, any) {
		name, _ := r.Body["name"].(string)
		if _, ok := f.coll("environments")[name]; ok {
			return 409, map[string]any{"error": "an environment with this name exists"}
		}
		tier, _ := r.Body["tier"].(string)
		if tier == "" {
			tier = "development"
		}
		// A production tier waits for an admin's passkey: the environment exists as development until then.
		e := envsEnvironment(name, "development")
		if tier != "production" {
			e = envsEnvironment(name, tier)
		} else {
			e["approvals"] = 1
		}
		if p, ok := r.Body["project"].(string); ok {
			e["project"] = p
		}
		if a, ok := r.Body["approvals"]; ok {
			e["approvals"] = a
		}
		if from, ok := r.Body["from"].(string); ok {
			e["cloned_from"] = from
		}
		if tpl, ok := r.Body["template"].(string); ok {
			e["template"] = tpl // bookkeeping for assertions (the API keeps it in its model)
		}
		merge(e, r.Body, "colour", "description", "label")
		f.coll("environments")[name] = e
		if tier == "production" {
			e["pending_tier"] = map[string]any{"tier": "production", "expires_at": 1893456000000}
			out := envsEnvView(e)
			out["approve_url"] = "https://console.example/" + fakeOrg + "/environments?env=" + name
			return 202, out
		}
		return 201, envsEnvView(e)
	})
	f.handle("updateEnvironment", func(f *fakeAPI, r req) (int, any) {
		e, ok := f.coll("environments")[r.P["env"]]
		if !ok {
			return notFound()
		}
		merge(e, r.Body, "approvals", "project", "colour", "description", "label")
		if t, ok := r.Body["tier"].(string); ok && t != e["tier"] {
			if t == "production" || e["tier"] == "production" {
				e["pending_tier"] = map[string]any{"tier": t, "expires_at": 1893456000000}
				out := envsEnvView(e)
				out["approve_url"] = "https://console.example/" + fakeOrg + "/environments?env=" + r.P["env"]
				return 202, out
			}
			e["tier"] = t
		}
		return 200, envsEnvView(e)
	})
	f.handle("deleteEnvironment", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("environments")[r.P["env"]]; !ok {
			return notFound()
		}
		delete(f.coll("environments"), r.P["env"])
		return 200, map[string]any{"deleted": r.P["env"]}
	})
}

func TestEnvironmentLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	envsFakeEnvironments(f)
	f.set("environments", "production", envsEnvironment("production", "production"))
	cfg := func(body string) string {
		return f.providerConfig() + "resource \"unrent_environment\" \"e\" {\n  name = \"staging\"\n" + body + "\n}\n"
	}
	v1 := cfg(`tier = "staging"
  label = "Stage"`)
	v2 := cfg(`tier = "staging"
  label = "Stage EU"
  approvals = 1
  description = "pre-production checks"`)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("environments", "staging"); ok {
				t.Errorf("destroy left the environment staging in the fake")
			}
			if envsCalls(f, "deleteEnvironment") != 2 { // the replacement (clone_from) and the destroy
				t.Errorf("deleteEnvironment calls: %d, want 2", envsCalls(f, "deleteEnvironment"))
			}
			if _, ok := f.get("environments", "production"); !ok {
				t.Errorf("destroy removed an environment the configuration does not own")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_environment.e", "id", "staging"),
					resource.TestCheckResourceAttr("unrent_environment.e", "tier", "staging"),
					resource.TestCheckResourceAttr("unrent_environment.e", "label", "Stage"),
					resource.TestCheckResourceAttr("unrent_environment.e", "project_id", "prj_default"),
					resource.TestCheckResourceAttr("unrent_environment.e", "approvals", "0"),
					resource.TestCheckResourceAttr("unrent_environment.e", "colour", "amber"),
					resource.TestCheckResourceAttr("unrent_environment.e", "network", "unrent-staging"),
					resource.TestCheckResourceAttr("unrent_environment.e", "protected", "false"),
					resource.TestCheckNoResourceAttr("unrent_environment.e", "description"),
				),
			},
			// In place (same name, no delete): the floor, the label, a description.
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_environment.e", "id", "staging"),
					resource.TestCheckResourceAttr("unrent_environment.e", "approvals", "1"),
					resource.TestCheckResourceAttr("unrent_environment.e", "label", "Stage EU"),
					resource.TestCheckResourceAttr("unrent_environment.e", "description", "pre-production checks"),
					func(*terraform.State) error {
						if n := envsCalls(f, "deleteEnvironment"); n != 0 {
							t.Errorf("the update replaced the environment (%d deletes)", n)
						}
						if e, _ := f.get("environments", "staging"); e["approvals"] != float64(1) || e["label"] != "Stage EU" {
							t.Errorf("fake after update: %v", e)
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_environment.e", ImportState: true, ImportStateId: "staging", ImportStateVerify: true, Config: v2},
			// Changed in the console: the floor and the label drift, the next apply puts them back.
			{
				PreConfig: func() {
					e, _ := f.get("environments", "staging")
					e["approvals"] = 2
					e["label"] = "changed in console"
				},
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_environment.e", "approvals", "1"),
					resource.TestCheckResourceAttr("unrent_environment.e", "label", "Stage EU"),
					func(*terraform.State) error {
						if e, _ := f.get("environments", "staging"); e["approvals"] != float64(1) || e["label"] != "Stage EU" {
							t.Errorf("the console change was not corrected: %v", e)
						}
						return nil
					},
				),
			},
			// clone_from is create-time (RequiresReplace): the environment is deleted and created again as a clone.
			{
				Config: cfg(`tier = "staging"
  label = "Stage EU"
  approvals = 1
  description = "pre-production checks"
  clone_from = "production"`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_environment.e", "clone_from", "production"),
					func(*terraform.State) error {
						if n := envsCalls(f, "deleteEnvironment"); n != 1 {
							t.Errorf("clone_from did not replace the environment (%d deletes)", n)
						}
						if e, _ := f.get("environments", "staging"); e["cloned_from"] != "production" {
							t.Errorf("not created as a clone: %v", e)
						}
						return nil
					},
				),
			},
		},
	})
}

// A tier change to production answers 202 {pending_tier, approve_url}: the apply succeeds with a warning naming the
// approval page; the next refresh reads the tier that still runs, so the next plan asks again until an admin confirms.
// (It used to fail "Provider produced inconsistent result after apply: .tier", the running tier in place of the plan.)
func TestEnvironmentTierPendingApproval(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	envsFakeEnvironments(f)
	cfg := func(name, tier string) string {
		return f.providerConfig() + fmt.Sprintf("resource \"unrent_environment\" \"e\" {\n  name = %q\n  tier = %q\n}\n", name, tier)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg("eu", "staging"), Check: resource.TestCheckResourceAttr("unrent_environment.e", "tier", "staging")},
			// staging → production: the API keeps staging and answers pending_tier.
			{
				Config:             cfg("eu", "production"),
				ExpectNonEmptyPlan: true, // the refresh after apply reads staging: still pending
			},
			{
				PreConfig: func() {
					e, _ := f.get("environments", "eu")
					if e["tier"] != "staging" || e["pending_tier"] == nil {
						t.Errorf("the fake should still run staging with production pending: %v", e)
					}
					if envsCalls(f, "updateEnvironment") != 1 {
						t.Errorf("updateEnvironment calls: %d", envsCalls(f, "updateEnvironment"))
					}
				},
				// Not confirmed yet: the next plan asks for the tier again.
				Config:   cfg("eu", "production"),
				PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{
				PreConfig: func() {
					e, _ := f.get("environments", "eu")
					e["tier"], e["pending_tier"] = "production", nil // an admin confirmed it in the console
				},
				// The next refresh reads production; the apply has nothing left to do.
				Config: cfg("eu", "production"),
				Check:  resource.TestCheckResourceAttr("unrent_environment.e", "tier", "production"),
			},
			// Creating with a production tier: the same 202 at create.
			{
				Config:             cfg("eu", "production") + "resource \"unrent_environment\" \"p\" {\n  name = \"prod-us\"\n  tier = \"production\"\n}\n",
				ExpectNonEmptyPlan: true,
			},
			{
				PreConfig: func() {
					e, ok := f.get("environments", "prod-us")
					if !ok || e["tier"] != "development" || e["pending_tier"] == nil {
						t.Errorf("create with a production tier should exist as development with production pending: %v", e)
					}
				},
				Config:   cfg("eu", "production") + "resource \"unrent_environment\" \"p\" {\n  name = \"prod-us\"\n  tier = \"production\"\n}\n",
				PlanOnly: true, ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestEnvironmentsDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	envsFakeEnvironments(f)
	prod := envsEnvironment("live-eu", "production")
	prod["label"], prod["protected"] = "EU production", true
	f.set("environments", "live-eu", prod)
	stg := envsEnvironment("staging", "staging")
	stg["project"] = "prj_shop0001"
	f.set("environments", "staging", stg)
	f.set("environments", "dev", envsEnvironment("dev", "development"))
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `
data "unrent_environments" "all" {}
data "unrent_environments" "prod" { tier = "production" }
`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.unrent_environments.all", "environments.#", "3"),
				resource.TestCheckResourceAttr("data.unrent_environments.all", "environments.0.name", "live-eu"),
				resource.TestCheckResourceAttr("data.unrent_environments.all", "environments.1.name", "staging"),
				resource.TestCheckResourceAttr("data.unrent_environments.all", "environments.1.project_id", "prj_shop0001"),
				resource.TestCheckNoResourceAttr("data.unrent_environments.all", "environments.1.label"),
				resource.TestCheckResourceAttr("data.unrent_environments.all", "environments.2.name", "dev"),
				resource.TestCheckResourceAttr("data.unrent_environments.all", "environments.2.tier", "development"),
				resource.TestCheckResourceAttr("data.unrent_environments.prod", "environments.#", "1"),
				resource.TestCheckResourceAttr("data.unrent_environments.prod", "environments.0.name", "live-eu"),
				resource.TestCheckResourceAttr("data.unrent_environments.prod", "environments.0.label", "EU production"),
				resource.TestCheckResourceAttr("data.unrent_environments.prod", "environments.0.approvals", "1"),
				resource.TestCheckResourceAttr("data.unrent_environments.prod", "environments.0.protected", "true"),
				resource.TestCheckResourceAttr("data.unrent_environments.prod", "environments.0.network", "unrent-live-eu"),
			),
		}},
	})
}

// The warning the provider adds for a 202 pending_tier answer names the tier and the approval page. (Through OpenTofu
// it is never shown: the inconsistent-result error above replaces it.)
func TestEnvironmentPendingTierWarning(t *testing.T) {
	src := envsEnvironment("eu", "staging")
	src["pending_tier"] = map[string]any{"tier": "production", "expires_at": 1893456000000}
	src["approve_url"] = "https://console.example/" + fakeOrg + "/environments?env=eu"
	b, _ := json.Marshal(src)
	var e environmentAPI
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	var d diag.Diagnostics
	pendingTier(&d, &e)
	if d.WarningsCount() != 1 || d.HasError() || !strings.Contains(d[0].Detail(), "production") || !strings.Contains(d[0].Detail(), "environments?env=eu") {
		t.Fatalf("diagnostics %v", d)
	}
	var none diag.Diagnostics
	pendingTier(&none, &environmentAPI{Name: "eu"})
	if len(none) != 0 {
		t.Fatalf("no pending tier, no warning: %v", none)
	}
}
