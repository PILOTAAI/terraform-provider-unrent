package provider

// P22 C: secrets (docs/terraform-v2.md §3.C): unrent_secret_source through OpenTofu against the fake API. The fake
// keeps the console's rules that matter here: a change issues a policy job per server in scope, held for approval
// (202 approval_required); a credential arrives sealed per server (the fake opens it with that server's identity, as
// the server would); without one, a change keeps the ciphertexts; a server that joined the scope has none until the
// credential is sent again.

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

type secretSourceFakeServer struct {
	id   string
	key  *age.X25519Identity
	envs []string
}

// secretSourceFake: GET/PUT/DELETE secret sources. servers is read at each call, so a test can enrol one later.
func secretSourceFake(f *fakeAPI, servers *[]secretSourceFakeServer) {
	orgFakeJobs(f)
	view := func(f *fakeAPI, name string) map[string]any {
		s := f.coll("secretSources")[name]
		cfg := s["config"].(map[string]any)
		var envs []string
		if e, ok := cfg["environments"].([]any); ok {
			for _, x := range e {
				envs = append(envs, x.(string))
			}
		}
		sort.Strings(envs)
		srv := []map[string]any{}
		for _, sv := range *servers {
			in := len(envs) == 0
			for _, e := range sv.envs {
				in = in || slices.Contains(envs, e)
			}
			_, has := f.coll("secretSourceCreds")[name+"/"+sv.id]
			state, _ := f.coll("secretSourceStates")[name+"/"+sv.id]["state"].(string)
			if state == "" {
				state = "not_set"
			}
			srv = append(srv, map[string]any{"agent_id": sv.id, "state": state, "error": nil, "has_credential": has, "in_scope": in})
		}
		out := map[string]any{"name": name, "provider": s["provider"], "label": "HashiCorp Vault / OpenBao", "host": "vault.example.com:8200", "config": cfg,
			"environments": append([]string{}, envs...), "keyless": false, "credential": nil, "servers": srv, "test": nil, "used_by": []string{}, "set_by": "usr_x", "set_at": 1}
		return out
	}
	f.handle("listSecretSources", func(f *fakeAPI, r req) (int, any) {
		srv := []map[string]any{}
		for _, sv := range *servers {
			srv = append(srv, map[string]any{"agent_id": sv.id, "name": nil, "connected": true, "recipient": sv.key.Recipient().String(), "recipient_attestation": attested(sv.id, sv.key.Recipient().String()), "environments": sv.envs})
		}
		sources := []map[string]any{}
		for n := range f.coll("secretSources") {
			sources = append(sources, view(f, n))
		}
		return 200, map[string]any{"sources": sources, "servers": srv, "environments": []string{"production", "staging"}}
	})
	f.handle("getSecretSource", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("secretSources")[r.P["source"]]; !ok {
			return notFound()
		}
		return 200, view(f, r.P["source"])
	})
	f.handle("setSecretSource", func(f *fakeAPI, r req) (int, any) {
		name := r.P["source"]
		cfg := map[string]any{"name": name}
		for k, v := range r.Body {
			if k != "credential" {
				cfg[k] = v
			}
		}
		if cfg["auth_method"] == "approle" && cfg["mount"] == nil {
			cfg["mount"] = "approle" // the module's default mount
		}
		prev, had := f.coll("secretSources")[name]
		cred, _ := r.Body["credential"].(map[string]any)
		if !had && cred == nil {
			return 400, map[string]any{"error": "credential: this secret manager needs its credential, sealed to your servers"}
		}
		opened := map[string]string{}
		if cred != nil {
			sealed, _ := cred["sealed"].(map[string]any)
			for agent, ct := range sealed {
				var key *age.X25519Identity
				for _, sv := range *servers {
					if sv.id == agent {
						key = sv.key
					}
				}
				s, _ := ct.(string)
				if key == nil || !strings.HasPrefix(s, armor.Header) {
					return 400, map[string]any{"error": "credential: must be sealed in the browser (age, armored)"}
				}
				rd, err := age.Decrypt(armor.NewReader(strings.NewReader(s)), key)
				if err != nil {
					return 400, map[string]any{"error": "credential: " + err.Error()}
				}
				b, _ := io.ReadAll(rd)
				opened[agent] = string(b)
			}
			if len(opened) == 0 {
				return 400, map[string]any{"error": "credential: sealed to no server"}
			}
		}
		pj, _ := json.Marshal(prev["config"])
		cj, _ := json.Marshal(cfg)
		changed := !had || string(pj) != string(cj)
		f.coll("secretSources")[name] = map[string]any{"provider": r.Body["provider"], "config": cfg}
		if cred != nil {
			for k := range f.coll("secretSourceCreds") {
				if strings.HasPrefix(k, name+"/") {
					delete(f.coll("secretSourceCreds"), k)
				}
			}
			for agent, plain := range opened {
				f.coll("secretSourceCreds")[name+"/"+agent] = map[string]any{"plain": plain}
			}
			f.coll("secretSourceSent")[fmt.Sprint(len(f.coll("secretSourceSent")))] = map[string]any{"servers": len(opened)}
		}
		var targets []string
		for _, sv := range *servers {
			if _, ok := f.coll("secretSourceCreds")[name+"/"+sv.id]; !ok {
				continue
			}
			st, _ := f.coll("secretSourceStates")[name+"/"+sv.id]["state"].(string)
			if !changed && cred == nil && st == "set" {
				continue
			}
			targets = append(targets, sv.id)
		}
		if len(targets) == 0 {
			return 200, map[string]any{"source": view(f, name), "issued": []any{}}
		}
		for _, a := range targets {
			f.coll("secretSourceStates")[name+"/"+a] = map[string]any{"state": "pending_approval"}
		}
		return orgStartJob(f, "policy.secretsource.set", "secret-sources/"+name, true, func() {
			for _, a := range targets {
				f.coll("secretSourceStates")[name+"/"+a] = map[string]any{"state": "set"}
			}
		})
	})
	f.handle("deleteSecretSource", func(f *fakeAPI, r req) (int, any) {
		name := r.P["source"]
		if _, ok := f.coll("secretSources")[name]; !ok {
			return notFound()
		}
		delete(f.coll("secretSources"), name)
		return 200, map[string]any{"deleted": name}
	})
}

