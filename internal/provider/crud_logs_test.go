package provider

import (
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// P22 C: log drains and log retention. The fake's two servers each open a drain's key with their own key; what the
// API keeps is ciphertext only. Adding a drain and setting retention are policy jobs the fake holds for approval
// (202 approval_required, pending for one poll), so the provider really waits; their effect (the server set it)
// happens when the job succeeds. Neither the requests nor the state carry the key in clear.

const (
	logsAgent1 = "agt_logs0000000000000001"
	logsAgent2 = "agt_logs0000000000000002"
)

// logsJob starts a job the fake answers pending_approval once (held) or never, then succeeded, running done.
func logsJob(f *fakeAPI, held bool, done func()) string {
	id := fmt.Sprintf("job_%026d", f.seq+1)
	f.seq++
	pending := 0
	if held {
		pending = 1
	}
	f.coll("logs_jobs")[id] = map[string]any{"pending": pending, "done": done}
	return id
}

func logsApproval(job, kind, res string, jobs []string) map[string]any {
	refs := []any{}
	for _, j := range jobs {
		refs = append(refs, map[string]any{"job_id": j, "state": "pending_approval"})
	}
	return map[string]any{
		"status": "approval_required", "job_id": job, "kind": kind, "class": "policy", "resource": res,
		"digest": "sha256:" + strings.Repeat("cd", 32), "approve_url": "https://console.unrent.test/approve/" + job,
		"expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "approvals": map[string]any{"required": 1}, "jobs": refs,
	}
}

func logsFake(f *fakeAPI, ids map[string]*age.X25519Identity) {
	f.handle("getJob", func(f *fakeAPI, r req) (int, any) {
		j, ok := f.coll("logs_jobs")[r.P["job"]]
		if !ok {
			return 200, map[string]any{"job_id": r.P["job"], "state": "succeeded", "finished": true}
		}
		if j["pending"].(int) > 0 {
			j["pending"] = j["pending"].(int) - 1
			return 200, map[string]any{"job_id": r.P["job"], "kind": "policy.logdrain.set", "state": "pending_approval", "finished": false}
		}
		if d, ok := j["done"].(func()); ok && d != nil {
			d()
			j["done"] = nil
		}
		return 200, map[string]any{"job_id": r.P["job"], "state": "succeeded", "finished": true}
	})
	server := func(a string) map[string]any {
		s := map[string]any{"agent_id": a, "name": a, "connected": true, "recipient": ids[a].Recipient().String(), "recipient_attestation": attested(a, ids[a].Recipient().String()), "recovery_kit": true,
			"storage_targets": []any{map[string]any{"id": "offsite", "provider": "s3"}}, "retention": nil}
		if rt, ok := f.coll("logs_retention")[a]; ok {
			s["retention"] = map[string]any{"storage_id": rt["storage_id"], "days": rt["days"], "state": rt["state"], "error": nil, "job_id": nil, "stats": nil}
		}
		return s
	}
	f.handle("listLogDrains", func(f *fakeAPI, r req) (int, any) {
		drains := []any{}
		var keys []string
		for k := range f.coll("logs_drains") {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			drains = append(drains, logsDrainView(f.coll("logs_drains")[k]))
		}
		return 200, map[string]any{"drains": drains, "servers": []any{server(logsAgent1), server(logsAgent2)}}
	})
	f.handle("getLogDrain", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("logs_drains")[r.P["drain"]]
		if !ok {
			return notFound()
		}
		return 200, logsDrainView(d)
	})
	f.handle("createLogDrain", func(f *fakeAPI, r req) (int, any) {
		servers := []string{}
		for _, s := range r.Body["servers"].([]any) {
			if _, ok := ids[s.(string)]; !ok {
				return 400, map[string]any{"error": "servers must name this organisation's servers"}
			}
			servers = append(servers, s.(string))
		}
		opened := map[string]string{}
		if sealed, ok := r.Body["sealed"].(map[string]any); ok {
			for a, ct := range sealed {
				rd, err := age.Decrypt(armor.NewReader(strings.NewReader(ct.(string))), ids[a])
				if err != nil {
					return 400, map[string]any{"error": "sealed values must be age ciphertexts"}
				}
				b, _ := io.ReadAll(rd)
				opened[a] = string(b)
			}
		}
		f.seq++
		id := fmt.Sprintf("ld_%012x", f.seq)
		config := map[string]any{"vendor": r.Body["vendor"], "allow_private": r.Body["allow_private"]}
		merge(config, r.Body, "site", "url", "dataset", "tenant", "username", "header")
		envs := []any{}
		if e, ok := r.Body["envs"].([]any); ok {
			envs = e
		}
		states := map[string]string{}
		d := map[string]any{"id": id, "name": r.Body["name"], "vendor": r.Body["vendor"], "config": config, "envs": envs, "target": "http-intake.logs.datadoghq.eu:443", "states": states, "opened": opened}
		f.coll("logs_drains")[id] = d
		var jobs []string
		for _, a := range servers {
			states[a] = "pending_approval"
			jobs = append(jobs, logsJob(f, true, func() { states[a] = "set" }))
		}
		return 202, logsApproval(jobs[0], "policy.logdrain.set", "logdrain/"+id, jobs)
	})
	f.handle("deleteLogDrain", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("logs_drains")[r.P["drain"]]; !ok {
			return notFound()
		}
		delete(f.coll("logs_drains"), r.P["drain"])
		return 200, map[string]any{"removed": r.P["drain"], "issued": []string{logsJob(f, false, nil)}}
	})
	f.handle("getLogRetention", func(f *fakeAPI, r req) (int, any) {
		if _, ok := ids[r.P["agent"]]; !ok {
			return notFound()
		}
		return 200, server(r.P["agent"])
	})
	f.handle("setLogRetention", func(f *fakeAPI, r req) (int, any) {
		a := r.P["agent"]
		if r.Body["storage_id"] != "offsite" {
			return 404, map[string]any{"error": "storage_target_not_found"}
		}
		rt := map[string]any{"storage_id": r.Body["storage_id"], "days": r.Body["days"], "state": "pending_approval"}
		f.coll("logs_retention")[a] = rt
		job := logsJob(f, true, func() { rt["state"] = "set" })
		return 202, logsApproval(job, "policy.logs.retention.set", "log-retention/"+a, []string{job})
	})
	f.handle("deleteLogRetention", func(f *fakeAPI, r req) (int, any) {
		a := r.P["agent"]
		rt, ok := f.coll("logs_retention")[a]
		if !ok {
			return notFound()
		}
		rt["state"] = "removing"
		return 201, map[string]any{"job_id": logsJob(f, false, func() { delete(f.coll("logs_retention"), a) })}
	})
}

