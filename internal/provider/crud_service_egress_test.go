package provider

// docs/egress-addresses.md §7: unrent_service_egress through OpenTofu against the fake API. The fake keeps the Org
// DO's rules (apps/control/src/egress-addresses/do.ts) that matter here: the setting is per (service, server); the
// PUT takes { ipv4, ipv6, on_missing } only, in canonical text, among the addresses that server reported as
// selectable, and numbers the change itself (the generation goes up when it is asked for); one change waits at a
// time (409 egress_change_pending); every change, clearing included, is the policy job app.egress.set held for
// approval (202 approval_required), whose effect happens when the job succeeds. A job can be approved, rejected,
// held past approval_timeout, or refused by the agent (a final failed job with the agent's reason).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

const (
	egressAgent = "agt_egr00000000000000001"
	egressKey   = "production/mailer/" + egressAgent
)

func egressFakeAddresses() []map[string]any {
	return []map[string]any{
		{"address": "93.184.216.34", "family": 4, "interface": "eth0", "selectable": true, "source": "interface"},
		{"address": "93.184.216.35", "family": 4, "interface": "eth0", "selectable": true, "source": "interface"},
		{"address": "10.0.0.5", "family": 4, "interface": "eth1", "selectable": false, "reason": "private", "source": "interface"},
		{"address": "2a01:4f8:c0c:1::2", "family": 6, "interface": "eth0", "selectable": true, "source": "interface", "flags": []string{"permanent"}},
	}
}

// egressFakeCanonical: the API's rule (canonical text or refused), written with netip as the agent's Parse is.
func egressFakeCanonical(v any, family int) bool {
	if v == nil {
		return true
	}
	s, ok := v.(string)
	a, err := netip.ParseAddr(s)
	return ok && err == nil && a.Zone() == "" && a.String() == s && ((family == 4 && a.Is4()) || (family == 6 && a.Is6() && !a.Is4In6()))
}

