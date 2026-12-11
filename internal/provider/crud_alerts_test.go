package provider

// P22 C (docs/terraform-v2.md §3.C): unrent_alert_webhook and unrent_alert_mute through OpenTofu against the fake API.

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// alertsFake: webhooks keep their URL and secret inside (as the Org DO keeps them, encrypted) and answer only the
// masked URL; a mute is 404 once it has ended, as the API's.
func alertsFake(f *fakeAPI) {
	view := func(w map[string]any) map[string]any {
		u := w["_url"].(string)
		return map[string]any{"webhook": map[string]any{"id": w["id"], "url": u[:strings.Index(u[8:], "/")+8] + "/…" + u[len(u)-4:], "alerts": w["alerts"], "subprocessors": w["subprocessors"], "created_at": 1, "last": nil}}
	}
	f.handle("createAlertWebhook", func(f *fakeAPI, r req) (int, any) {
		if r.Body["alerts"] == false && r.Body["subprocessors"] == false {
			return 400, map[string]any{"error": "a webhook takes at least one event"}
		}
		w := map[string]any{"id": fmt.Sprintf("whk_%020x", f.seq+1), "_url": r.Body["url"], "_secret": r.Body["secret"], "alerts": r.Body["alerts"], "subprocessors": r.Body["subprocessors"]}
		f.seq++
		f.coll("alertWebhooks")[w["id"].(string)] = w
		return 201, view(w)
	})
	f.handle("getAlertWebhook", func(f *fakeAPI, r req) (int, any) {
		w, ok := f.coll("alertWebhooks")[r.P["webhook"]]
		if !ok {
			return notFound()
		}
		return 200, view(w)
	})
	f.handle("updateAlertWebhook", func(f *fakeAPI, r req) (int, any) {
		w, ok := f.coll("alertWebhooks")[r.P["webhook"]]
		if !ok {
			return notFound()
		}
		for k, v := range map[string]string{"url": "_url", "secret": "_secret", "alerts": "alerts", "subprocessors": "subprocessors"} {
			if x, ok := r.Body[k]; ok {
				w[v] = x
			}
		}
		return 200, view(w)
	})
	f.handle("deleteAlertWebhook", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("alertWebhooks")[r.P["webhook"]]; !ok {
			return notFound()
		}
		delete(f.coll("alertWebhooks"), r.P["webhook"])
		return 200, map[string]any{"ok": true}
	})

	muteOut := func(m map[string]any) map[string]any {
		return map[string]any{"mute": map[string]any{"id": m["id"], "rule": m["rule"], "agent_id": m["agent_id"], "until": m["until"]}}
	}
	active := func(f *fakeAPI, id string) (map[string]any, bool) {
		m, ok := f.coll("alertMutes")[id]
		if !ok || m["until"].(float64) <= float64(time.Now().UnixMilli()) {
			return nil, false
		}
		return m, true
	}
	f.handle("createAlertMute", func(f *fakeAPI, r req) (int, any) {
		if _, ok := r.Body["until"].(float64); !ok {
			return 400, map[string]any{"error": "until"}
		}
		f.seq++
		m := map[string]any{"id": fmt.Sprintf("mut_%020x", f.seq), "rule": r.Body["rule"], "agent_id": r.Body["agent_id"], "until": r.Body["until"]}
		f.coll("alertMutes")[m["id"].(string)] = m
		return 201, muteOut(m)
	})
	f.handle("getAlertMute", func(f *fakeAPI, r req) (int, any) {
		m, ok := active(f, r.P["mute"])
		if !ok {
			return notFound()
		}
		return 200, muteOut(m)
	})
	f.handle("updateAlertMute", func(f *fakeAPI, r req) (int, any) {
		m, ok := active(f, r.P["mute"])
		if !ok {
			return notFound()
		}
		merge(m, r.Body, "rule", "agent_id", "until")
		return 200, muteOut(m)
	})
	f.handle("deleteAlertMute", func(f *fakeAPI, r req) (int, any) {
		if _, ok := active(f, r.P["mute"]); !ok {
			return notFound()
		}
		delete(f.coll("alertMutes"), r.P["mute"])
		return 200, map[string]any{"ok": true}
	})
}

func TestAlertWebhookLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	alertsFake(f)
	bodies := orgRecordBodies(f)
	const (
		url1, sec1 = "https://hooks.example.com/T0/B1/tokenpath1", "alert-secret-one-0123456789abcdefghijklmn"
		url2, sec2 = "https://other.example.com/hook/tokenpath2", "alert-secret-two-ZYXWVUTSRQPONMLKJIHGFEDC"
	)
	cfg := func(u, s, version, extra string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_alert_webhook" "oncall" {
  url_wo          = %q
  secret_wo       = %q
  secrets_version = %q
  %s
}
`, u, s, version, extra)
	}
	const res = "unrent_alert_webhook.oncall"
	held := func(u, s string) resource.TestCheckFunc {
		return func(st *terraform.State) error {
			id := st.RootModule().Resources[res].Primary.ID
			w, ok := f.get("alertWebhooks", id)
			if !ok {
				t.Fatalf("no webhook %s", id)
			}
			if w["_url"] != u || w["_secret"] != s {
				t.Errorf("the API holds %v / %v, want %s / %s", w["_url"], w["_secret"], u, s)
			}
			return nil
		}
	}
	// The URL and the secret go to the API only in the request that sets them (the control plane signs and sends
	// deliveries, so it needs them; nothing is sealed to a server), and never into the state.
	noPlaintext := func(st *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if (strings.Contains(b, sec1) || strings.Contains(b, sec2) || strings.Contains(b, "tokenpath")) && !strings.HasPrefix(b, "createAlertWebhook ") && !strings.HasPrefix(b, "updateAlertWebhook ") {
				t.Errorf("a request other than create or update carried the URL or secret: %s", b)
			}
		}
		for _, r := range st.RootModule().Resources {
			for k, v := range r.Primary.Attributes {
				if strings.Contains(v, sec1) || strings.Contains(v, sec2) || strings.Contains(v, "tokenpath") {
					t.Errorf("state %s.%s holds the URL or the secret", r.Type, k)
				}
			}
		}
		return nil
	}
	var firstID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("alertWebhooks"); n != 0 {
				t.Errorf("destroy left %d webhooks", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(url1, sec1, "1", ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^whk_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr(res, "url_display", "https://hooks.example.com/…ath1"),
					resource.TestCheckResourceAttr(res, "alerts", "true"),
					resource.TestCheckResourceAttr(res, "subprocessors", "false"),
					resource.TestCheckNoResourceAttr(res, "url_wo"),
					resource.TestCheckNoResourceAttr(res, "secret_wo"),
					func(st *terraform.State) error { firstID = st.RootModule().Resources[res].Primary.ID; return nil },
					held(url1, sec1), noPlaintext,
				),
			},
			{Config: cfg(url1, sec1, "1", ""), PlanOnly: true},
			// A new URL and secret (secrets_version) and the subprocessor notices: in place, the same id.
			{
				Config:           cfg(url2, sec2, "2", "subprocessors = true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "url_display", "https://other.example.com/…ath2"),
					resource.TestCheckResourceAttr(res, "subprocessors", "true"),
					func(st *terraform.State) error {
						if id := st.RootModule().Resources[res].Primary.ID; id != firstID {
							t.Errorf("the id changed: %s, was %s", id, firstID)
						}
						return nil
					},
					held(url2, sec2), noPlaintext,
				),
			},
			// Changed in the console (alerts off): the plan puts it back.
			{
				PreConfig: func() {
					f.mu.Lock()
					f.coll("alertWebhooks")[firstID]["alerts"] = false
					f.mu.Unlock()
				},
				Config: cfg(url2, sec2, "2", "subprocessors = true"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg(url2, sec2, "2", "subprocessors = true"), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "alerts", "true"), held(url2, sec2), noPlaintext)},
			// Removed in the console: planned again.
			{
				PreConfig: func() {
					f.mu.Lock()
					delete(f.coll("alertWebhooks"), firstID)
					f.mu.Unlock()
				},
				Config: cfg(url2, sec2, "2", "subprocessors = true"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg(url2, sec2, "2", "subprocessors = true"), Check: resource.ComposeTestCheckFunc(held(url2, sec2), noPlaintext)},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"secrets_version"}},
			{ResourceName: res, ImportState: true, ImportStateId: "hook-1", ExpectError: regexp.MustCompile(`expected whk_`)},
		},
	})
}

func TestAlertWebhookRefusedAtPlanTime(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	alertsFake(f)
	cfg := func(secret, extra string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_alert_webhook" "x" {
  url_wo    = "https://hooks.example.com/a"
  secret_wo = %q
  %s
}
`, secret, extra)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg("short", ""), ExpectError: regexp.MustCompile(`32 to 256 printable characters`)},
			{Config: cfg(strings.Repeat("ab", 20), ""), ExpectError: regexp.MustCompile(`at least 8 distinct`)},
			{Config: cfg("alert-secret-one-0123456789abcdefghijklmn", "alerts = false"), ExpectError: regexp.MustCompile(`at least one event`)},
		},
	})
	if f.count("alertWebhooks") != 0 {
		t.Error("a webhook was created")
	}
}

func TestAlertMuteLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	alertsFake(f)
	t.Cleanup(func() { alertMuteNow = time.Now })
	const agent = "agt_0123456789abcdef"
	at := func(d time.Duration) string {
		return time.Now().Add(d).UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	until1, until2, until3 := at(2*time.Hour), at(3*time.Hour), at(6*time.Hour)
	cfg := func(rule, until, extra string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_alert_mute" "m" {
  rule  = %q
  until = %q
  %s
}
`, rule, until, extra)
	}
	const res = "unrent_alert_mute.m"
	var firstID string
	sameID := func(st *terraform.State) error {
		if id := st.RootModule().Resources[res].Primary.ID; id != firstID {
			t.Errorf("the id changed: %s, was %s", id, firstID)
		}
		return nil
	}
	heldUntil := func(until string) resource.TestCheckFunc {
		return func(st *terraform.State) error {
			m, ok := f.get("alertMutes", st.RootModule().Resources[res].Primary.ID)
			want, _ := alertMuteMillis(until)
			if !ok || m["until"].(float64) != float64(want) {
				t.Errorf("the API's mute %v, want until %d", m, want)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			// Ended mutes stay until the API prunes them (a day later); none may still be in force.
			f.mu.Lock()
			defer f.mu.Unlock()
			for id, m := range f.coll("alertMutes") {
				if m["until"].(float64) > float64(time.Now().UnixMilli()) {
					t.Errorf("destroy left mute %s in force", id)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg("disk_usage", until1, fmt.Sprintf("server_id = %q", agent)),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^mut_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr(res, "server_id", agent),
					resource.TestCheckResourceAttr(res, "until", until1),
					resource.TestCheckResourceAttr(res, "active", "true"),
					func(st *terraform.State) error { firstID = st.RootModule().Resources[res].Primary.ID; return nil },
					heldUntil(until1),
				),
			},
			{Config: cfg("disk_usage", until1, fmt.Sprintf("server_id = %q", agent)), PlanOnly: true},
			// A later end, another rule, every server: the same mute, in place.
			{
				Config:           cfg("memory_pressure", until2, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check:            resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "rule", "memory_pressure"), resource.TestCheckNoResourceAttr(res, "server_id"), sameID, heldUntil(until2)),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true},
			// Ended in the console before its time: planned again.
			{
				PreConfig: func() {
					f.mu.Lock()
					delete(f.coll("alertMutes"), firstID)
					f.mu.Unlock()
				},
				Config: cfg("memory_pressure", until2, ""), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg("memory_pressure", until2, ""), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "active", "true"), heldUntil(until2))},
			// Its time has passed (the clock moves 4 hours on): it stays, ended, and nothing is planned.
			{
				PreConfig: func() {
					alertMuteNow = func() time.Time { return time.Now().Add(4 * time.Hour) }
					f.mu.Lock()
					for _, m := range f.coll("alertMutes") {
						m["until"] = float64(time.Now().UnixMilli() - 1)
					}
					f.mu.Unlock()
				},
				Config: cfg("memory_pressure", until2, ""),
				Check:  resource.TestCheckResourceAttr(res, "active", "false"),
			},
			{Config: cfg("memory_pressure", until2, ""), PlanOnly: true},
			// A later end: an ended mute cannot be changed, so it is replaced.
			{
				Config:           cfg("memory_pressure", until3, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionReplace)}},
				Check:            resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "active", "true"), heldUntil(until3)),
			},
			// Out of range at plan time: too soon, too far, not a time.
			{Config: cfg("memory_pressure", at(4*time.Hour+time.Minute), ""), ExpectError: regexp.MustCompile(`5 minutes to 7 days from now`)},
			{Config: cfg("memory_pressure", at(4*time.Hour+8*24*time.Hour), ""), ExpectError: regexp.MustCompile(`5 minutes to 7 days from now`)},
			{Config: cfg("memory_pressure", "tomorrow", ""), ExpectError: regexp.MustCompile(`RFC 3339`)},
			{ResourceName: res, ImportState: true, ImportStateId: "mute-1", ExpectError: regexp.MustCompile(`expected mut_`)},
			{Config: cfg("memory_pressure", until3, ""), PlanOnly: true},
		},
	})
}
