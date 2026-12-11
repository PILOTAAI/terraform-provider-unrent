package provider

// P22 D (docs/terraform-v2.md §3.D): the compliance resources through a real OpenTofu or Terraform run against the
// fake API: create, an empty plan, an in-place update, import, drift from the console, destroy. The exception is only
// requested: the fake approves it as an approver's passkey would, in the console; one the fake never approves stays
// requested, the apply warns and the next plan waits again. The residency policy's jobs are held for approval (202)
// and followed until done.

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// ---------------------------------------------------------------- the program

// complianceFakeSettings: the program (started, started_at, frameworks) in collection "compliance"/"program".
func complianceFakeSettings(f *fakeAPI) {
	view := func() map[string]any {
		p := f.coll("compliance")["program"]
		started := p != nil
		out := map[string]any{"started": started, "started_at": nil, "started_by": nil, "frameworks": []any{}, "available": []any{}}
		if started {
			out["started_at"], out["started_by"], out["frameworks"] = p["started_at"], "usr_fake000000000000001", p["frameworks"]
		}
		return map[string]any{"settings": out}
	}
	f.handle("getComplianceSettings", func(f *fakeAPI, r req) (int, any) { return 200, view() })
	f.handle("startComplianceProgram", func(f *fakeAPI, r req) (int, any) {
		if f.coll("compliance")["program"] != nil {
			return 409, map[string]any{"error": "program_started"}
		}
		f.coll("compliance")["program"] = map[string]any{"started_at": float64(1700000000000), "frameworks": r.Body["frameworks"]}
		return 201, view()
	})
	f.handle("setComplianceSettings", func(f *fakeAPI, r req) (int, any) {
		p := f.coll("compliance")["program"]
		if p == nil {
			return 409, map[string]any{"error": "program_not_started"}
		}
		p["frameworks"] = r.Body["frameworks"]
		return 200, view()
	})
}

func complianceFrameworks(f *fakeAPI) string {
	p, _ := f.get("compliance", "program")
	if p == nil {
		return ""
	}
	var out []string
	for _, x := range p["frameworks"].([]any) {
		out = append(out, x.(string))
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func TestComplianceSettingsLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	complianceFakeSettings(f)
	const res = "unrent_compliance_settings.this"
	cfg := func(fws string) string {
		return f.providerConfig() + "resource \"unrent_compliance_settings\" \"this\" {\n  frameworks = [" + fws + "]\n}\n"
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			// The program cannot be stopped: the frameworks stay.
			if got := complianceFrameworks(f); got != "iso27001-2022,tsc-2017" {
				t.Errorf("destroy changed the program: %q", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(`"tsc-2017"`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "frameworks.#", "1"),
					resource.TestCheckResourceAttr(res, "started_by", "usr_fake000000000000001"),
					func(*terraform.State) error {
						if n := svcCalls(f, "startComplianceProgram"); n != 1 {
							t.Errorf("startComplianceProgram calls: %d", n)
						}
						return nil
					},
				),
			},
			{Config: cfg(`"tsc-2017"`), PlanOnly: true},
			// In place: the program is started, so only its frameworks change.
			{
				Config: cfg(`"tsc-2017", "iso27001-2022"`),
				Check: func(*terraform.State) error {
					if got := complianceFrameworks(f); got != "iso27001-2022,tsc-2017" {
						t.Errorf("frameworks: %q", got)
					}
					if n := svcCalls(f, "startComplianceProgram"); n != 1 {
						t.Errorf("the program was started again: %d", n)
					}
					return nil
				},
			},
			{ResourceName: res, ImportState: true, ImportStateId: "compliance-settings", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"id"}, Config: cfg(`"tsc-2017", "iso27001-2022"`)},
			// Drift from the console: a framework dropped; apply puts it back.
			{
				PreConfig: func() { f.mu.Lock(); f.coll("compliance")["program"]["frameworks"] = []any{"tsc-2017"}; f.mu.Unlock() },
				Config:    cfg(`"tsc-2017", "iso27001-2022"`),
				Check: func(*terraform.State) error {
					if got := complianceFrameworks(f); got != "iso27001-2022,tsc-2017" {
						t.Errorf("drift not corrected: %q", got)
					}
					return nil
				},
			},
			{Config: cfg(`"soc2"`), ExpectError: regexp.MustCompile(`value must be one of`)},
			{Config: cfg(``), ExpectError: regexp.MustCompile(`at least 1`)},
			{Config: cfg(`"tsc-2017", "iso27001-2022"`)},
		},
	})
}

