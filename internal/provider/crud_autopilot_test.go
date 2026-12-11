package provider

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// autopilotFake: an environment's settings, and its servers each with the window its signed local policy holds
// ("autopilot_agents": agent → {name, env, window (JSON or ""), old}). Signing issues one policy.reboot.window.set per
// server that does not hold the asked window, each held for approval (202, one poll pending); when one is approved and
// succeeds, that server holds the window. An agent marked old cannot hold one (update_agent).
func autopilotFake(f *fakeAPI) {
	svcFakeJobs(f)
	settings := func(env string) map[string]any {
		s, ok := f.coll("autopilot")[env]
		if !ok {
			s = map[string]any{"unattended": false, "scope": "security", "soak_s": float64(600), "wave_size": float64(2), "reboot_window": nil}
			f.coll("autopilot")[env] = s
		}
		return s
	}
	windowOf := func(env string) string {
		if w := settings(env)["reboot_window"]; w != nil {
			b, _ := json.Marshal(w)
			return string(b)
		}
		return ""
	}
	agents := func(env string) []string {
		var ids []string
		for id, a := range f.coll("autopilot_agents") {
			if a["env"] == env {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		return ids
	}
	stateOf := func(env, id string) string {
		a := f.coll("autopilot_agents")[id]
		switch {
		case a["old"] == true:
			return "update_agent"
		case a["window"] == "":
			return "not_signed"
		case a["window"] == windowOf(env):
			return "signed"
		}
		return "differs"
	}
	view := func(env string) (int, any) {
		s := settings(env)
		servers := []any{}
		signed := windowOf(env) != ""
		for _, id := range agents(env) {
			st := stateOf(env, id)
			signed = signed && st == "signed"
			servers = append(servers, map[string]any{"agent_id": id, "server": f.coll("autopilot_agents")[id]["name"], "state": st, "signed_label": nil, "pending_job": nil})
		}
		var label any
		if w := windowOf(env); w != "" {
			label = "a window"
		}
		out := map[string]any{"env": env, "approvals": 1, "protected": false, "frozen": false, "updated_by": nil, "reboot_window_label": label,
			"next_reboot_window": nil, "reboot_halted": nil, "reboot_window_servers": servers, "reboot_window_signed": signed && len(servers) > 0}
		for k, v := range s {
			out[k] = v
		}
		return 200, out
	}
	f.handle("getAutopilotSettings", func(f *fakeAPI, r req) (int, any) {
		if r.P["env"] == "nowhere" {
			return notFound()
		}
		return view(r.P["env"])
	})
	f.handle("setAutopilotSettings", func(f *fakeAPI, r req) (int, any) {
		if _, bad := r.Body["resume_reboots"]; bad {
			return 400, map[string]any{"error": "body.resume_reboots is not allowed"}
		}
		if w, ok := r.Body["reboot_window"].(map[string]any); ok {
			if _, ok := w["duration_h"]; !ok {
				return 400, map[string]any{"error": "body.reboot_window.duration_h is required"}
			}
		}
		merge(settings(r.P["env"]), r.Body, "unattended", "scope", "soak_s", "wave_size", "reboot_window")
		return view(r.P["env"])
	})
	f.handle("signAutopilotRebootWindow", func(f *fakeAPI, r req) (int, any) {
		env := r.P["env"]
		clear := r.Body["clear"] == true
		target := windowOf(env)
		if clear {
			target = ""
		} else if target == "" {
			return 409, map[string]any{"error": "no_window", "detail": "Set the reboot window first."}
		}
		ids := agents(env)
		if len(ids) == 0 {
			return 409, map[string]any{"error": "no_servers", "detail": "No server runs anything of " + env + "."}
		}
		jobs := []any{}
		unchanged, update := []any{}, []any{}
		for _, id := range ids {
			a := f.coll("autopilot_agents")[id]
			if a["old"] == true {
				update = append(update, a["name"])
				continue
			}
			if a["window"] == target {
				unchanged = append(unchanged, a["name"])
				continue
			}
			j := svcJob(f, "policy.reboot.window.set", 1, func(*fakeAPI) { a["window"] = target })
			jobs = append(jobs, map[string]any{"job_id": j, "agent_id": id, "state": "pending_approval"})
		}
		if len(jobs) == 0 {
			return 201, map[string]any{"env": env, "window": nil, "label": nil, "jobs": jobs, "unchanged": unchanged, "update_agent": update}
		}
		first := jobs[0].(map[string]any)["job_id"].(string)
		ap := svcApproval(first, "policy.reboot.window.set", "server")
		ap["class"] = "policy"
		ap["jobs"] = jobs
		return 202, ap
	})
}

func autopilotAgent(f *fakeAPI, id, name, env string, old bool) {
	f.set("autopilot_agents", id, map[string]any{"name": name, "env": env, "window": "", "old": old})
}

func autopilotWindow(f *fakeAPI, id string) string {
	a, _ := f.get("autopilot_agents", id)
	return fmt.Sprint(a["window"])
}

func autopilotConfig(f *fakeAPI, env, body string) string {
	return f.providerConfig() + fmt.Sprintf("resource \"unrent_autopilot\" \"a\" {\n  environment = %q\n%s}\n", env, body)
}

const autopilotSun = `{"days":["sun"],"duration_h":2,"start_hour":3}`

func TestAutopilotLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	autopilotFake(f)
	const res = "unrent_autopilot.a"
	const a1, a2, a3 = "agt_aaaaaaaaaaaaaaaa", "agt_bbbbbbbbbbbbbbbb", "agt_cccccccccccccccc"
	autopilotAgent(f, a1, "web-a", "production", false)
	autopilotAgent(f, a2, "web-b", "production", true) // too old to hold a signed window
	v1 := autopilotConfig(f, "production", `  unattended         = true
  scope              = "all"
  soak_seconds       = 300
  reboot_window = {
    days           = ["sun"]
    start_hour     = 3
    duration_hours = 2
  }
  sign_reboot_window = true
`)
	v2 := strings.Replace(strings.Replace(v1, `days           = ["sun"]`, `days           = ["wed", "sun"]`, 1), "start_hour     = 3", "start_hour     = 4", 1)
	signJobs := func() int { return len(svcJobsOfKind(f, "policy.reboot.window.set")) }
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			s, _ := f.get("autopilot", "production")
			if s["unattended"] != false || s["scope"] != "security" || s["soak_s"] != float64(600) || s["wave_size"] != float64(2) || s["reboot_window"] != nil {
				t.Errorf("destroy left %v", s)
			}
			// sign_reboot_window: the signed window is removed from the servers, held for approval like signing it.
			for _, id := range []string{a1, a3} {
				if w := autopilotWindow(f, id); w != "" {
					t.Errorf("destroy left %s holding %s", id, w)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "production"),
					resource.TestCheckResourceAttr(res, "unattended", "true"),
					resource.TestCheckResourceAttr(res, "wave_size", "2"),
					resource.TestCheckResourceAttr(res, "reboot_window.start_hour", "3"),
					resource.TestCheckResourceAttr(res, "sign_reboot_window", "true"),
					resource.TestCheckResourceAttr(res, "servers.#", "2"),
					resource.TestCheckResourceAttr(res, "servers.0.state", "signed"),
					resource.TestCheckResourceAttr(res, "servers.1.state", "update_agent"),
					resource.TestCheckResourceAttr(res, "reboot_window_signed", "false"),
					func(*terraform.State) error {
						// One policy job (the old agent is skipped), held, waited for until approved and done.
						js := svcJobsOfKind(f, "policy.reboot.window.set")
						if len(js) != 1 || js[0]["polls"].(int) < 2 {
							t.Errorf("the signing job was not waited for: %v", js)
						}
						if w := autopilotWindow(f, a1); w != autopilotSun {
							t.Errorf("web-a holds %q", w)
						}
						return nil
					},
				),
			},
			// A server joins the environment: it reads back as unsigned, so the plan signs again (only that server).
			{
				PreConfig: func() { autopilotAgent(f, a3, "web-c", "production", false) },
				Config:    v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "servers.#", "3"),
					func(*terraform.State) error {
						if n := signJobs(); n != 2 {
							t.Errorf("policy jobs after a server joined: %d, want 2", n)
						}
						if w := autopilotWindow(f, a3); w != autopilotSun {
							t.Errorf("web-c holds %q", w)
						}
						return nil
					},
				),
			},
			// The window changes in place; every server that can hold it is asked again, each held for approval.
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "reboot_window.days.#", "2"),
					resource.TestCheckResourceAttr(res, "reboot_window.start_hour", "4"),
					func(*terraform.State) error {
						if n := signJobs(); n != 4 {
							t.Errorf("policy jobs after the window changed: %d, want 4", n)
						}
						s, _ := f.get("autopilot", "production")
						if w, _ := json.Marshal(s["reboot_window"]); string(w) != `{"days":["sun","wed"],"duration_h":2,"start_hour":4}` {
							t.Errorf("window sent: %s (days in week order)", w)
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateId: "production", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"sign_reboot_window"}, Config: v2},
			// Drift from the console: unattended off and the window removed; apply puts both back.
			{
				PreConfig: func() {
					s, _ := f.get("autopilot", "production")
					f.set("autopilot", "production", map[string]any{"unattended": false, "scope": s["scope"], "soak_s": s["soak_s"], "wave_size": s["wave_size"], "reboot_window": nil})
				},
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "unattended", "true"),
					func(*terraform.State) error {
						if s, _ := f.get("autopilot", "production"); s["unattended"] != true || s["reboot_window"] == nil {
							t.Errorf("drift not corrected: %v", s)
						}
						return nil
					},
				),
			},
			// Plan-time checks of the API's rules.
			{Config: strings.Replace(v2, "start_hour     = 4", "start_hour     = 24", 1), ExpectError: regexp.MustCompile(`start_hour`)},
			{Config: strings.Replace(v2, `["wed", "sun"]`, `["someday"]`, 1), ExpectError: regexp.MustCompile(`days`)},
			{Config: strings.Replace(v2, `scope              = "all"`, `scope              = "some"`, 1), ExpectError: regexp.MustCompile(`scope`)},
			{Config: v2},
		},
	})
}

