package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_sso, unrent_sso_connection and the ephemeral unrent_scim_token through
// OpenTofu against the fake API. The fake keeps the API's rules that matter to the provider: a domain is verified
// only when its TXT record is there, enforcement needs a verified domain, an enabled tested connection and a
// break-glass owner, a connection is enabled only after a (browser) test with its current settings, a change to how
// sign-in works turns it off, and SCIM keeps only a token's hash.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const ssoTXT = "unrent-verify=fakeorgtoken"

type ssoFakeState struct {
	dns map[string]bool
}

func ssoFake(f *fakeAPI) *ssoFakeState {
	st := &ssoFakeState{dns: map[string]bool{}}
	settings := map[string]any{"enforced": false, "jit": true, "default_role": "viewer", "role_mappings": []any{}, "project_mappings": []any{}}
	f.coll("sso")["settings"] = settings
	f.coll("sso")["breakglass"] = map[string]any{"users": []any{}}
	domains := f.coll("ssoDomains")
	conns := f.coll("ssoConnections")
	scim := f.coll("scimTokens")
	scimView := func() map[string]any {
		toks := []any{}
		on := false
		for id, t := range scim {
			toks = append(toks, map[string]any{"id": id, "hint": t["hint"], "revoked_at": t["revoked_at"]})
			on = on || t["revoked_at"] == nil
		}
		return map[string]any{"base_url": "https://api.unrent.dev/scim/v2/" + fakeOrg, "enabled": on, "tokens": toks}
	}
	connView := func(c map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range c {
			if !strings.HasPrefix(k, "_") {
				out[k] = v
			}
		}
		out["tested"] = c["_tested"] == c["version"]
		out["sp"] = map[string]any{"redirect_uri": "https://app.unrent.dev/api/auth/sso/oidc/" + c["id"].(string) + "/callback"}
		return map[string]any{"connection": out}
	}
	f.handle("getSso", func(f *fakeAPI, r req) (int, any) {
		ds := []any{}
		for d, v := range domains {
			ds = append(ds, map[string]any{"domain": d, "verified": v["verified"], "record": map[string]any{"type": "TXT", "name": "_unrent-challenge." + d, "value": ssoTXT}})
		}
		bg := []any{}
		for _, u := range f.coll("sso")["breakglass"]["users"].([]any) {
			bg = append(bg, map[string]any{"user_id": u, "name": "Owner", "has_passkey": true})
		}
		ids := []any{}
		for id := range conns {
			ids = append(ids, id)
		}
		return 200, map[string]any{"sso": map[string]any{"settings": settings, "domains": ds, "breakglass": bg, "connections": ids, "scim": scimView()}}
	})
	f.handle("updateSsoSettings", func(f *fakeAPI, r req) (int, any) {
		merge(settings, r.Body, "jit", "default_role", "role_mappings", "project_mappings")
		return 200, map[string]any{"settings": settings}
	})
	f.handle("setSsoEnforcement", func(f *fakeAPI, r req) (int, any) {
		if r.Body["enforced"] == true {
			ok := false
			for _, d := range domains {
				ok = ok || d["verified"] == true
			}
			if !ok {
				return 409, map[string]any{"error": "verify an email domain first"}
			}
			ok = false
			for _, c := range conns {
				ok = ok || (c["enabled"] == true && c["_tested"] == c["version"])
			}
			if !ok {
				return 409, map[string]any{"error": "enable a connection and pass a test sign-in with its current settings first"}
			}
			if len(f.coll("sso")["breakglass"]["users"].([]any)) == 0 {
				return 409, map[string]any{"error": "name at least one break-glass owner who has a passkey first"}
			}
		}
		settings["enforced"] = r.Body["enforced"]
		return 200, map[string]any{"enforced": r.Body["enforced"]}
	})
	f.handle("setSsoBreakglass", func(f *fakeAPI, r req) (int, any) {
		f.coll("sso")["breakglass"]["users"] = r.Body["users"]
		return 200, map[string]any{"breakglass": r.Body["users"]}
	})
	f.handle("addSsoDomain", func(f *fakeAPI, r req) (int, any) {
		d := r.Body["domain"].(string)
		if _, ok := domains[d]; ok {
			return 409, map[string]any{"error": d + " is already added"}
		}
		domains[d] = map[string]any{"verified": false}
		return 201, map[string]any{"domain": d, "record": map[string]any{"type": "TXT", "name": "_unrent-challenge." + d, "value": ssoTXT}}
	})
	f.handle("verifySsoDomain", func(f *fakeAPI, r req) (int, any) {
		d, ok := domains[r.P["domain"]]
		if !ok {
			return notFound()
		}
		d["verified"] = d["verified"] == true || st.dns[r.P["domain"]]
		return 200, map[string]any{"domain": r.P["domain"], "verified": d["verified"]}
	})
	f.handle("deleteSsoDomain", func(f *fakeAPI, r req) (int, any) {
		if _, ok := domains[r.P["domain"]]; !ok {
			return notFound()
		}
		if settings["enforced"] == true {
			return 409, map[string]any{"error": "turn enforcement off before removing the last verified domain"}
		}
		delete(domains, r.P["domain"])
		return 200, map[string]any{"removed": r.P["domain"]}
	})
	cfgKeys := []string{"issuer", "client_id", "auth", "scopes", "email_claim", "name_claim", "groups_claim"}
	f.handle("createSsoConnection", func(f *fakeAPI, r req) (int, any) {
		f.seq++
		id := fmt.Sprintf("ssoc_%020d", f.seq)
		cfg := map[string]any{"auth": "client_secret_basic", "scopes": []any{"openid", "email", "profile"}, "email_claim": "email", "name_claim": "name", "groups_claim": "groups"}
		merge(cfg, r.Body, cfgKeys...)
		c := map[string]any{"id": id, "protocol": r.Body["protocol"], "idp": r.Body["idp"], "name": r.Body["name"], "enabled": false, "version": 1.0, "has_secret": r.Body["client_secret"] != nil, "config": cfg, "_secret": r.Body["client_secret"], "_tested": 0.0}
		conns[id] = c
		return 201, connView(c)
	})
	f.handle("getSsoConnection", func(f *fakeAPI, r req) (int, any) {
		c, ok := conns[r.P["connection"]]
		if !ok {
			return notFound()
		}
		return 200, connView(c)
	})
	f.handle("updateSsoConnection", func(f *fakeAPI, r req) (int, any) {
		c, ok := conns[r.P["connection"]]
		if !ok {
			return notFound()
		}
		cfg := c["config"].(map[string]any)
		before := fmt.Sprint(cfg, c["_secret"])
		merge(cfg, r.Body, cfgKeys...)
		if s, ok := r.Body["client_secret"]; ok {
			c["_secret"] = s
		}
		if n, ok := r.Body["name"]; ok {
			c["name"] = n
		}
		if fmt.Sprint(cfg, c["_secret"]) != before {
			c["version"] = c["version"].(float64) + 1
			c["enabled"] = false
		}
		if e, ok := r.Body["enabled"]; ok {
			if e == true && c["_tested"] != c["version"] {
				return 409, map[string]any{"error": "pass a test sign-in with these settings before enabling the connection"}
			}
			c["enabled"] = e
		}
		return 200, connView(c)
	})
	f.handle("deleteSsoConnection", func(f *fakeAPI, r req) (int, any) {
		if _, ok := conns[r.P["connection"]]; !ok {
			return notFound()
		}
		delete(conns, r.P["connection"])
		return 200, map[string]any{"removed": r.P["connection"]}
	})
	f.handle("setScimToken", func(f *fakeAPI, r req) (int, any) {
		tok := r.Body["token"].(string)
		if !ssoScimTokenRe.MatchString(tok) {
			return 400, map[string]any{"error": "token"}
		}
		if rep, ok := r.Body["replaces"].(string); ok {
			if t, ok := scim[rep]; ok {
				t["revoked_at"] = 1.0
			}
		}
		f.seq++
		id := fmt.Sprintf("scim_%020d", f.seq)
		h := sha256.Sum256([]byte(tok))
		scim[id] = map[string]any{"hash": hex.EncodeToString(h[:]), "hint": tok[len(tok)-4:], "revoked_at": nil}
		return 201, map[string]any{"id": id, "base_url": "https://api.unrent.dev/scim/v2/" + fakeOrg}
	})
	f.handle("revokeScimToken", func(f *fakeAPI, r req) (int, any) {
		t, ok := scim[r.P["scimtoken"]]
		if !ok || t["revoked_at"] != nil {
			return notFound()
		}
		t["revoked_at"] = 1.0
		return 200, map[string]any{"revoked": r.P["scimtoken"]}
	})
	f.handle("disableScim", func(f *fakeAPI, r req) (int, any) {
		out := []any{}
		for id, t := range scim {
			if t["revoked_at"] == nil {
				t["revoked_at"] = 1.0
				out = append(out, id)
			}
		}
		return 200, map[string]any{"revoked": out}
	})
	return st
}