// ---------------------------------------------------------------- one control

// complianceFakeControls: RSK-03 with two thresholds (max_days 1–90, default 90; review_days 1–30, default 30).
func complianceFakeControls(f *fakeAPI) {
	defaults := map[string]float64{"max_days": 90, "review_days": 30}
	bounds := map[string][2]float64{"max_days": {1, 90}, "review_days": {1, 30}}
	f.set("compliance_controls", "RSK-03", map[string]any{"owner": nil, "excluded": false, "reason": nil, "thresholds": map[string]any{}})
	view := func(id string) (int, any) {
		c, ok := f.coll("compliance_controls")[id]
		if !ok {
			return notFound()
		}
		th := map[string]any{}
		set := c["thresholds"].(map[string]any)
		for k, d := range defaults {
			v := d
			if x, ok := set[k]; ok {
				v = x.(float64)
			}
			th[k] = map[string]any{"value": v, "default": d, "min": bounds[k][0], "max": bounds[k][1], "unit": "days"}
		}
		return 200, map[string]any{"control": map[string]any{"id": id, "family": "RSK", "title": "Risk exceptions", "status": "pass", "owner": c["owner"], "excluded": c["excluded"], "exclusion_reason": c["reason"], "thresholds": th}}
	}
	f.handle("getComplianceControl", func(f *fakeAPI, r req) (int, any) { return view(r.P["compliancecontrol"]) })
	f.handle("setComplianceControl", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("compliance_controls")[r.P["compliancecontrol"]]
		if !ok {
			return notFound()
		}
		if th, ok := r.Body["thresholds"].(map[string]any); ok {
			for k, v := range th {
				b, known := bounds[k]
				if !known {
					return 400, map[string]any{"error": "thresholds." + k + ": RSK-03 has no such threshold"}
				}
				if v == nil {
					delete(c["thresholds"].(map[string]any), k)
					continue
				}
				if n := v.(float64); n < b[0] || n > b[1] {
					return 400, map[string]any{"error": fmt.Sprintf("thresholds.%s: an integer from %v to %v (days)", k, b[0], b[1])}
				}
				c["thresholds"].(map[string]any)[k] = v
			}
		}
		if v, ok := r.Body["owner"]; ok {
			c["owner"] = v
		}
		if v, ok := r.Body["excluded"].(bool); ok {
			c["excluded"] = v
			c["reason"] = nil
			if v {
				c["reason"] = r.Body["reason"]
			}
		}
		return view(r.P["compliancecontrol"])
	})
}

func TestComplianceControlLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	complianceFakeControls(f)
	const res = "unrent_compliance_control.rsk"
	cfg := func(body string) string {
		return f.providerConfig() + "resource \"unrent_compliance_control\" \"rsk\" {\n  control = \"RSK-03\"\n" + body + "}\n"
	}
	v1 := cfg("  owner = \"usr_fake000000000000001\"\n  thresholds = { max_days = 30 }\n")
	v2 := cfg("  excluded = true\n  exclusion_reason = \"handled by the parent company's programme\"\n  thresholds = { max_days = 30, review_days = 7 }\n")
	ctl := func() map[string]any { c, _ := f.get("compliance_controls", "RSK-03"); return c }
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			c := ctl()
			if c["owner"] != nil || c["excluded"] != false || len(c["thresholds"].(map[string]any)) != 0 {
				t.Errorf("destroy left %v", c)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "RSK-03"),
					resource.TestCheckResourceAttr(res, "title", "Risk exceptions"),
					resource.TestCheckResourceAttr(res, "owner", "usr_fake000000000000001"),
					resource.TestCheckResourceAttr(res, "excluded", "false"),
					resource.TestCheckResourceAttr(res, "thresholds.max_days", "30"),
					resource.TestCheckNoResourceAttr(res, "thresholds.review_days"),
				),
			},
			{Config: v1, PlanOnly: true},
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr(res, "owner"),
					resource.TestCheckResourceAttr(res, "excluded", "true"),
					resource.TestCheckResourceAttr(res, "thresholds.review_days", "7"),
					func(*terraform.State) error {
						if c := ctl(); c["owner"] != nil || c["reason"] != "handled by the parent company's programme" {
							t.Errorf("after update: %v", c)
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateId: "RSK-03", ImportStateVerify: true, Config: v2},
			// Drift from the console: an owner set and a threshold changed; apply puts the configuration back.
			{
				PreConfig: func() {
					f.mu.Lock()
					c := f.coll("compliance_controls")["RSK-03"]
					c["owner"] = "usr_console00000000001"
					c["thresholds"].(map[string]any)["review_days"] = float64(20)
					f.mu.Unlock()
				},
				Config: v2,
				Check: func(*terraform.State) error {
					c := ctl()
					if c["owner"] != nil || c["thresholds"].(map[string]any)["review_days"] != float64(7) {
						t.Errorf("drift not corrected: %v", c)
					}
					return nil
				},
			},
			// Back to v1: review_days (no longer named) returns to its default.
			{
				Config: v1,
				Check: func(*terraform.State) error {
					if _, set := ctl()["thresholds"].(map[string]any)["review_days"]; set {
						t.Errorf("review_days still set: %v", ctl())
					}
					return nil
				},
			},
			{Config: cfg("  excluded = true\n"), ExpectError: regexp.MustCompile(`needs exclusion_reason`)},
			{Config: cfg("  exclusion_reason = \"why it would be excluded\"\n"), ExpectError: regexp.MustCompile(`only for excluded`)},
			{Config: cfg("  thresholds = { max_days = 400 }\n"), ExpectError: regexp.MustCompile(`an integer from 1\s+to 90`)},
			{Config: f.providerConfig() + "resource \"unrent_compliance_control\" \"rsk\" {\n  control = \"rsk-3\"\n}\n", ExpectError: regexp.MustCompile(`control id`)},
			{Config: v1},
		},
	})
}

// ---------------------------------------------------------------- exceptions

// complianceFakeExceptions: requested exceptions; one whose reason contains "approve" becomes active on its second
// read (an approver's passkey in the console, not anything the provider sends).
func complianceFakeExceptions(f *fakeAPI) {
	view := func(e map[string]any) map[string]any { return map[string]any{"exception": e} }
	f.handle("requestComplianceException", func(f *fakeAPI, r req) (int, any) {
		at, err := time.Parse(time.RFC3339, fmt.Sprint(r.Body["expires_at"]))
		if err != nil || !at.After(time.Now()) || at.After(time.Now().Add(90*24*time.Hour)) {
			return 400, map[string]any{"error": "expires_at: a time within 90 days"}
		}
		id := fmt.Sprintf("cex_%020d", len(f.coll("compliance_exceptions"))+1)
		e := map[string]any{"id": id, "control": r.Body["control"], "test": r.Body["test"], "subject": r.Body["subject"], "env": r.Body["env"], "reason": r.Body["reason"], "compensating": r.Body["compensating"],
			"expires_at": at.UnixMilli(), "state": "requested", "requested_by": "usr_fake000000000000001", "requested_at": time.Now().UnixMilli(), "approved_by": nil, "approved_at": nil,
			"approve_url": "https://console.unrent.test/" + fakeOrg + "/compliance/controls/" + fmt.Sprint(r.Body["control"]), "reads": 0}
		f.coll("compliance_exceptions")[id] = e
		out := map[string]any{}
		for k, v := range e {
			if k != "reads" {
				out[k] = v
			}
		}
		return 201, view(out)
	})
	f.handle("getComplianceException", func(f *fakeAPI, r req) (int, any) {
		e, ok := f.coll("compliance_exceptions")[r.P["complianceexception"]]
		if !ok {
			return notFound()
		}
		e["reads"] = e["reads"].(int) + 1
		if e["state"] == "requested" && strings.Contains(fmt.Sprint(e["reason"]), "approve") && e["reads"].(int) >= 1 {
			e["state"], e["approved_by"], e["approved_at"] = "active", "usr_approver0000000001", time.Now().UnixMilli()
		}
		out := map[string]any{}
		for k, v := range e {
			if k != "reads" {
				out[k] = v
			}
		}
		return 200, view(out)
	})
	f.handle("revokeComplianceException", func(f *fakeAPI, r req) (int, any) {
		e, ok := f.coll("compliance_exceptions")[r.P["complianceexception"]]
		if !ok {
			return notFound()
		}
		if e["state"] != "requested" && e["state"] != "active" {
			return 409, map[string]any{"error": "the exception is " + fmt.Sprint(e["state"])}
		}
		e["state"] = "revoked"
		return 200, view(map[string]any{"id": e["id"], "control": e["control"], "reason": e["reason"], "compensating": e["compensating"], "expires_at": e["expires_at"], "state": "revoked", "requested_by": e["requested_by"], "approve_url": e["approve_url"]})
	})
}

