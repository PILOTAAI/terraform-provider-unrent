package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// rulesFake: GET/PUT /domains/{host}/rules over the domains of svcFakeDomains. The domain's service runs on the
// servers in *servers (each with an age identity); a PUT whose basic auth password is not sealed to exactly them is
// refused as the API refuses it, and the fake opens each sealed copy with that server's identity.
type rulesFake struct {
	servers []string
	idents  map[string]*age.X25519Identity
	// opened: the password each server opened from the last PUT.
	opened map[string]string
}

func newRulesFake(t *testing.T, f *fakeAPI, agents ...string) *rulesFake {
	t.Helper()
	svcFakeDomains(f)
	rf := &rulesFake{servers: agents, idents: map[string]*age.X25519Identity{}, opened: map[string]string{}}
	for _, a := range []string{"agt_00000000000000000001", "agt_00000000000000000002"} {
		id, err := age.GenerateX25519Identity()
		if err != nil {
			t.Fatal(err)
		}
		rf.idents[a] = id
	}
	f.handle("getDomainRules", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("svc_domains")[r.P["host"]]
		if !ok {
			return notFound()
		}
		rules, via := map[string]any{}, "direct"
		if st, ok := f.coll("rules")[r.P["host"]]; ok {
			rules, via = st["rules"].(map[string]any), st["via"].(string)
		}
		servers := []any{}
		for _, a := range rf.servers {
			servers = append(servers, map[string]any{"agent_id": a, "recipient": rf.idents[a].Recipient().String(), "recipient_attestation": attested(a, rf.idents[a].Recipient().String()), "capable": true})
		}
		return 200, map[string]any{"host": r.P["host"], "env": d["env"], "service": d["service"], "rules": rules, "via": via, "servers": servers}
	})
	f.handle("setDomainRules", func(f *fakeAPI, r req) (int, any) {
		host := r.P["host"]
		if _, ok := f.coll("svc_domains")[host]; !ok {
			return notFound()
		}
		rules := map[string]any{}
		for k, v := range r.Body {
			if k != "via" && k != "basic_auth" {
				rules[k] = v
			}
		}
		if ba, ok := r.Body["basic_auth"].(map[string]any); ok {
			pw, _ := ba["password"].(map[string]any)
			var sealed []string
			for a := range pw {
				sealed = append(sealed, a)
			}
			sort.Strings(sealed)
			want := append([]string{}, rf.servers...)
			sort.Strings(want)
			if strings.Join(sealed, ",") != strings.Join(want, ",") {
				return 400, map[string]any{"error": "basic_auth: seal the password to every server of the service, and only to them"}
			}
			rf.opened = map[string]string{}
			for a, ct := range pw {
				rd, err := age.Decrypt(armor.NewReader(strings.NewReader(ct.(string))), rf.idents[a])
				if err != nil {
					return 400, map[string]any{"error": "basic_auth: " + err.Error()}
				}
				b, _ := io.ReadAll(rd)
				rf.opened[a] = string(b)
			}
			rules["basic_auth"] = map[string]any{"username": ba["username"], "sealed_for": sealed}
		}
		// The API stores what it was sent, with a redirect's default status.
		if rs, ok := rules["redirects"].([]any); ok {
			for _, x := range rs {
				if m := x.(map[string]any); m["status"] == nil {
					m["status"] = 308
				}
			}
		}
		via, _ := r.Body["via"].(string)
		if via == "" {
			via = "direct"
		}
		if len(rules) == 0 && via == "direct" {
			delete(f.coll("rules"), host)
		} else {
			f.coll("rules")[host] = map[string]any{"rules": rules, "via": via}
		}
		return 201, map[string]any{"host": host, "rules": rules, "via": via, "jobs": []string{svcJob(f, "ingress.update", 0, nil)}}
	})
	return rf
}

func rulesConfig(f *fakeAPI, body string) string {
	return f.providerConfig() + `resource "unrent_domain" "app" {
  host        = "app.example.com"
  environment = "production"
  service     = "web"
}

resource "unrent_domain_rules" "app" {
  host = unrent_domain.app.host
` + body + "}\n"
}

func TestDomainRulesLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a1, a2 := "agt_00000000000000000001", "agt_00000000000000000002"
	rf := newRulesFake(t, f, a1)
	bodies := orgRecordBodies(f)
	const res = "unrent_domain_rules.app"
	const pw1, pw2 = "correct-horse-battery-1", "staple-ostrich-wombat-2"
	first := fmt.Sprintf(`  redirects = [{ path = "/old/*", to = "/new", append_uri = true }, { path = "/docs", to = "https://docs.example.com/", status = 301 }]
  set_headers    = { "X-Frame-Options" = "DENY" }
  delete_headers = ["Server"]
  basic_auth_username         = "alice"
  basic_auth_password_wo      = %q
  basic_auth_version = "1"
  forward_auth = { service = "auth", port = 9091, uri = "/api/verify", copy_headers = ["Remote-User"] }
`, pw1)
	second := fmt.Sprintf(`  set_headers    = { "X-Frame-Options" = "SAMEORIGIN", "X-Robots-Tag" = "noindex" }
  basic_auth_username         = "alice"
  basic_auth_password_wo      = %q
  basic_auth_version = "2"
  rate_limit = { requests = 100, window_seconds = 60, burst = 20 }
`, pw2)
	stored := func() map[string]any {
		st, _ := f.get("rules", "app.example.com")
		if st == nil {
			return nil
		}
		return st["rules"].(map[string]any)
	}
	noPlaintext := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			for _, p := range []string{pw1, pw2} {
				if strings.Contains(b, p) {
					t.Errorf("a plaintext password was sent: %s", b)
				}
			}
		}
		for k, v := range s.RootModule().Resources[res].Primary.Attributes {
			for _, p := range []string{pw1, pw2} {
				if strings.Contains(v, p) {
					t.Errorf("state attribute %s holds the password", k)
				}
			}
		}
		return nil
	}
	opened := func(pw string, agents ...string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(rf.opened) != len(agents) {
				t.Errorf("sealed to %v, want %v", rf.opened, agents)
			}
			for _, a := range agents {
				if rf.opened[a] != pw {
					t.Errorf("server %s opened %q, want %q", a, rf.opened[a], pw)
				}
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("rules"); n != 0 {
				t.Errorf("destroy left rules on %d hosts", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: rulesConfig(f, first),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "app.example.com"),
					resource.TestCheckResourceAttr(res, "redirects.#", "2"),
					resource.TestCheckResourceAttr(res, "redirects.0.status", "308"),
					resource.TestCheckResourceAttr(res, "redirects.0.append_uri", "true"),
					resource.TestCheckResourceAttr(res, "redirects.1.status", "301"),
					resource.TestCheckResourceAttr(res, "via", "direct"),
					resource.TestCheckResourceAttr(res, "basic_auth_sealed_for.#", "1"),
					resource.TestCheckResourceAttr(res, "basic_auth_sealed_for.0", a1),
					resource.TestCheckResourceAttr(res, "servers.0", a1),
					resource.TestCheckNoResourceAttr(res, "basic_auth_password_wo"),
					resource.TestCheckResourceAttr(res, "forward_auth.service", "auth"),
					opened(pw1, a1),
					noPlaintext,
					func(*terraform.State) error {
						r := stored()
						if fa, _ := r["forward_auth"].(map[string]any); fa["app"] != "auth" || fa["uri"] != "/api/verify" {
							t.Errorf("forward_auth sent as %v", r["forward_auth"])
						}
						if h, _ := json.Marshal(r["headers"]); string(h) != `{"delete":["Server"],"set":{"X-Frame-Options":"DENY"}}` {
							t.Errorf("headers sent as %s", h)
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"basic_auth_version"}, Config: rulesConfig(f, first)},
			{Config: rulesConfig(f, first), PlanOnly: true},
			// In place: other headers, no redirects or forward auth, a rate limit, a new password (sealed again).
			{
				Config:           rulesConfig(f, second),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr(res, "redirects.#"),
					resource.TestCheckNoResourceAttr(res, "forward_auth.service"),
					resource.TestCheckResourceAttr(res, "rate_limit.burst", "20"),
					resource.TestCheckResourceAttr(res, "set_headers.X-Robots-Tag", "noindex"),
					opened(pw2, a1),
					noPlaintext,
					func(*terraform.State) error {
						r := stored()
						if _, ok := r["redirects"]; ok {
							t.Errorf("redirects were kept: %v", r)
						}
						if _, ok := r["forward_auth"]; ok {
							t.Errorf("forward auth was kept: %v", r)
						}
						return nil
					},
				),
			},
			// The service now runs on a second server: the plan seals the password again, to both.
			{
				PreConfig:        func() { f.mu.Lock(); rf.servers = []string{a1, a2}; f.mu.Unlock() },
				Config:           rulesConfig(f, second),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "basic_auth_sealed_for.#", "2"),
					resource.TestCheckResourceAttr(res, "servers.#", "2"),
					opened(pw2, a1, a2),
				),
			},
			{Config: rulesConfig(f, second), PlanOnly: true},
			// Basic auth removed in the console: the plan puts it back.
			{
				PreConfig: func() {
					st, _ := f.get("rules", "app.example.com")
					delete(st["rules"].(map[string]any), "basic_auth")
				},
				Config:           rulesConfig(f, second),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "basic_auth_username", "alice"),
					func(*terraform.State) error {
						if ba, _ := stored()["basic_auth"].(map[string]any); ba["username"] != "alice" {
							t.Errorf("basic auth not restored: %v", stored())
						}
						return nil
					},
				),
			},
			// No basic auth, through the tunnel.
			{
				Config: rulesConfig(f, "  delete_headers = [\"Server\"]\n  via = \"tunnel\"\n"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "via", "tunnel"),
					resource.TestCheckNoResourceAttr(res, "basic_auth_username"),
					resource.TestCheckResourceAttr(res, "basic_auth_sealed_for.#", "0"),
					func(*terraform.State) error {
						if _, ok := stored()["basic_auth"]; ok {
							t.Errorf("basic auth was kept: %v", stored())
						}
						return nil
					},
				),
			},
		},
	})
}

func TestDomainRulesRefusesAPasswordWithoutAUser(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	newRulesFake(t, f, "agt_00000000000000000001")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: rulesConfig(f, "  basic_auth_password_wo = \"x\"\n"), ExpectError: regexpMust(`basic_auth_username`), PlanOnly: true},
			{Config: rulesConfig(f, "  redirect_to = \"example.com\"\n  set_headers = { A = \"b\" }\n  redirects = [{ path = \"/a\", to = \"/b\" }]\n"), ExpectError: regexpMust(`redirect_to`), PlanOnly: true},
		},
	})
}