// An environment with no server yet: signing has nothing to do (409 no_servers is not an error); setting the window
// without signing asks for no policy job; destroy without sign_reboot_window clears nothing on servers.
func TestAutopilotNoServersAndUnsigned(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	autopilotFake(f)
	const res = "unrent_autopilot.a"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := svcCalls(f, "signAutopilotRebootWindow"); n != 1 {
				t.Errorf("signAutopilotRebootWindow calls: %d, want 1 (the signed step only)", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: autopilotConfig(f, "staging", "  reboot_window = {\n    days = [\"sat\"]\n    start_hour = 1\n    duration_hours = 1\n  }\n"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "sign_reboot_window", "false"),
					resource.TestCheckResourceAttr(res, "servers.#", "0"),
					func(*terraform.State) error {
						if n := svcCalls(f, "signAutopilotRebootWindow"); n != 0 {
							t.Errorf("signed without sign_reboot_window: %d", n)
						}
						return nil
					},
				),
			},
			{
				Config: autopilotConfig(f, "staging", "  reboot_window = {\n    days = [\"sat\"]\n    start_hour = 1\n    duration_hours = 1\n  }\n  sign_reboot_window = true\n"),
				Check:  resource.TestCheckResourceAttr(res, "sign_reboot_window", "true"),
			},
			{Config: autopilotConfig(f, "staging", "")},
		},
	})
}