func secretSourceOpened(f *fakeAPI, name, agent string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, _ := f.coll("secretSourceCreds")[name+"/"+agent]["plain"].(string)
	return s
}

func secretSourceSends(f *fakeAPI) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.coll("secretSourceSent"))
}

func TestSecretSourceLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	k1, _ := age.GenerateX25519Identity()
	k2, _ := age.GenerateX25519Identity()
	k3, _ := age.GenerateX25519Identity()
	const a1, a2, a3 = "agt_00000000000000000071", "agt_00000000000000000072", "agt_00000000000000000073"
	// a2 serves staging only: outside the source's scope, it never gets the credential.
	servers := []secretSourceFakeServer{{a1, k1, []string{"production"}}, {a2, k2, []string{"staging"}}}
	secretSourceFake(f, &servers)
	bodies := orgRecordBodies(f)
	const sid1, sid2 = "s3cr3t-id-one-0c9f2a", "s3cr3t-id-two-7b1e44"
	const res = "unrent_secret_source.vault"
	cfg := func(namespace, secretID, version string) string {
		ns := ""
		if namespace != "" {
			ns = fmt.Sprintf("  namespace = %q\n", namespace)
		}
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_secret_source" "vault" {
  name            = "vault"
  secret_provider = "vault"
  address         = "https://vault.example.com:8200/"
  auth_method     = "approle"
%s  environments    = ["production"]
  credential_wo   = { role_id = "role-1234", secret_id = %q }
  credential_version = %q
}
`, ns, secretID, version)
	}
	plaintextNowhere := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			for _, p := range []string{sid1, sid2} {
				if strings.Contains(b, p) {
					t.Errorf("a plaintext credential was sent: %s", b)
				}
			}
		}
		for k, v := range s.RootModule().Resources[res].Primary.Attributes {
			for _, p := range []string{sid1, sid2, "role-1234"} {
				if strings.Contains(v, p) {
					t.Errorf("state attribute %s holds the credential", k)
				}
			}
		}
		return nil
	}
	opens := func(agent, secretID string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			want := `{"role_id":"role-1234","secret_id":"` + secretID + `"}`
			if got := secretSourceOpened(f, "vault", agent); got != want {
				t.Errorf("%s opens %q, want %q", agent, got, want)
			}
			return nil
		}
	}
	woNull := []statecheck.StateCheck{statecheck.ExpectKnownValue(res, tfjsonpath.New("credential_wo"), knownvalue.Null())}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("secretSources", "vault"); ok {
				t.Error("destroy did not remove the source")
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Create: sealed to the server in scope only; the policy job is held once and the provider waits.
			{
				Config:            cfg("", sid1, "1"),
				ConfigStateChecks: woNull,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "vault"),
					resource.TestCheckResourceAttr(res, "host", "vault.example.com:8200"),
					resource.TestCheckResourceAttr(res, "address", "https://vault.example.com:8200/"),
					resource.TestCheckResourceAttr(res, "server_states."+a1, "set"),
					resource.TestCheckNoResourceAttr(res, "server_states."+a2),
					resource.TestCheckNoResourceAttr(res, "mount"),
					opens(a1, sid1),
					plaintextNowhere,
					func(*terraform.State) error {
						if got := secretSourceOpened(f, "vault", a2); got != "" {
							t.Errorf("a server outside the scope got the credential: %q", got)
						}
						calls := strings.Join(orgCalls(f), " ")
						if !strings.Contains(calls, "setSecretSource getJob getJob") {
							t.Errorf("the provider did not wait for the held job: %s", calls)
						}
						return nil
					},
				),
			},
			// A setting changes in place: a new policy job, the credential not sent again (the servers keep theirs).
			{
				Config:           cfg("team/a", sid1, "1"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "namespace", "team/a"),
					func(*terraform.State) error {
						if n := secretSourceSends(f); n != 1 {
							t.Errorf("credential sends: %d, want 1 (a setting change keeps it)", n)
						}
						return nil
					},
				),
			},
			// A new credential_version sends a new credential, sealed again.
			{
				Config:            cfg("team/a", sid2, "2"),
				ConfigStateChecks: woNull,
				Check:             resource.ComposeTestCheckFunc(opens(a1, sid2), plaintextNowhere),
			},
			{
				ResourceName: res, ImportState: true, ImportStateVerify: true, Config: cfg("team/a", sid2, "2"),
				ImportStateVerifyIgnore: []string{"credential_wo", "credential_version", "address"},
			},
			// Changed in the console: the plan shows it and apply puts the configured namespace back.
			{
				PreConfig: func() {
					s, _ := f.get("secretSources", "vault")
					s["config"].(map[string]any)["namespace"] = "console"
				},
				Config:           cfg("team/a", sid2, "2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "namespace", "team/a"),
					func(*terraform.State) error {
						s, _ := f.get("secretSources", "vault")
						if s["config"].(map[string]any)["namespace"] != "team/a" {
							t.Errorf("the console change was not corrected: %v", s["config"])
						}
						return nil
					},
				),
			},
			// A server enrolled since serves production: it has no ciphertext, so the plan sends the credential again,
			// sealed to both servers in scope.
			{
				PreConfig:        func() { servers = append(servers, secretSourceFakeServer{a3, k3, []string{"production"}}) },
				Config:           cfg("team/a", sid2, "2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					opens(a1, sid2), opens(a3, sid2), plaintextNowhere,
					resource.TestCheckResourceAttr(res, "credential_version", "2"),
					resource.TestCheckResourceAttr(res, "server_states."+a3, "set"),
				),
			},
		},
	})
}

// The credential is checked at plan time as the console checks it, before anything is sealed or sent.
func TestSecretSourceRefusedAtPlan(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	servers := []secretSourceFakeServer{}
	secretSourceFake(f, &servers)
	steps := []struct{ hcl, want string }{
		{`name = "vault"
  secret_provider = "vault"
  address = "https://v.example.com"
  auth_method = "approle"
  credential_wo = { token = "x" }`, `vault has no field "token"`},
		{`name = "vault-eu"
  secret_provider = "doppler"
  credential_wo = { token = "x" }`, `Name does not match the provider`},
		{`name = "awssm"
  secret_provider = "awssm"
  region = "eu-central-1"
  credential_wo = { access_key_id = "AKIA" }`, `awssm needs secret_access_key`},
		{`name = "gcpsm"
  secret_provider = "gcpsm"
  project = "acme-prod-123"
  credential_wo = { service_account = "{\"type\":\"user\"}" }`, `not a service account key`},
		{`name = "doppler"
  secret_provider = "doppler"`, `credential_wo required`},
		{`name = "vault"
  secret_provider = "vault"
  address = "https://v.example.com"
  auth_method = "jwt"
  role = "unrent"
  credential_wo = { token = "x" }`, `takes no credential_wo`},
	}
	for _, s := range steps {
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: protoV6Factories(),
			Steps: []resource.TestStep{{
				Config:      f.providerConfig() + "resource \"unrent_secret_source\" \"s\" {\n  " + s.hcl + "\n}\n",
				PlanOnly:    true,
				ExpectError: secretSourceErrRe(s.want),
			}},
		})
	}
	if c := orgCalls(f); slices.Contains(c, "setSecretSource") {
		t.Errorf("a refused configuration reached the API: %v", c)
	}
}

// secretSourceErrRe matches a message however the CLI wraps it.
func secretSourceErrRe(s string) *regexp.Regexp {
	return regexp.MustCompile(strings.ReplaceAll(regexp.QuoteMeta(s), " ", `\s+`))
}