// ssoPassTest is an owner's test sign-in in a browser, with the connection's current settings.
func ssoPassTest(f *fakeAPI) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.coll("ssoConnections") {
		c["_tested"] = c["version"]
	}
}

func ssoLiveTokens(f *fakeAPI) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for id, t := range f.coll("scimTokens") {
		if t["revoked_at"] == nil {
			out = append(out, id)
		}
	}
	return out
}

func TestSsoConnectionLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ssoFake(f)
	bodies := orgRecordBodies(f)
	const secret1, secret2 = "oidc-client-secret-one-0123456789", "oidc-client-secret-two-9876543210"
	const res = "unrent_sso_connection.okta"
	cfg := func(clientID, secret, version string, enabled bool) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_sso_connection" "okta" {
  protocol              = "oidc"
  idp                   = "okta"
  name                  = "Okta"
  issuer                = "https://acme.okta.com"
  client_id             = %q
  client_secret_wo      = %q
  client_secret_version = %q
  enabled               = %t
}
`, clientID, secret, version, enabled)
	}
	noSecret := func(st *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if (strings.Contains(b, secret1) || strings.Contains(b, secret2)) && !strings.HasPrefix(b, "createSsoConnection ") && !strings.HasPrefix(b, "updateSsoConnection ") {
				t.Errorf("a request other than create or update carried the client secret: %s", b)
			}
		}
		for _, r := range st.RootModule().Resources {
			for k, v := range r.Primary.Attributes {
				if strings.Contains(v, secret1) || strings.Contains(v, secret2) {
					t.Errorf("state %s.%s holds the client secret", r.Type, k)
				}
			}
		}
		return nil
	}
	held := func(want string) resource.TestCheckFunc {
		return func(st *terraform.State) error {
			c, _ := f.get("ssoConnections", st.RootModule().Resources[res].Primary.ID)
			if c["_secret"] != want {
				t.Errorf("the API holds secret %v, want %s", c["_secret"], want)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("ssoConnections"); n != 0 {
				t.Errorf("destroy left %d connections", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// A new connection cannot be enabled: no test sign-in can have passed yet.
			{Config: cfg("client-1", secret1, "1", true), ExpectError: regexp.MustCompile(`starts disabled`)},
			// Added disabled.
			{
				Config: cfg("client-1", secret1, "1", false),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^ssoc_[0-9a-z]{20}$`)),
					resource.TestCheckResourceAttr(res, "enabled", "false"),
					resource.TestCheckResourceAttr(res, "tested", "false"),
					resource.TestCheckResourceAttr(res, "auth", "client_secret_basic"),
					resource.TestCheckResourceAttr(res, "scopes.0", "openid"),
					resource.TestCheckResourceAttr(res, "version", "1"),
					resource.TestMatchResourceAttr(res, "redirect_uri", regexp.MustCompile(`/callback$`)),
					resource.TestCheckNoResourceAttr(res, "client_secret_wo"),
					held(secret1), noSecret,
				),
			},
			// Enabling before the test sign-in: the API refuses, the apply says what a person must do.
			{Config: cfg("client-1", secret1, "1", true), ExpectError: regexp.MustCompile(`(?s)needs a test sign-in.*Single sign-on`)},
			// An owner tests it in a browser; now it enables, in place.
			{
				PreConfig: func() { ssoPassTest(f) },
				Config:    cfg("client-1", secret1, "1", true),
				Check:     resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "enabled", "true"), resource.TestCheckResourceAttr(res, "tested", "true"), noSecret),
			},
			{Config: cfg("client-1", secret1, "1", true), PlanOnly: true},
			// A new secret (client_secret_version): sent once, a new version, off until tested again.
			{
				Config:           cfg("client-1", secret2, "2", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check:            resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "version", "2"), resource.TestCheckResourceAttr(res, "enabled", "false"), held(secret2), noSecret),
			},
			// The secret is not sent again while its version stays.
			{Config: cfg("client-1", "ignored-secret-xxxxxxxxxxxxxxxx", "2", false), Check: held(secret2)},
			// Changed in the console (another client id): the plan puts it back.
			{
				PreConfig: func() {
					f.mu.Lock()
					for _, c := range f.coll("ssoConnections") {
						c["config"].(map[string]any)["client_id"] = "console-client"
					}
					f.mu.Unlock()
				},
				Config: cfg("client-1", "ignored-secret-xxxxxxxxxxxxxxxx", "2", false), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg("client-1", "ignored-secret-xxxxxxxxxxxxxxxx", "2", false), Check: resource.TestCheckResourceAttr(res, "client_id", "client-1")},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"client_secret_version"}},
			{ResourceName: res, ImportState: true, ImportStateId: "okta", ExpectError: regexp.MustCompile(`expected ssoc_`)},
		},
	})
}

