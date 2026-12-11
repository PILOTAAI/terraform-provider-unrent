package provider

// docs/service-rules.md §9: unrent_service_rules through OpenTofu against the fake API. The fake keeps the Org DO's
// rules (apps/control/src/service-rules/do.ts) that matter here: the PUT takes { mode, intra_service, rules,
// if_generation } and numbers the change; a change that only tightens is service_rules.tighten, issued at once (201);
// one that loosens is policy.service_rules.set, held for approval (202 approval_required); its effect happens when the
// job succeeds; one change waits at a time; if_generation is checked.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// rulesFakeTighter is the fake's copy of the shared comparison (packages/schemas/src/service-rules.mjs tighter).
func srFakeTighter(held, next map[string]any) bool {
	if next["mode"] == "off" {
		return false
	}
	if held["mode"] != "enforce" {
		return true
	}
	if next["mode"] != "enforce" || next["intra_service"] == true && held["intra_service"] != true {
		return false
	}
	hp := map[string]string{}
	for _, r := range held["rules"].([]any) {
		x := r.(map[string]any)
		hp[fmt.Sprint(x["from"], x["to_type"], x["to"], x["protocol"])] = fmt.Sprint(x["ports"])
	}
	for _, r := range next["rules"].([]any) {
		x := r.(map[string]any)
		if hp[fmt.Sprint(x["from"], x["to_type"], x["to"], x["protocol"])] != fmt.Sprint(x["ports"]) {
			return false // the fake compares whole port lists: narrower lists are not used in this test
		}
	}
	return true
}