// logsDrainView is a drain as the API answers it: never the key.
func logsDrainView(d map[string]any) map[string]any {
	servers := []any{}
	states := d["states"].(map[string]string)
	var ids []string
	for a := range states {
		ids = append(ids, a)
	}
	sort.Strings(ids)
	for _, a := range ids {
		servers = append(servers, map[string]any{"agent_id": a, "name": a, "state": states[a], "error": nil, "job_id": nil, "stats": nil})
	}
	return map[string]any{"id": d["id"], "name": d["name"], "vendor": d["vendor"], "config": d["config"], "envs": d["envs"], "target": d["target"], "key_hint": nil, "created_by": "usr_fake", "created_at": 1, "servers": servers}
}

func logsIdentities(t *testing.T) map[string]*age.X25519Identity {
	ids := map[string]*age.X25519Identity{}
	for _, a := range []string{logsAgent1, logsAgent2} {
		id, err := age.GenerateX25519Identity()
		if err != nil {
			t.Fatal(err)
		}
		ids[a] = id
	}
	return ids
}

func TestLogDrainAndSettingsLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ids := logsIdentities(t)
	logsFake(f, ids)
	bodies := orgRecordBodies(f)
	const key1, key2 = "dd-api-key-one-000000000001", "dd-api-key-two-000000000002"
	cfg := func(key, version string, days int) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_log_drain" "dd" {
  name         = "Datadog EU"
  vendor       = "datadog"
  site         = "datadoghq.eu"
  environments = ["production"]
  key_wo       = %q
  key_version  = %q
}
resource "unrent_log_settings" "one" {
  server_id      = %q
  storage_id     = "offsite"
  retention_days = %d
}
`, key, version, logsAgent1, days)
	}
	const drain, settings = "unrent_log_drain.dd", "unrent_log_settings.one"
	var firstID string
	opened := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			id := s.RootModule().Resources[drain].Primary.ID
			d, ok := f.get("logs_drains", id)
			if !ok {
				t.Fatalf("no drain %s", id)
			}
			if got := fmt.Sprint(d["opened"]); got != fmt.Sprint(map[string]string{logsAgent1: want, logsAgent2: want}) {
				t.Errorf("servers opened %s, want %s on both", got, want)
			}
			return nil
		}
	}
	noPlaintext := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if strings.Contains(b, key1) || strings.Contains(b, key2) {
				t.Errorf("a request carried the key in clear: %s", b)
			}
		}
		for _, r := range s.RootModule().Resources {
			for k, v := range r.Primary.Attributes {
				if strings.Contains(v, key1) || strings.Contains(v, key2) {
					t.Errorf("state %s.%s holds the key", r.Type, k)
				}
			}
		}
		return nil
	}
	waited := func(s *terraform.State) error {
		n := 0
		for _, c := range orgCalls(f) {
			if c == "getJob" {
				n++
			}
		}
		if n < 4 { // two drain jobs and the retention job, each pending once
			t.Errorf("the provider did not wait for the policy jobs: %d getJob calls", n)
		}
		return nil
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if f.count("logs_drains") != 0 || f.count("logs_retention") != 0 {
				t.Errorf("destroy left %d drains, %d retention settings", f.count("logs_drains"), f.count("logs_retention"))
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(key1, "1", 30),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(drain, "id", regexp.MustCompile(`^ld_[0-9a-f]{12}$`)),
					resource.TestCheckResourceAttr(drain, "server_ids.#", "2"),
					resource.TestCheckResourceAttr(drain, "server_states."+logsAgent1, "set"),
					resource.TestCheckResourceAttr(drain, "server_states."+logsAgent2, "set"),
					resource.TestCheckResourceAttr(drain, "environments.0", "production"),
					resource.TestCheckResourceAttr(drain, "allow_private", "false"),
					resource.TestCheckResourceAttr(drain, "target", "http-intake.logs.datadoghq.eu:443"),
					resource.TestCheckNoResourceAttr(drain, "key_wo"),
					resource.TestCheckNoResourceAttr(drain, "url"),
					resource.TestCheckResourceAttr(settings, "id", logsAgent1),
					resource.TestCheckResourceAttr(settings, "retention_days", "30"),
					resource.TestCheckResourceAttr(settings, "state", "set"),
					func(s *terraform.State) error { firstID = s.RootModule().Resources[drain].Primary.ID; return nil },
					opened(key1), noPlaintext, waited,
				),
			},
			{Config: cfg(key1, "1", 30), PlanOnly: true},
			// Retention changes in place; a new key replaces the drain (the platform keeps a drain as created).
			{
				Config: cfg(key2, "2", 90),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(settings, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(drain, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(settings, "retention_days", "90"),
					func(s *terraform.State) error {
						if id := s.RootModule().Resources[drain].Primary.ID; id == firstID {
							t.Errorf("the drain was not replaced (%s)", id)
						}
						if _, ok := f.get("logs_drains", firstID); ok {
							t.Errorf("the old drain %s was not removed", firstID)
						}
						return nil
					},
					opened(key2), noPlaintext,
				),
			},
			// Removed and turned off in the console: both planned again.
			{
				PreConfig: func() {
					f.mu.Lock()
					for k := range f.coll("logs_drains") {
						delete(f.coll("logs_drains"), k)
					}
					delete(f.coll("logs_retention"), logsAgent1)
					f.mu.Unlock()
				},
				Config:             cfg(key2, "2", 90),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			// Changed in the console: the days drift back.
			{Config: cfg(key2, "2", 90), Check: resource.ComposeTestCheckFunc(opened(key2), noPlaintext)},
			{
				PreConfig: func() {
					f.mu.Lock()
					f.coll("logs_retention")[logsAgent1]["days"] = 7
					f.mu.Unlock()
				},
				Config:             cfg(key2, "2", 90),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{Config: cfg(key2, "2", 90), Check: resource.TestCheckResourceAttr(settings, "retention_days", "90")},
			{ResourceName: drain, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key_version"}},
			{ResourceName: settings, ImportState: true, ImportStateId: logsAgent1, ImportStateVerify: true},
			{ResourceName: drain, ImportState: true, ImportStateId: "drain-1", ExpectError: regexp.MustCompile(`expected ld_`)},
			{ResourceName: settings, ImportState: true, ImportStateId: "web-1", ExpectError: regexp.MustCompile(`expected a server id`)},
		},
	})
}

// The plan refuses what the API would: a fixed-host vendor without its key or with a URL, an endpoint vendor without
// a URL, a vendor's field on another vendor. Nothing is sent.
func TestLogDrainRefusedAtPlan(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	logsFake(f, logsIdentities(t))
	for body, want := range map[string]string{
		`vendor = "datadog"` + "\n" + `site = "datadoghq.eu"`:                                                                  `key_wo is required`,
		`vendor = "datadog"` + "\n" + `site = "datadoghq.eu"` + "\n" + `url = "https://x.example.com"` + "\n" + `key_wo = "k"`: `takes a site, not a URL`,
		`vendor = "newrelic"` + "\n" + `site = "datadoghq.eu"` + "\n" + `key_wo = "k"`:                                         `Not a site of this vendor`,
		`vendor = "loki"`: `url is required`,
		`vendor = "otlp"` + "\n" + `url = "https://o.example.com"` + "\n" + `tenant = "a"`: `tenant is for a loki drain only`,
		`vendor = "axiom"` + "\n" + `site = "eu-central-1"` + "\n" + `key_wo = "k"`:        `dataset is required`,
	} {
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: protoV6Factories(),
			Steps: []resource.TestStep{{
				Config:      f.providerConfig() + "resource \"unrent_log_drain\" \"x\" {\n  name = \"x\"\n  " + body + "\n}\n",
				ExpectError: regexp.MustCompile(want),
			}},
		})
	}
	if f.count("logs_drains") != 0 {
		t.Error("a drain was created")
	}
}