// egressFake serves getNetworkServiceEgress, setNetworkServiceEgress and getJob. Set egCtl/next's mode (approve,
// reject, hold, refuse) before a change to choose what happens to its job.
func egressFake(f *fakeAPI) {
	f.coll("egSvc")["production/mailer"] = map[string]any{"servers": []string{egressAgent}}
	f.handle("getNetworkServiceEgress", func(f *fakeAPI, r req) (int, any) {
		k := r.P["env"] + "/" + r.P["name"]
		svc, ok := f.coll("egSvc")[k]
		if !ok {
			return notFound()
		}
		servers := []any{}
		for _, a := range svc["servers"].([]string) {
			var setting, pending any
			state, missing := "default", []string{}
			if s, ok := f.coll("egSet")[k+"/"+a]; ok {
				if s["ipv4"] != nil || s["ipv6"] != nil {
					setting = map[string]any{"ipv4": s["ipv4"], "ipv6": s["ipv6"], "on_missing": s["on_missing"], "generation": s["generation"]}
					state = "pending_report"
					if st, ok := s["state"].(string); ok {
						state = st
					}
				}
				if m, ok := s["missing"].([]string); ok {
					missing = m
				}
				pending = s["pending"]
			}
			old, _ := svc["old"].([]string) // agents too old for app.egress.set
			servers = append(servers, map[string]any{"agent_id": a, "name": "mail-1", "connected": true, "capable": !slices.Contains(old, a), "addresses": egressFakeAddresses(),
				"reported_at": 1, "stale": false, "setting": setting, "state": state, "missing": missing, "since": nil, "error": nil, "default_accepted": false, "pending": pending,
				"generation": egressFakeGeneration(f.coll("egSet")[k+"/"+a])})
		}
		return 200, map[string]any{"env": r.P["env"], "service": r.P["name"], "kind": "app.egress.set", "servers": servers, "notes": map[string]any{}, "checked_at": 1}
	})
	f.handle("setNetworkServiceEgress", func(f *fakeAPI, r req) (int, any) {
		k := r.P["env"] + "/" + r.P["name"]
		svc, ok := f.coll("egSvc")[k]
		if !ok || !slices.Contains(svc["servers"].([]string), r.P["agent"]) {
			return 404, map[string]any{"error": "not found", "message": "the service does not run on this server"}
		}
		for key := range r.Body {
			if key != "ipv4" && key != "ipv6" && key != "on_missing" && key != "if_generation" && key != "override_file" {
				return 400, map[string]any{"error": "egress_invalid", "message": "unknown field " + key}
			}
		}
		s, ok := f.coll("egSet")[k+"/"+r.P["agent"]]
		if !ok {
			s = map[string]any{"ipv4": nil, "ipv6": nil, "on_missing": "block", "generation": 0}
			f.coll("egSet")[k+"/"+r.P["agent"]] = s
		}
		if p, ok := s["pending"].(map[string]any); ok && (p["state"] == "pending_approval" || p["state"] == "running") {
			return 409, map[string]any{"error": "egress_change_pending", "message": "A change of this outbound address is already waiting for approval or running: approve or let it expire first.", "job_id": p["job_id"]}
		}
		// docs/config-file.md §8: a setting an unrent.toml manages answers 409 managed_by_file unless override_file.
		if file, ok := s["file"].(string); ok && r.Body["override_file"] != true {
			return 409, map[string]any{"error": "managed_by_file", "fields": []string{"outbound:" + r.P["agent"]}, "file": map[string]any{"path": file, "commit": "0123456789abcdef0123"},
				"detail": "set by " + file + " @ 0123456789ab: change the file, or send override_file: true"}
		}
		// A console change that lands between the provider's read and its PUT (egCtl "race").
		if _, ok := f.coll("egCtl")["race"]; ok {
			delete(f.coll("egCtl"), "race")
			s["generation"] = s["generation"].(int) + 1
		}
		if g, ok := r.Body["if_generation"]; ok && int(g.(float64)) != s["generation"].(int) {
			return 409, map[string]any{"error": "egress_generation_conflict", "message": fmt.Sprintf("The outbound address changed after it was read (generation %v was read; it is %d now): read it again, then decide.", g, s["generation"]), "generation": s["generation"]}
		}
		om, _ := r.Body["on_missing"].(string)
		if om == "" {
			om = "block"
		}
		if !egressFakeCanonical(r.Body["ipv4"], 4) || !egressFakeCanonical(r.Body["ipv6"], 6) || (om != "block" && om != "default") {
			return 400, map[string]any{"error": "egress_invalid", "message": "ipv4 and ipv6 must be addresses in their canonical form (no zone), or null"}
		}
		for _, v := range []any{r.Body["ipv4"], r.Body["ipv6"]} {
			if v == nil {
				continue
			}
			if !slices.ContainsFunc(egressFakeAddresses(), func(a map[string]any) bool { return a["address"] == v && a["selectable"] == true }) {
				return 400, map[string]any{"error": "egress_address_not_selectable", "message": fmt.Sprintf("%v is not an address this server reported as selectable", v)}
			}
		}
		gen := s["generation"].(int) + 1
		s["generation"] = gen
		setting := map[string]any{"env": r.P["env"], "app": r.P["name"], "ipv4": r.Body["ipv4"], "ipv6": r.Body["ipv6"], "on_missing": om, "generation": gen}
		mode := "approve"
		if c, ok := f.coll("egCtl")["next"]; ok {
			mode = c["mode"].(string)
			delete(f.coll("egCtl"), "next")
		}
		id := f.id("job")
		f.coll("egJobs")[id] = map[string]any{"mode": mode, "polls": 0, "key": k + "/" + r.P["agent"], "setting": setting}
		s["pending"] = map[string]any{"job_id": id, "state": "pending_approval", "error": nil, "setting": setting}
		return 202, map[string]any{
			"status": "approval_required", "job_id": id, "kind": "app.egress.set", "class": "policy", "resource": k,
			"expires_at": "2026-11-29T00:00:00Z", "digest": "sha256:" + strings.Repeat("cd", 32),
			"approve_url": "https://console.unrent.dev/approve/" + id, "approvals": map[string]any{"required": 1},
			"jobs": []map[string]any{{"job_id": id, "kind": "app.egress.set", "state": "pending_approval"}},
		}
	})
	f.handle("getJob", func(f *fakeAPI, r req) (int, any) {
		id := r.P["job"]
		j, ok := f.coll("egJobs")[id]
		if !ok {
			return notFound()
		}
		j["polls"] = j["polls"].(int) + 1
		out := map[string]any{"job_id": id, "kind": "app.egress.set", "class": "policy", "resource": "production/mailer", "approve_url": "https://console.unrent.dev/approve/" + id,
			"digest": "sha256:" + strings.Repeat("cd", 32), "expires_at": "2026-11-29T00:00:00Z", "approvals": map[string]any{"required": 1}, "state": "pending_approval", "finished": false}
		if j["mode"] == "hold" || j["polls"] == 1 {
			return 200, out
		}
		s := f.coll("egSet")[j["key"].(string)]
		p, _ := s["pending"].(map[string]any)
		final := func(state string) {
			out["state"], out["finished"] = state, true
			if p != nil && p["job_id"] == id {
				p["state"] = state
			}
		}
		switch j["mode"] {
		case "reject":
			final("rejected")
		case "refuse":
			final("failed")
			out["result"] = map[string]any{"reason": "egress_address_not_selectable", "detail": "93.184.216.35 is not an address of this server any more (it is on no interface)"}
		default:
			if j["applied"] != true {
				j["applied"] = true
				st := j["setting"].(map[string]any)
				s["ipv4"], s["ipv6"], s["on_missing"], s["state"], s["missing"] = st["ipv4"], st["ipv6"], st["on_missing"], "active", []string{}
				if st["ipv4"] == nil && st["ipv6"] == nil {
					delete(s, "state")
				}
			}
			final("succeeded")
		}
		return 200, out
	})
}