func complianceExceptionStates(f *fakeAPI) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for id, e := range f.coll("compliance_exceptions") {
		out = append(out, id[len(id)-2:]+"="+fmt.Sprint(e["state"]))
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func TestComplianceExceptionLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	complianceFakeExceptions(f)
	const res = "unrent_compliance_exception.redis"
	in30 := time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second)
	cfg := func(reason string, at time.Time) string {
		return f.providerConfig() + fmt.Sprintf(`resource "unrent_compliance_exception" "redis" {
  control      = "CHG-04"
  test         = "t.chg.no_unmanaged"
  environment  = "production"
  reason       = %q
  compensating = "bound to the private network; reviewed weekly"
  expires_at   = %q
}
`, reason, at.Format(time.RFC3339))
	}
	v1 := cfg("legacy redis until the migration (approve)", in30)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			// 01 revoked in the console, 02 replaced before a refused request, 03 destroyed.
			if got := complianceExceptionStates(f); got != "01=revoked,02=revoked,03=revoked" {
				t.Errorf("after destroy: %s", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Requested, then approved in the console while the provider waits.
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "cex_00000000000000000001"),
					resource.TestCheckResourceAttr(res, "state", "active"),
					resource.TestCheckResourceAttr(res, "approved_by", "usr_approver0000000001"),
					resource.TestCheckResourceAttr(res, "approve_url", "https://console.unrent.test/"+fakeOrg+"/compliance/controls/CHG-04"),
					resource.TestCheckResourceAttr(res, "expires_at", in30.Format(time.RFC3339)),
					func(*terraform.State) error {
						if n := svcCalls(f, "requestComplianceException"); n != 1 {
							t.Errorf("requests: %d", n)
						}
						return nil
					},
				),
			},
			{Config: v1, PlanOnly: true},
			{ResourceName: res, ImportState: true, ImportStateId: "cex_00000000000000000001", ImportStateVerify: true, Config: v1},
			// Revoked in the console: it covers nothing, so the plan asks for a new request (approved again).
			{
				PreConfig: func() {
					f.mu.Lock()
					f.coll("compliance_exceptions")["cex_00000000000000000001"]["state"] = "revoked"
					f.mu.Unlock()
				},
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "cex_00000000000000000002"),
					resource.TestCheckResourceAttr(res, "state", "active"),
				),
			},
			{Config: cfg("forever and ever (approve)", time.Now().Add(400*24*time.Hour)), ExpectError: regexp.MustCompile(`within 90 days`)},
			{Config: cfg("short", in30), ExpectError: regexp.MustCompile(`length must be between 10 and 500`)},
			{Config: v1},
		},
	})
}