func srFake(f *fakeAPI) {
	f.coll("srEnv")["production"] = map[string]any{"mode": "off", "intra_service": true, "rules": []any{}, "generation": 0}
	f.handle("getNetworkServiceRules", func(f *fakeAPI, r req) (int, any) {
		e, ok := f.coll("srEnv")[r.P["env"]]
		if !ok {
			return notFound()
		}
		return 200, map[string]any{"env": r.P["env"], "mode": e["mode"], "intra_service": e["intra_service"], "rules": e["rules"], "links": []any{}, "generation": e["generation"],
			"servers":  []any{map[string]any{"agent_id": "agt_srv00000000000000001", "capable": true, "generation": e["generation"], "state": map[string]string{"off": "off", "observe": "observing", "enforce": "enforced"}[e["mode"].(string)]}},
			"findings": []any{}, "unresolved": []any{"service:billing"}, "pending": e["pending"]}
	})
	f.handle("setNetworkServiceRules", func(f *fakeAPI, r req) (int, any) {
		e, ok := f.coll("srEnv")[r.P["env"]]
		if !ok {
			return notFound()
		}
		if p, ok := e["pending"].(map[string]any); ok && (p["state"] == "pending_approval" || p["state"] == "running") {
			return 409, map[string]any{"error": "service_rules_change_pending", "message": "A change of these service rules is already waiting"}
		}
		// docs/config-file.md §8: rules an unrent.toml manages answer 409 managed_by_file unless override_file.
		if file, ok := e["file"].(string); ok && r.Body["override_file"] != true {
			return 409, map[string]any{"error": "managed_by_file", "fields": []string{"service_rules"}, "file": map[string]any{"path": file, "commit": "0123456789abcdef0123"},
				"detail": "set by " + file + " @ 0123456789ab: change the file, or send override_file: true"}
		}
		if g, ok := r.Body["if_generation"]; ok && int(g.(float64)) != e["generation"].(int) {
			return 409, map[string]any{"error": "service_rules_generation_conflict", "message": "The service rules changed after they were read", "generation": e["generation"]}
		}
		next := map[string]any{"mode": r.Body["mode"], "intra_service": r.Body["intra_service"], "rules": r.Body["rules"]}
		if next["rules"] == nil {
			next["rules"] = []any{}
		}
		tight := srFakeTighter(e, next)
		e["generation"] = e["generation"].(int) + 1
		id := f.id("job")
		kind := "policy.service_rules.set"
		if tight {
			kind = "service_rules.tighten"
		}
		f.coll("srJobs")[id] = map[string]any{"polls": 0, "policy": next, "kind": kind}
		log := f.coll("srLog")
		if log["all"] == nil {
			log["all"] = map[string]any{"kinds": []string{}}
		}
		log["all"]["kinds"] = append(log["all"]["kinds"].([]string), kind)
		e["pending"] = map[string]any{"state": map[bool]string{true: "running", false: "pending_approval"}[tight], "kind": kind, "policy": next, "jobs": []any{map[string]any{"job_id": id}}}
		if tight {
			return 201, map[string]any{"state": "running", "kind": kind, "job_id": id, "job_ids": []string{id}}
		}
		return 202, map[string]any{"status": "approval_required", "job_id": id, "kind": kind, "class": "policy", "resource": r.P["env"], "expires_at": "2026-11-30T00:00:00Z",
			"digest": "sha256:" + strings.Repeat("cd", 32), "approve_url": "https://console.unrent.dev/approve/" + id, "approvals": map[string]any{"required": 1},
			"jobs": []map[string]any{{"job_id": id, "kind": kind, "state": "pending_approval"}}}
	})
	f.handle("getJob", func(f *fakeAPI, r req) (int, any) {
		id := r.P["job"]
		j, ok := f.coll("srJobs")[id]
		if !ok {
			return notFound()
		}
		j["polls"] = j["polls"].(int) + 1
		out := map[string]any{"job_id": id, "kind": j["kind"], "class": "policy", "resource": "production", "approve_url": "https://console.unrent.dev/approve/" + id,
			"digest": "sha256:" + strings.Repeat("cd", 32), "expires_at": "2026-11-30T00:00:00Z", "approvals": map[string]any{"required": 1}, "state": "pending_approval", "finished": false}
		if j["polls"] == 1 && j["kind"] == "policy.service_rules.set" {
			return 200, out
		}
		e := f.coll("srEnv")["production"]
		if j["applied"] != true {
			j["applied"] = true
			p := j["policy"].(map[string]any)
			e["mode"], e["intra_service"], e["rules"] = p["mode"], p["intra_service"], p["rules"]
			e["pending"].(map[string]any)["state"] = "succeeded"
		}
		out["state"], out["finished"] = "succeeded", true
		return 200, out
	})
}

func srKinds(f *fakeAPI) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l := f.coll("srLog")["all"]; l != nil {
		return append([]string(nil), l["kinds"].([]string)...)
	}
	return nil
}

func TestServiceRulesLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	srFake(f)
	const res = "unrent_service_rules.production"
	cfg := func(mode string, rules ...string) string {
		return f.providerConfig() + fmt.Sprintf("resource \"unrent_service_rules\" \"production\" {\n  environment = \"production\"\n  mode = %q\n%s}\n", mode, strings.Join(rules, ""))
	}
	rule := func(from, to, toType, proto string, ports ...string) string {
		q, _ := json.Marshal(ports)
		tt := ""
		if toType != "" {
			tt = fmt.Sprintf("    to_type = %q\n", toType)
		}
		return fmt.Sprintf("  rule {\n    from = %q\n    to = %q\n%s    protocol = %q\n    ports = %s\n  }\n", from, to, tt, proto, q)
	}
	api := rule("api", "postgres_main", "database", "tcp", "5432")
	worker := rule("worker", "api", "", "tcp", "8080", "9000-9010")
	kinds := func(want ...string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := srKinds(f); strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("jobs %v, want %v", got, want)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if e, _ := f.get("srEnv", "production"); e["mode"] != "off" {
				t.Errorf("destroy did not turn the rules off: %v", e)
			}
			if k := srKinds(f); k[len(k)-1] != "policy.service_rules.set" {
				t.Errorf("turning the rules off must wait for the approvers' passkeys: %v", k)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: cfg("observe", api, rule("api", "postgres_main", "database", "tcp", "6000")), PlanOnly: true, ExpectError: regexp.MustCompile(`Two rules for one path`)},
			{Config: cfg("observe", rule("api", "web", "", "tcp", "5432-5432")), PlanOnly: true, ExpectError: regexp.MustCompile(`write "5432-5432" as "5432"`)},
			{Config: cfg("observe", rule("api", "web", "", "tcp", "8080", "8081")), PlanOnly: true, ExpectError: regexp.MustCompile(`overlap or touch`)},
			{Config: cfg("observe", rule("api", "api", "", "tcp", "80")), PlanOnly: true, ExpectError: regexp.MustCompile(`intra_service`)},
			{Config: cfg("off"), PlanOnly: true, ExpectError: regexp.MustCompile(`mode`)},
			{
				// off → observe: tighter (everything passes either way), applied without approval.
				Config: cfg("observe", api),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "production"),
					resource.TestCheckResourceAttr(res, "generation", "1"),
					resource.TestCheckResourceAttr(res, "intra_service", "true"),
					resource.TestCheckResourceAttr(res, "status", "observing on 1 of 1 servers"),
					resource.TestCheckResourceAttr(res, "unresolved.0", "service:billing"),
					kinds("service_rules.tighten"),
				),
			},
			{
				// observe → enforce with the same rules: tighter again.
				Config:           cfg("enforce", api),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check:            resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "status", "enforced on 1 of 1 servers"), kinds("service_rules.tighten", "service_rules.tighten")),
			},
			{
				// A new rule under enforce opens a path: the policy kind, waited for through its approval.
				Config: cfg("enforce", api, worker),
				Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "rule.#", "2"), resource.TestCheckResourceAttr(res, "generation", "3"),
					kinds("service_rules.tighten", "service_rules.tighten", "policy.service_rules.set")),
			},
			// The same configuration again: nothing to change (canonical form, sets: no perpetual diff).
			{Config: cfg("enforce", worker, api), PlanOnly: true},
			{
				// A change in the console is drift.
				PreConfig: func() {
					f.mu.Lock()
					e := f.coll("srEnv")["production"]
					e["rules"] = []any{e["rules"].([]any)[0]}
					e["generation"] = 4
					f.mu.Unlock()
				},
				Config: cfg("enforce", api, worker), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg("enforce", api, worker), Check: resource.TestCheckResourceAttr(res, "generation", "5")},
			{ResourceName: res, ImportState: true, ImportStateId: "production", ImportStateVerify: true},
		},
	})
}

// docs/config-file.md §8: rules an unrent.toml manages are refused with what to do; override_file sends them anyway.
func TestServiceRulesManagedByFile(t *testing.T) {
	f := newFakeAPI(t)
	srFake(f)
	f.coll("srEnv")["production"]["file"] = "infra/unrent.toml"
	c := &client.Client{API: f.srv.URL, Org: fakeOrg, Token: "t", HTTP: http.DefaultClient, ApprovalTimeout: time.Minute, JobTimeout: time.Minute, Poll: time.Millisecond}
	r := &serviceRulesResource{base{c: c}}
	_, err := r.change(context.Background(), "production", rulesWant{Mode: "observe", IntraService: true}, nil)
	if err == nil || !strings.Contains(err.Error(), "infra/unrent.toml @ 0123456789ab") || !strings.Contains(err.Error(), "override_file = true") {
		t.Fatalf("file-owned: %v", err)
	}
	if _, err := r.change(context.Background(), "production", rulesWant{Mode: "observe", IntraService: true, Override: true}, nil); err != nil {
		t.Fatalf("override_file: %v", err)
	}
	if got := f.coll("srEnv")["production"]["mode"]; got != "observe" {
		t.Fatalf("mode %v", got)
	}
}