// egressFakeSet changes the fake's setting from outside the provider (the console, the agent's report).
func egressFakeSet(f *fakeAPI, fn func(s map[string]any)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.coll("egSet")[egressKey])
}

func egressFakeNext(f *fakeAPI, mode string) {
	f.set("egCtl", "next", map[string]any{"mode": mode})
}

func egressPuts(f *fakeAPI) int {
	return strings.Count(" "+strings.Join(orgCalls(f), " ")+" ", " setNetworkServiceEgress ")
}

func TestServiceEgressLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	egressFake(f)
	bodies := orgRecordBodies(f)
	const res = "unrent_service_egress.mailer"
	cfg := func(ipv4, ipv6, onMissing string) string {
		var b strings.Builder
		fmt.Fprintf(&b, "resource \"unrent_service_egress\" \"mailer\" {\n  environment = \"production\"\n  service     = \"mailer\"\n  server_id   = %q\n", egressAgent)
		for k, v := range map[string]string{"ipv4": ipv4, "ipv6": ipv6, "on_missing": onMissing} {
			if v != "" {
				fmt.Fprintf(&b, "  %s = %q\n", k, v)
			}
		}
		return f.providerConfig() + b.String() + "}\n"
	}
	stored := func(want map[string]any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			s, _ := f.get("egSet", egressKey)
			for k, v := range want {
				if s[k] != v {
					t.Errorf("the server's %s is %v, want %v", k, s[k], v)
				}
			}
			return nil
		}
	}
	lastBody := func(want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			var last string
			for _, b := range orgBodies(f, bodies) {
				if strings.HasPrefix(b, "setNetworkServiceEgress ") {
					last = strings.TrimPrefix(b, "setNetworkServiceEgress ")
				}
			}
			if last != want {
				t.Errorf("the last change sent %s, want %s", last, want)
			}
			return nil
		}
	}
	puts := 0
	samePuts := func(*terraform.State) error {
		if n := egressPuts(f); n != puts {
			t.Errorf("%d changes were sent, want %d (nothing new)", n, puts)
		}
		return nil
	}
	countPuts := func() { puts = egressPuts(f) }
	update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}}
	const v4, v4b, v6 = "93.184.216.34", "93.184.216.35", "2a01:4f8:c0c:1::2"
	const v6Upper = "2A01:4F8:C0C:1:0:0:0:2"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			s, _ := f.get("egSet", egressKey)
			if s["ipv4"] != nil || s["ipv6"] != nil {
				t.Errorf("destroy did not clear the setting: %v", s)
			}
			c := strings.Join(orgCalls(f), " ")
			if last := c[strings.LastIndex(c, "setNetworkServiceEgress"):]; !strings.HasPrefix(last, "setNetworkServiceEgress getJob getJob getJob") {
				t.Errorf("destroy did not wait for the held clearing job: %s", last)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Refused at plan time, before anything is sent.
			{Config: cfg("", "", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`Choose an outbound address`)},
			{Config: cfg("", "fe80::1%eth0", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`has a zone`)},
			{Config: cfg("2a01:4f8::2", "", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`not an IPv4 address`)},
			{Config: cfg("", "::ffff:93.184.216.34", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`not an IPv6 address of its own`)},
			{Config: cfg("093.184.216.34", "", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`not an IPv4 address`)},
			{Config: cfg(v4, "", "allow"), PlanOnly: true, ExpectError: regexp.MustCompile(`on_missing`)},
			// Set: the policy job is held for passkeys and waited for; the address goes in canonical text, and the
			// state keeps the configuration's spelling (the plan after apply is empty: no perpetual diff).
			{
				Config: cfg(v4, v6Upper, ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", egressKey),
					resource.TestCheckResourceAttr(res, "ipv4", v4),
					resource.TestCheckResourceAttr(res, "ipv6", v6Upper),
					resource.TestCheckResourceAttr(res, "on_missing", "block"),
					resource.TestCheckResourceAttr(res, "generation", "1"),
					resource.TestCheckResourceAttr(res, "status", "active"),
					resource.TestCheckResourceAttr(res, "missing.#", "0"),
					resource.TestCheckNoResourceAttr(res, "pending_job_id"),
					stored(map[string]any{"ipv4": v4, "ipv6": v6, "on_missing": "block"}),
					lastBody(`{"if_generation":0,"ipv4":"93.184.216.34","ipv6":"2a01:4f8:c0c:1::2","on_missing":"block"}`),
					func(*terraform.State) error {
						if c := strings.Join(orgCalls(f), " "); !strings.Contains(c, "setNetworkServiceEgress getJob getJob") {
							t.Errorf("the provider did not wait for the held policy job: %s", c)
						}
						return nil
					},
				),
			},
			{Config: cfg(v4, v6Upper, ""), PlanOnly: true},
			// Import by env/service/server: the address in canonical text.
			{ResourceName: res, ImportState: true, ImportStateId: egressKey, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"ipv6"}, Config: cfg(v4, v6Upper, "")},
			{ResourceName: res, ImportState: true, ImportStateId: egressKey, Config: cfg(v4, v6Upper, ""), ImportStateCheck: func(is []*terraform.InstanceState) error {
				if len(is) != 1 || is[0].Attributes["ipv6"] != v6 || is[0].Attributes["server_id"] != egressAgent {
					return fmt.Errorf("imported %v", is[0].Attributes)
				}
				return nil
			}},
			{ResourceName: res, ImportState: true, ImportStateId: "production/mailer", Config: cfg(v4, v6Upper, ""), ExpectError: regexp.MustCompile(`expected <environment>/<service>/<server_id>`)},
			// Another spelling of the same address: no job.
			{PreConfig: countPuts, Config: cfg(v4, v6, ""), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(samePuts, resource.TestCheckResourceAttr(res, "ipv6", v6), resource.TestCheckResourceAttr(res, "generation", "1"))},
			// on_missing alone: the whole setting is sent again.
			{
				Config: cfg(v4, v6, "default"), ConfigPlanChecks: update,
				Check: resource.ComposeTestCheckFunc(
					lastBody(`{"if_generation":1,"ipv4":"93.184.216.34","ipv6":"2a01:4f8:c0c:1::2","on_missing":"default"}`),
					stored(map[string]any{"ipv4": v4, "on_missing": "default"}),
					resource.TestCheckResourceAttr(res, "generation", "2"),
				),
			},
			// The approvers reject it: an error, and nothing changes (the plan still wants the change).
			{PreConfig: func() { egressFakeNext(f, "reject") }, Config: cfg(v4b, v6, "default"), ExpectError: regexp.MustCompile(`rejected without enough approvals`)},
			{
				PreConfig: func() {
					if s, _ := f.get("egSet", egressKey); s["ipv4"] != v4 {
						t.Errorf("a rejected change was applied: %v", s)
					}
				},
				Config: cfg(v4b, v6, "default"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			// The agent refuses (the address left the server since it was reported): its reason, nothing changes.
			{PreConfig: func() { egressFakeNext(f, "refuse") }, Config: cfg(v4b, v6, "default"), ExpectError: regexp.MustCompile(`(?s)did not apply the outbound address.*not an address of this\s+server any more`)},
			// Not approved within approval_timeout: an error with the approval page; the job keeps waiting.
			{PreConfig: func() { egressFakeNext(f, "hold") }, Config: cfg(v4b, v6, "default"), ExpectError: regexp.MustCompile(`(?s)not\s+approved\s+within\s+5s.*https://console\.unrent\.dev/approve/`)},
			// Approved later: the next apply waits for that job rather than asking again.
			{
				PreConfig: func() {
					countPuts()
					f.mu.Lock()
					for _, j := range f.coll("egJobs") {
						if j["mode"] == "hold" {
							j["mode"], j["polls"] = "approve", 1
						}
					}
					f.mu.Unlock()
				},
				Config: cfg(v4b, v6, "default"),
				Check:  resource.ComposeTestCheckFunc(samePuts, stored(map[string]any{"ipv4": v4b}), resource.TestCheckResourceAttr(res, "ipv4", v4b), resource.TestCheckResourceAttr(res, "generation", "5")),
			},
			// A different change made in the console waits for approval: the apply says so, and sends nothing.
			{
				PreConfig: func() {
					countPuts()
					egressFakeSet(f, func(s map[string]any) {
						s["generation"] = s["generation"].(int) + 1
						s["pending"] = map[string]any{"job_id": "job_console", "state": "pending_approval", "error": nil,
							"setting": map[string]any{"env": "production", "app": "mailer", "ipv4": v4, "ipv6": nil, "on_missing": "block", "generation": s["generation"]}}
					})
					f.set("egJobs", "job_console", map[string]any{"mode": "hold", "polls": 0, "key": egressKey})
				},
				Config:      cfg(v4b, v6, "block"),
				ExpectError: regexp.MustCompile(`(?s)Another change is waiting.*job_console.*ipv4\s+93\.184\.216\.34.*https://console\.unrent\.dev/approve/job_console`),
			},
			// That change rejected, the address then leaves the server: a refresh shows the state, with no diff.
			{
				PreConfig: func() {
					egressFakeSet(f, func(s map[string]any) {
						s["pending"].(map[string]any)["state"] = "rejected"
						s["state"], s["missing"] = "blocked", []string{v4b}
					})
				},
				Config: cfg(v4b, v6, "default"),
				Check: resource.ComposeTestCheckFunc(samePuts, resource.TestCheckResourceAttr(res, "status", "blocked"), resource.TestCheckResourceAttr(res, "missing.0", v4b),
					resource.TestCheckResourceAttr(res, "generation", "6")),
			},
			// Changed in the console: drift, and the apply puts the configured address back.
			{
				PreConfig: func() {
					egressFakeSet(f, func(s map[string]any) {
						s["ipv4"], s["state"], s["missing"] = v4, "active", []string{}
						s["generation"] = s["generation"].(int) + 1
					})
				},
				Config: cfg(v4b, v6, "default"), ConfigPlanChecks: update,
				Check: resource.ComposeTestCheckFunc(stored(map[string]any{"ipv4": v4b}), resource.TestCheckResourceAttr(res, "generation", "8")),
			},
			// Cleared in the console: planned again.
			{
				PreConfig: func() { egressFakeSet(f, func(s map[string]any) { s["ipv4"], s["ipv6"] = nil, nil }) },
				Config:    cfg(v4b, v6, "default"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			// The service no longer runs on that server, or the service is gone: planned again, not an error.
			{
				PreConfig: func() {
					egressFakeSet(f, func(s map[string]any) { s["ipv4"], s["ipv6"] = v4b, v6 })
					f.set("egSvc", "production/mailer", map[string]any{"servers": []string{}})
				},
				Config: cfg(v4b, v6, "default"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{
				PreConfig: func() { f.mu.Lock(); delete(f.coll("egSvc"), "production/mailer"); f.mu.Unlock() },
				Config:    cfg(v4b, v6, "default"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			// Back: nothing to do, and destroy clears it (a policy job too, waited for).
			{
				PreConfig: func() { f.set("egSvc", "production/mailer", map[string]any{"servers": []string{egressAgent}}) },
				Config:    cfg(v4b, v6, "default"),
			},
		},
	})
}

// A change made between the plan's refresh and the apply (generation moved on) is reported and nothing is sent; a
// change this resource asked for earlier is waited for instead of asked again.
// egressFakeGeneration is the top-level generation the API shows for a server: the setting's row, or 0.
func egressFakeGeneration(s map[string]any) int {
	if s == nil {
		return 0
	}
	return s["generation"].(int)
}

func TestServiceEgressGenerationConflict(t *testing.T) {
	f := newFakeAPI(t)
	egressFake(f)
	c := &client.Client{API: f.srv.URL, Org: fakeOrg, Token: "t", HTTP: http.DefaultClient, ApprovalTimeout: time.Minute, JobTimeout: time.Minute, Poll: time.Millisecond}
	r := &serviceEgressResource{base{c: c}}
	ip := func(s string) *string { return &s }
	f.set("egSet", egressKey, map[string]any{"ipv4": "93.184.216.34", "ipv6": nil, "on_missing": "block", "generation": 5, "state": "active"})
	planned := int64(4)
	_, err := r.change(context.Background(), "production", "mailer", egressAgent, egressWant{IPv4: ip("93.184.216.35"), OnMissing: "block"}, &planned)
	var ce *egressConflictError
	if !errors.As(err, &ce) || !strings.Contains(err.Error(), "generation 4") || !strings.Contains(err.Error(), "generation 5 now (ipv4 93.184.216.34") {
		t.Fatalf("a concurrent change: %v", err)
	}
	if n := egressPuts(f); n != 0 {
		t.Fatalf("a change was sent despite the conflict (%d)", n)
	}
	planned = 5
	s, err := r.change(context.Background(), "production", "mailer", egressAgent, egressWant{IPv4: ip("93.184.216.35"), OnMissing: "block"}, &planned)
	if err != nil || s.Setting == nil || *s.Setting.IPv4 != "93.184.216.35" || s.generation() != 6 {
		t.Fatalf("at the refreshed generation: %v %+v", err, s)
	}
	// A console change that lands between the provider's read and its PUT: the API refuses the stale if_generation
	// and nothing is issued.
	f.coll("egCtl")["race"] = map[string]any{}
	planned = 6
	before := egressPuts(f)
	if _, err := r.change(context.Background(), "production", "mailer", egressAgent, egressWant{IPv4: ip("93.184.216.34"), OnMissing: "block"}, &planned); !errors.As(err, &ce) || ce.Now != 7 || ce.Planned != 6 {
		t.Fatalf("a change between the read and the PUT: %v", err)
	}
	if after := egressPuts(f); after != before+1 {
		t.Fatalf("puts %d → %d", before, after)
	}
	if p, _ := f.coll("egSet")[egressKey]["pending"].(map[string]any); p != nil && p["state"] == "pending_approval" {
		t.Fatalf("a job was issued for a stale generation: %+v", p)
	}
	// The server's agent refuses: its reason, in words.
	egressFakeNext(f, "refuse")
	planned = 7
	if _, err := r.change(context.Background(), "production", "mailer", egressAgent, egressWant{IPv4: ip("93.184.216.34"), OnMissing: "block"}, &planned); err == nil || !strings.Contains(err.Error(), "not an address of this server any more") {
		t.Fatalf("refused: %v", err)
	}
	// An address the server does not offer: the API's reason (from its message), before any job.
	planned = 8
	if _, err := r.change(context.Background(), "production", "mailer", egressAgent, egressWant{IPv4: ip("10.0.0.5"), OnMissing: "block"}, &planned); err == nil || !strings.Contains(err.Error(), "egress_address_not_selectable: 10.0.0.5 is not an address this server reported as selectable") {
		t.Fatalf("not selectable: %v", err)
	}
	// A server the service does not run on.
	if _, err := r.change(context.Background(), "production", "mailer", "agt_egr00000000000000009", egressWant{IPv4: ip("93.184.216.34"), OnMissing: "block"}, nil); !client.IsNotFound(err) || !strings.Contains(err.Error(), "does not run on server") {
		t.Fatalf("another server: %v", err)
	}
}

// The provider's address check and canonical text agree with the shared vector (packages/schemas/vectors/
// egress-addresses.json) that the control plane, the console and the agent pass. Unlike the API, which refuses a
// non-canonical spelling, the provider accepts any spelling of an address and sends its canonical text.
func TestServiceEgressAddressesMatchTheSharedVector(t *testing.T) {
	b, err := os.ReadFile("../../../packages/schemas/vectors/egress-addresses.json")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("not in the Unrent monorepo (the published provider repository has no vectors)")
	}
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Settings []struct {
			Name   string         `json:"name"`
			Params map[string]any `json:"params"`
			Want   map[string]any `json:"want"`
			Error  string         `json:"error"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(b, &v); err != nil || len(v.Settings) < 5 {
		t.Fatalf("%v (%d cases)", err, len(v.Settings))
	}
	addressCases := 0
	for _, c := range v.Settings {
		for _, fam := range []int{4, 6} {
			in, ok := c.Params[fmt.Sprintf("ipv%d", fam)].(string)
			if !ok {
				continue
			}
			got, err := egressCanonical(fam, in)
			switch {
			case c.Error == "":
				if err != nil || got != c.Want[fmt.Sprintf("ipv%d", fam)] {
					t.Errorf("%s: %q gives %q, %v", c.Name, in, got, err)
				}
			case c.Name == "IPv6 not in canonical form":
				// The API refuses this spelling; the provider sends the address's canonical text instead.
				if err != nil || got != "2a01:4f8::2" {
					t.Errorf("%s: %q gives %q, %v", c.Name, in, got, err)
				}
				addressCases++
			case strings.Contains(c.Name, "zone") || strings.Contains(c.Name, " field") || strings.Contains(c.Name, "leading zero"):
				if err == nil {
					t.Errorf("%s: %q was accepted as %q", c.Name, in, got)
				}
				addressCases++
			}
		}
	}
	if addressCases < 5 {
		t.Fatalf("read only %d address cases from the vector", addressCases)
	}
	for _, in := range []string{"2001:DB8::1", "2001:0db8:0000:0000:0000:0000:0000:0001"} {
		if got, err := egressCanonical(6, in); err != nil || got != "2001:db8::1" {
			t.Errorf("%q gives %q, %v", in, got, err)
		}
	}
}

// docs/config-file.md §8: a setting an unrent.toml manages is refused with what to do (the file, or override_file);
// override_file sends it anyway.
func TestServiceEgressManagedByFile(t *testing.T) {
	f := newFakeAPI(t)
	egressFake(f)
	c := &client.Client{API: f.srv.URL, Org: fakeOrg, Token: "t", HTTP: http.DefaultClient, ApprovalTimeout: time.Minute, JobTimeout: time.Minute, Poll: time.Millisecond}
	r := &serviceEgressResource{base{c: c}}
	ip := func(s string) *string { return &s }
	f.set("egSet", egressKey, map[string]any{"ipv4": "93.184.216.34", "ipv6": nil, "on_missing": "block", "generation": 1, "state": "active", "file": "infra/unrent.toml"})
	_, err := r.change(context.Background(), "production", "mailer", egressAgent, egressWant{IPv4: ip("93.184.216.35"), OnMissing: "block"}, nil)
	if err == nil || !strings.Contains(err.Error(), "infra/unrent.toml @ 0123456789ab") || !strings.Contains(err.Error(), "override_file = true") {
		t.Fatalf("file-owned: %v", err)
	}
	s, err := r.change(context.Background(), "production", "mailer", egressAgent, egressWant{IPv4: ip("93.184.216.35"), OnMissing: "block", Override: true}, nil)
	if err != nil || s.Setting == nil || *s.Setting.IPv4 != "93.184.216.35" {
		t.Fatalf("override_file: %v %+v", err, s)
	}
}