func TestSsoConnectionRefusedAtPlanTime(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ssoFake(f)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: f.providerConfig() + "resource \"unrent_sso_connection\" \"x\" {\n  protocol = \"oidc\"\n  idp = \"okta\"\n  name = \"x\"\n  issuer = \"https://i.example\"\n}\n", ExpectError: regexp.MustCompile(`client_id is required`)},
			{Config: f.providerConfig() + "resource \"unrent_sso_connection\" \"x\" {\n  protocol = \"saml\"\n  idp = \"okta\"\n  name = \"x\"\n  issuer = \"https://i.example\"\n  idp_entity_id = \"e\"\n  sso_url = \"https://i.example/sso\"\n  certs = [\"pem\"]\n}\n", ExpectError: regexp.MustCompile(`issuer is for oidc`)},
			{Config: f.providerConfig() + "resource \"unrent_sso_connection\" \"x\" {\n  protocol = \"oidc\"\n  idp = \"okta\"\n  name = \"x\"\n  issuer = \"https://i.example\"\n  client_id = \"c\"\n  scopes = [\"email\"]\n}\n", ExpectError: regexp.MustCompile(`start with openid`)},
		},
	})
	if f.count("ssoConnections") != 0 {
		t.Error("a refused configuration created a connection")
	}
}