// An exception nobody approves: the apply warns and keeps it requested; the next plan waits again, never approves it.
func TestComplianceExceptionNotApproved(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	complianceFakeExceptions(f)
	cfg := f.providerConfig() + fmt.Sprintf(`resource "unrent_compliance_exception" "x" {
  control      = "CHG-04"
  reason       = "waiting for someone who is away"
  compensating = "bound to the private network; reviewed weekly"
  expires_at   = %q
}
`, time.Now().Add(10*24*time.Hour).UTC().Format(time.RFC3339))
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config:             cfg,
				ExpectNonEmptyPlan: true,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_compliance_exception.x", "state", "requested"),
					func(*terraform.State) error {
						for _, c := range f.calls {
							if strings.Contains(c, "pprove") {
								t.Errorf("the provider called %s", c)
							}
						}
						return nil
					},
				),
			},
			{Config: cfg, PlanOnly: true, ExpectNonEmptyPlan: true},
		},
	})
}

// ---------------------------------------------------------------- change and code gates

func complianceFakeGates(f *fakeAPI) {
	envOK := func(env string) bool { return env != "nowhere" }
	changeView := func(env string) (int, any) {
		c, ok := f.coll("compliance_change")[env]
		if !ok {
			return 200, map[string]any{"gate": map[string]any{"env": env, "change_control": "off", "source": "default"}}
		}
		return 200, map[string]any{"gate": map[string]any{"env": env, "change_control": c["change_control"], "source": "set"}}
	}
	codeDefault := map[string]any{"secret_scanning": "off", "dependency_scanning": "off", "dependency_min_severity": "critical", "static_analysis": "off", "opengrep": false}
	codeView := func(env string) (int, any) {
		g := map[string]any{"env": env, "source": "default"}
		for k, v := range codeDefault {
			g[k] = v
		}
		if c, ok := f.coll("compliance_code")[env]; ok {
			for k, v := range c {
				g[k] = v
			}
			g["source"] = "set"
		}
		return 200, map[string]any{"gate": g}
	}
	f.handle("getComplianceChangeGate", func(f *fakeAPI, r req) (int, any) {
		if !envOK(r.P["env"]) {
			return notFound()
		}
		return changeView(r.P["env"])
	})
	f.handle("setComplianceChangeGate", func(f *fakeAPI, r req) (int, any) {
		f.coll("compliance_change")[r.P["env"]] = map[string]any{"change_control": r.Body["change_control"]}
		return changeView(r.P["env"])
	})
	f.handle("resetComplianceChangeGate", func(f *fakeAPI, r req) (int, any) {
		delete(f.coll("compliance_change"), r.P["env"])
		return changeView(r.P["env"])
	})
	f.handle("getComplianceCodeGate", func(f *fakeAPI, r req) (int, any) {
		if !envOK(r.P["env"]) {
			return notFound()
		}
		return codeView(r.P["env"])
	})
	f.handle("setComplianceCodeGate", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("compliance_code")[r.P["env"]]
		if !ok {
			c = map[string]any{}
			f.coll("compliance_code")[r.P["env"]] = c
		}
		for k, v := range r.Body {
			if _, known := codeDefault[k]; !known {
				return 400, map[string]any{"error": k + ": not a policy field"}
			}
			c[k] = v
		}
		return codeView(r.P["env"])
	})
	f.handle("resetComplianceCodeGate", func(f *fakeAPI, r req) (int, any) {
		delete(f.coll("compliance_code"), r.P["env"])
		return codeView(r.P["env"])
	})
}

func TestComplianceGatesLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	complianceFakeGates(f)
	cfg := func(change, code string) string {
		return f.providerConfig() + `resource "unrent_compliance_change_gate" "prod" {
  environment    = "production"
  change_control = "` + change + `"
}
resource "unrent_compliance_code_gate" "prod" {
  environment = "production"
` + code + `}
`
	}
	v1 := cfg("reviewed", "  secret_scanning = \"block\"\n")
	v2 := cfg("off", "  secret_scanning = \"block\"\n  dependency_scanning = \"block\"\n  dependency_min_severity = \"high\"\n  opengrep = true\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if f.count("compliance_change") != 0 || f.count("compliance_code") != 0 {
				t.Errorf("destroy did not put the defaults back: %v %v", f.objects["compliance_change"], f.objects["compliance_code"])
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_compliance_change_gate.prod", "change_control", "reviewed"),
					resource.TestCheckResourceAttr("unrent_compliance_code_gate.prod", "secret_scanning", "block"),
					// Left out: the environment's value, read back.
					resource.TestCheckResourceAttr("unrent_compliance_code_gate.prod", "dependency_scanning", "off"),
					resource.TestCheckResourceAttr("unrent_compliance_code_gate.prod", "opengrep", "false"),
					func(*terraform.State) error {
						c, _ := f.get("compliance_code", "production")
						if len(c) != 1 {
							t.Errorf("only the configured field is sent: %v", c)
						}
						return nil
					},
				),
			},
			{Config: v1, PlanOnly: true},
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_compliance_change_gate.prod", "change_control", "off"),
					resource.TestCheckResourceAttr("unrent_compliance_code_gate.prod", "dependency_min_severity", "high"),
					resource.TestCheckResourceAttr("unrent_compliance_code_gate.prod", "opengrep", "true"),
				),
			},
			{ResourceName: "unrent_compliance_change_gate.prod", ImportState: true, ImportStateId: "production", ImportStateVerify: true, Config: v2},
			{ResourceName: "unrent_compliance_code_gate.prod", ImportState: true, ImportStateId: "production", ImportStateVerify: true, Config: v2},
			// Drift from the console: the review gate on, secrets only reported; apply puts the configuration back.
			{
				PreConfig: func() {
					f.mu.Lock()
					f.coll("compliance_change")["production"]["change_control"] = "reviewed"
					f.coll("compliance_code")["production"]["secret_scanning"] = "report"
					f.mu.Unlock()
				},
				Config: v2,
				Check: func(*terraform.State) error {
					ch, _ := f.get("compliance_change", "production")
					co, _ := f.get("compliance_code", "production")
					if ch["change_control"] != "off" || co["secret_scanning"] != "block" {
						t.Errorf("drift not corrected: %v %v", ch, co)
					}
					return nil
				},
			},
			{Config: cfg("maybe", ""), ExpectError: regexp.MustCompile(`value must be one of`)},
			{Config: cfg("off", "  static_analysis = \"warn\"\n"), ExpectError: regexp.MustCompile(`value must be one of`)},
			{Config: v2},
		},
	})
}

// ---------------------------------------------------------------- residency

// complianceFakeResidency: the desired policy, and each of two servers' held one; a PUT holds one policy job per
// server that does not hold it yet (202), whose success makes the server hold it.
func complianceFakeResidency(f *fakeAPI) {
	svcFakeJobs(f)
	servers := []string{"agt_fake00000000000001", "agt_fake00000000000002"}
	norm := func(p map[string]any) string { b, _ := json.Marshal(p); return string(b) }
	view := func() map[string]any {
		d := f.coll("compliance_residency")["desired"]
		zones, ex := any(nil), any([]any{})
		if d != nil && len(d["zones"].([]any)) > 0 {
			zones, ex = d["zones"], d["exceptions"]
		}
		var ss []any
		for _, s := range servers {
			h := f.coll("compliance_residency")[s]
			ss = append(ss, map[string]any{"agent_id": s, "name": s, "holds": d == nil || (h != nil && norm(h) == norm(d)), "job": nil})
		}
		return map[string]any{"residency": map[string]any{"zones": zones, "exceptions": ex, "set_by": nil, "set_at": nil, "zones_available": complianceResidencyZones, "default_zones": nil, "servers": ss}}
	}
	f.handle("getComplianceResidency", func(f *fakeAPI, r req) (int, any) { return 200, view() })
	f.handle("setComplianceResidency", func(f *fakeAPI, r req) (int, any) {
		ex, _ := r.Body["exceptions"].([]any)
		if ex == nil {
			ex = []any{}
		}
		d := map[string]any{"zones": r.Body["zones"], "exceptions": ex}
		f.coll("compliance_residency")["desired"] = d
		var jobs []any
		for _, s := range servers {
			if h := f.coll("compliance_residency")[s]; h != nil && norm(h) == norm(d) {
				continue
			}
			s := s
			j := svcJob(f, "policy.residency.set", 0, func(f *fakeAPI) { f.coll("compliance_residency")[s] = d })
			jobs = append(jobs, map[string]any{"job_id": j, "agent_id": s, "state": "pending_approval"})
		}
		if len(jobs) == 0 {
			return 200, view()
		}
		ap := svcApproval(jobs[0].(map[string]any)["job_id"].(string), "policy.residency.set", "policy/residency")
		ap["class"] = "policy"
		ap["jobs"] = jobs
		return 202, ap
	})
}

func complianceDesiredZones(f *fakeAPI) string {
	d, _ := f.get("compliance_residency", "desired")
	if d == nil {
		return "<unset>"
	}
	var out []string
	for _, z := range d["zones"].([]any) {
		out = append(out, z.(string))
	}
	return strings.Join(out, ",")
}

func TestComplianceResidencyLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	complianceFakeResidency(f)
	const res = "unrent_compliance_residency.this"
	cfg := func(body string) string {
		return f.providerConfig() + "resource \"unrent_compliance_residency\" \"this\" {\n" + body + "}\n"
	}
	v1 := cfg("  zones = [\"eu\"]\n")
	v2 := cfg("  zones = [\"eu\", \"ch\"]\n  exceptions = [{\n    host = \"vault.acme.test\"\n    zone = \"ch\"\n    note = \"our rack\"\n  }]\n")
	jobs := func() int { return len(svcJobsOfKind(f, "policy.residency.set")) }
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if z := complianceDesiredZones(f); z != "" {
				t.Errorf("destroy left the policy: %q", z)
			}
			// The drift step changed only what the control plane wants: the servers already held the configured policy.
			if n := jobs(); n != 6 {
				t.Errorf("policy jobs: %d, want 6 (2 servers × create, update, destroy)", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "zones.#", "1"),
					resource.TestCheckResourceAttr(res, "exceptions.#", "0"),
					func(*terraform.State) error {
						if n := jobs(); n != 2 {
							t.Errorf("one held policy job per server: %d", n)
						}
						return nil
					},
				),
			},
			{Config: v1, PlanOnly: true},
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "zones.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(res, "exceptions.*", map[string]string{"host": "vault.acme.test", "zone": "ch", "note": "our rack"}),
				),
			},
			{ResourceName: res, ImportState: true, ImportStateId: "compliance-residency", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"id"}, Config: v2},
			// Drift from the console: the policy narrowed to eu; apply asks the servers for the configured one again.
			{
				PreConfig: func() {
					f.set("compliance_residency", "desired", map[string]any{"zones": []any{"eu"}, "exceptions": []any{}})
				},
				Config: v2,
				Check: func(*terraform.State) error {
					if z := complianceDesiredZones(f); z != "ch,eu" && z != "eu,ch" {
						t.Errorf("drift not corrected: %q", z)
					}
					return nil
				},
			},
			{Config: cfg("  zones = [\"mars\"]\n"), ExpectError: regexp.MustCompile(`value must be one of`)},
			{Config: cfg("  zones = [\"eu\"]\n  exceptions = [{\n    host = \"vault.acme.test\"\n    zone = \"us\"\n  }]\n"), ExpectError: regexp.MustCompile(`zone us is not in zones`)},
			{Config: v2},
		},
	})
}

// The provider's enums are the API's (a framework or zone added there is added here).
func TestComplianceEnumsMatchTheAPI(t *testing.T) {
	b, err := os.ReadFile("../../../apps/control/openapi/v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			RequestBody struct {
				Content map[string]struct {
					Schema struct {
						Properties map[string]struct {
							Items struct {
								Enum []string `json:"enum"`
							} `json:"items"`
						} `json:"properties"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"requestBody"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	enum := func(path, method, prop string) []string {
		return doc.Paths[path][method].RequestBody.Content["application/json"].Schema.Properties[prop].Items.Enum
	}
	if got := strings.Join(enum("/orgs/{org}/compliance/program", "post", "frameworks"), " "); got != strings.Join(complianceFrameworkIDs, " ") {
		t.Errorf("frameworks: the API has %q, the provider %q", got, complianceFrameworkIDs)
	}
	if got := strings.Join(enum("/orgs/{org}/compliance/residency", "put", "zones"), " "); got != strings.Join(complianceResidencyZones, " ") {
		t.Errorf("zones: the API has %q, the provider %q", got, complianceResidencyZones)
	}
}