func TestSsoLifecycleWithScimToken(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	st := ssoFake(f)
	bodies := orgRecordBodies(f)
	const res = "unrent_sso.this"
	cfg := func(domains, enforced, scimVersion string, scimOn bool, connOn ...bool) string {
		if len(connOn) == 0 {
			connOn = []bool{true}
		}
		return f.providerConfig() + fmt.Sprintf(`
ephemeral "unrent_scim_token" "idp" {}

resource "unrent_sso_connection" "okta" {
  protocol  = "oidc"
  idp       = "okta"
  name      = "Okta"
  issuer    = "https://acme.okta.com"
  client_id = "c"
  auth      = "none"
  enabled   = %t
}

resource "unrent_sso" "this" {
  domains              = [%s]
  enforced             = %s
  breakglass_owner_ids = ["usr_own00000000000000001"]
  jit                  = false
  default_role         = "developer"
  role_mappings        = [{ group = "eng", role = "developer" }]
  scim_enabled         = %t
  scim_token_wo        = %s
  scim_version         = %q
  depends_on           = [unrent_sso_connection.okta]
}
`, connOn[0], domains, enforced, scimOn, map[bool]string{true: "ephemeral.unrent_scim_token.idp.token", false: "null"}[scimOn], scimVersion)
	}
	var tokens []string
	sent := func(*terraform.State) error {
		tokens = nil
		for _, b := range orgBodies(f, bodies) {
			for _, m := range regexp.MustCompile(`unr_scim_[A-Za-z0-9_-]{43}`).FindAllString(b, -1) {
				if !strings.HasPrefix(b, "setScimToken ") {
					t.Errorf("a request other than setScimToken carried a SCIM token: %s", b)
				}
				tokens = append(tokens, m)
			}
		}
		return nil
	}
	noToken := func(s *terraform.State) error {
		for _, r := range s.RootModule().Resources {
			for k, v := range r.Primary.Attributes {
				if strings.Contains(v, "unr_scim_") {
					t.Errorf("state %s.%s holds a SCIM token", r.Type, k)
				}
			}
		}
		return sent(s)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("ssoDomains"); n != 0 {
				t.Errorf("destroy left %d domains", n)
			}
			if live := ssoLiveTokens(f); len(live) != 0 {
				t.Errorf("destroy left SCIM tokens %v", live)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Domains claimed (not verified yet: no TXT record), settings, break-glass and SCIM on with a token made
			// here; enforcement off for now.
			{
				Config: cfg(`"acme.test"`, "false", "1", true, false),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", fakeOrg),
					resource.TestCheckResourceAttr(res, "domains.#", "1"),
					resource.TestCheckResourceAttr(res, "verified_domains.#", "0"),
					resource.TestCheckResourceAttr(res, "verification_txt_value", ssoTXT),
					resource.TestCheckResourceAttr(res, "jit", "false"),
					resource.TestCheckResourceAttr(res, "default_role", "developer"),
					resource.TestCheckResourceAttr(res, "role_mappings.0.group", "eng"),
					resource.TestCheckResourceAttr(res, "scim_enabled", "true"),
					resource.TestMatchResourceAttr(res, "scim_credential_id", regexp.MustCompile(`^scim_`)),
					resource.TestCheckNoResourceAttr(res, "scim_token_wo"),
					noToken,
					func(*terraform.State) error {
						if len(tokens) != 1 {
							t.Fatalf("SCIM tokens sent: %d", len(tokens))
						}
						h := sha256.Sum256([]byte(tokens[0]))
						f.mu.Lock()
						defer f.mu.Unlock()
						for _, tok := range f.coll("scimTokens") {
							if tok["hash"] == hex.EncodeToString(h[:]) {
								return nil
							}
						}
						t.Error("the API does not hold the hash of the token that was sent")
						return nil
					},
				),
			},
			// The browser test passed (the connection enables), the TXT record is published: enforcement on.
			{
				PreConfig: func() { ssoPassTest(f); st.dns["acme.test"] = true },
				Config:    cfg(`"acme.test"`, "true", "1", true),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "enforced", "true"),
					resource.TestCheckResourceAttr(res, "verified_domains.0", "acme.test"),
					noToken,
					func(*terraform.State) error {
						if len(tokens) != 1 {
							t.Errorf("the SCIM token was sent again without a new scim_version (%d sends)", len(tokens))
						}
						return nil
					},
				),
			},
			{Config: cfg(`"acme.test"`, "true", "1", true), PlanOnly: true},
			// Rotation: a new version sends a new token and revokes the one this resource set before.
			{
				Config: cfg(`"acme.test"`, "true", "2", true),
				Check: resource.ComposeTestCheckFunc(noToken, func(*terraform.State) error {
					if len(tokens) != 2 || tokens[0] == tokens[1] {
						t.Errorf("rotation sent %v", len(tokens))
					}
					if live := ssoLiveTokens(f); len(live) != 1 {
						t.Errorf("live SCIM tokens after rotation: %v", live)
					}
					return nil
				}),
			},
			// Enforcement off, a second domain, SCIM off.
			{
				Config: cfg(`"acme.test", "other.test"`, "false", "2", false),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "enforced", "false"),
					resource.TestCheckResourceAttr(res, "domains.#", "2"),
					resource.TestCheckResourceAttr(res, "scim_enabled", "false"),
					resource.TestCheckNoResourceAttr(res, "scim_credential_id"),
					func(*terraform.State) error {
						if live := ssoLiveTokens(f); len(live) != 0 {
							t.Errorf("SCIM off left %v", live)
						}
						return nil
					},
				),
			},
			// Changed in the console (enforcement turned on): the plan puts it back.
			{
				PreConfig: func() { f.mu.Lock(); f.coll("sso")["settings"]["enforced"] = true; f.mu.Unlock() },
				Config:    cfg(`"acme.test", "other.test"`, "false", "2", false), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg(`"acme.test", "other.test"`, "false", "2", false), Check: resource.TestCheckResourceAttr(res, "enforced", "false")},
			{ResourceName: res, ImportState: true, ImportStateId: "sso", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"scim_version", "scim_credential_id"}},
			{ResourceName: res, ImportState: true, ImportStateId: "org_other", ExpectError: regexp.MustCompile(`expected sso`)},
		},
	})
}

func TestSsoEnforcementRefusalsSurface(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ssoFake(f)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			// Nothing verified or tested: the API says what is missing; the provider does not try to work around it.
			{Config: f.providerConfig() + "resource \"unrent_sso\" \"x\" {\n  domains = [\"acme.test\"]\n  enforced = true\n}\n", ExpectError: regexp.MustCompile(`verify an email domain first`)},
			{Config: f.providerConfig() + "resource \"unrent_sso\" \"x\" {\n  scim_enabled = true\n}\n", ExpectError: regexp.MustCompile(`SCIM needs a token`)},
			{Config: f.providerConfig() + "resource \"unrent_sso\" \"x\" {\n  scim_enabled = true\n  scim_token_wo = \"unr_scim_short\"\n}\n", ExpectError: regexp.MustCompile(`unrent_scim_token`)},
		},
	})
}
