package provider

// P22 C: AI providers and the AI budget, the backup recipient and off-site targets through OpenTofu against the fake
// API: create, an empty plan, an update in place, import, drift from the console, destroy. The fake's servers open
// each sealed value with their own identity; neither a request body nor the state carries a key or a password in
// clear, and the backup identity is refused at plan time without being repeated.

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

const (
	aiBackupAgent1 = "agt_aib00000000000000001"
	aiBackupAgent2 = "agt_aib00000000000000002"
)

// aiBackupOpen opens an armored age ciphertext with a server's identity (as the server would).
func aiBackupOpen(t *testing.T, ct any, id *age.X25519Identity) string {
	t.Helper()
	s, _ := ct.(string)
	if !strings.HasPrefix(s, "-----BEGIN AGE ENCRYPTED FILE-----") {
		t.Errorf("not age armor: %.40q", s)
		return ""
	}
	rd, err := age.Decrypt(armor.NewReader(strings.NewReader(s)), id)
	if err != nil {
		t.Errorf("cannot open: %v", err)
		return ""
	}
	b, _ := io.ReadAll(rd)
	return string(b)
}

// aiBackupFakeProvider is one AI provider as the fake keeps it.
type aiBackupFakeProvider struct {
	models   map[string]any
	last4    string
	opened   map[string]string // server → the key it opened
	endpoint map[string]any
	epSet    map[string]bool
}

type aiBackupFakeAI struct {
	active    string
	monthly   float64
	perCall   float64
	providers map[string]*aiBackupFakeProvider
	servers   []string
}

func aiBackupFakeAIs(t *testing.T, f *fakeAPI, ids map[string]*age.X25519Identity) *aiBackupFakeAI {
	orgFakeJobs(f)
	ai := &aiBackupFakeAI{active: "anthropic", monthly: 2_000_000, perCall: 60_000, providers: map[string]*aiBackupFakeProvider{}, servers: []string{aiBackupAgent1}}
	for _, p := range aiProviders {
		ai.providers[p] = &aiBackupFakeProvider{opened: map[string]string{}, epSet: map[string]bool{}}
	}
	ai.providers["anthropic"].models = map[string]any{"extraction": "claude-haiku-4-5", "diagnosis": "claude-sonnet-4-5"}
	view := func() map[string]any {
		var ps []any
		for _, id := range aiProviders {
			p := ai.providers[id]
			var key any
			if p.last4 != "" {
				key = map[string]any{"last4": p.last4, "added_by": "tf", "added_at": 1}
			}
			sealed := []string{}
			for s := range p.opened {
				sealed = append(sealed, s)
			}
			sort.Strings(sealed)
			var models any
			if p.models != nil {
				models = p.models
			}
			var endpoint any
			eps := []any{}
			for _, s := range ai.servers {
				st := "not_set"
				if id == "anthropic" {
					st = "built_in"
				} else if p.epSet[s] {
					st = "set"
				}
				eps = append(eps, map[string]any{"agent_id": s, "state": st})
			}
			if id == "anthropic" {
				endpoint = map[string]any{"host": "api.anthropic.com", "built_in": true}
			} else if p.endpoint != nil {
				e := map[string]any{"host": "bedrock-runtime." + fmt.Sprint(p.endpoint["region"]) + ".amazonaws.com", "built_in": false, "allow_private": p.endpoint["allow_private"] == true}
				for _, k := range []string{"flavor", "base_url", "region", "project"} {
					if v, ok := p.endpoint[k]; ok {
						e[k] = v
					}
				}
				endpoint = e
			}
			ps = append(ps, map[string]any{"id": id, "label": id, "active": ai.active == id, "models": models, "quality": "best_effort", "key": key, "key_sealed_to": sealed, "endpoint": endpoint, "endpoint_servers": eps})
		}
		var servers []any
		for _, s := range ai.servers {
			servers = append(servers, map[string]any{"agent_id": s, "name": s, "connected": true, "recipient": ids[s].Recipient().String(), "recipient_attestation": attested(s, ids[s].Recipient().String())})
		}
		return map[string]any{"provider": ai.active, "budget": map[string]any{"monthly_tokens": ai.monthly, "per_call_tokens": ai.perCall}, "providers": ps, "servers": servers}
	}
	f.handle("getAiSettings", func(f *fakeAPI, r req) (int, any) { return 200, view() })
	f.handle("setAiBudget", func(f *fakeAPI, r req) (int, any) {
		ai.monthly, ai.perCall = r.Body["monthly_tokens"].(float64), r.Body["per_call_tokens"].(float64)
		return 200, view()
	})
	f.handle("setAiActiveProvider", func(f *fakeAPI, r req) (int, any) {
		p := r.Body["provider"].(string)
		if p != "anthropic" && ai.providers[p].models == nil {
			return 400, map[string]any{"error": "extraction_model: a model id"}
		}
		ai.active = p
		return 200, view()
	})
	f.handle("setAiProviderModels", func(f *fakeAPI, r req) (int, any) {
		ai.providers[r.P["aiprovider"]].models = map[string]any{"extraction": r.Body["extraction_model"], "diagnosis": r.Body["diagnosis_model"]}
		return 200, view()
	})
	f.handle("setAiProviderKey", func(f *fakeAPI, r req) (int, any) {
		p := ai.providers[r.P["aiprovider"]]
		sealed, _ := r.Body["sealed"].(map[string]any)
		p.opened = map[string]string{}
		for s, ct := range sealed {
			p.opened[s] = aiBackupOpen(t, ct, ids[s])
		}
		p.last4 = r.Body["last4"].(string)
		return 200, view()
	})
	f.handle("removeAiProviderKey", func(f *fakeAPI, r req) (int, any) {
		p := ai.providers[r.P["aiprovider"]]
		p.last4, p.opened = "", map[string]string{}
		return 200, view()
	})
	f.handle("setAiEndpoint", func(f *fakeAPI, r req) (int, any) {
		p := ai.providers[r.P["aiprovider"]]
		same := p.endpoint != nil && fmt.Sprint(p.endpoint) == fmt.Sprint(r.Body)
		var missing []string
		for _, s := range ai.servers {
			if !same || !p.epSet[s] {
				missing = append(missing, s)
			}
		}
		p.endpoint = r.Body
		if !same {
			p.epSet = map[string]bool{}
		}
		if len(missing) == 0 {
			return 200, view()
		}
		// One held policy job (the fake's approval answers name one job for every server).
		return orgStartJob(f, "policy.ai.endpoint.set", "ai/"+r.P["aiprovider"], true, func() {
			for _, s := range missing {
				p.epSet[s] = true
			}
		})
	})
	f.handle("removeAiEndpoint", func(f *fakeAPI, r req) (int, any) {
		p := ai.providers[r.P["aiprovider"]]
		p.endpoint, p.epSet = nil, map[string]bool{}
		return 200, view()
	})
	return ai
}

func TestAiProviderAndBudgetLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ids := map[string]*age.X25519Identity{}
	for _, a := range []string{aiBackupAgent1, aiBackupAgent2} {
		id, err := age.GenerateX25519Identity()
		if err != nil {
			t.Fatal(err)
		}
		ids[a] = id
	}
	ai := aiBackupFakeAIs(t, f, ids)
	bodies := orgRecordBodies(f)
	const (
		key1 = `{"access_key_id":"AKIAAIBACKUP00000001","secret_access_key":"aiBackupSecretOne/fake+000000000000000001"}`
		key2 = `{"access_key_id":"AKIAAIBACKUP00000002","secret_access_key":"aiBackupSecretTwo/fake+000000000000000002"}`
	)
	secrets := []string{"aiBackupSecretOne", "aiBackupSecretTwo"}
	cfg := func(diagnosis, version, key string, monthly int) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_ai_provider" "bedrock" {
  provider_id      = "bedrock"
  active           = true
  extraction_model = "eu.anthropic.claude-haiku-4-5"
  diagnosis_model  = %q
  endpoint = {
    region = "eu-central-1"
  }
  key_wo      = %q
  key_version = %q
}

resource "unrent_ai_budget" "this" {
  monthly_limit  = %d
  per_call_limit = 50000
}
`, diagnosis, key, version, monthly)
	}
	plaintextNowhere := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			for _, p := range secrets {
				if strings.Contains(b, p) {
					t.Errorf("a plaintext key was sent: %.80s", b)
				}
			}
		}
		for k, v := range s.RootModule().Resources["unrent_ai_provider.bedrock"].Primary.Attributes {
			for _, p := range secrets {
				if strings.Contains(v, p) {
					t.Errorf("state attribute %s holds the key", k)
				}
			}
		}
		return nil
	}
	opened := func(key string, servers ...string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			got := ai.providers["bedrock"].opened
			if len(got) != len(servers) {
				t.Errorf("the key is sealed to %v, want %v", got, servers)
			}
			for _, s := range servers {
				if got[s] != key {
					t.Errorf("server %s opened %.30q, want the configured key", s, got[s])
				}
			}
			return nil
		}
	}
	woNull := []statecheck.StateCheck{statecheck.ExpectKnownValue("unrent_ai_provider.bedrock", tfjsonpath.New("key_wo"), knownvalue.Null())}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			p := ai.providers["bedrock"]
			if p.last4 != "" || len(p.opened) != 0 || p.endpoint != nil || ai.active != "anthropic" {
				t.Errorf("destroy left the key %q, the endpoint %v or bedrock active (%s)", p.last4, p.endpoint, ai.active)
			}
			if ai.monthly != aiBudgetMonthlyDefault || ai.perCall != aiBudgetPerCallDefault {
				t.Errorf("destroy did not put the default budget back: %v %v", ai.monthly, ai.perCall)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// A key that is not a Bedrock credential is refused at plan time, without the value in the message.
			{
				Config:      cfg("eu.anthropic.claude-sonnet-4-5", "1", `{"api_key":"short"}`, 3000000),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Not a bedrock key[\s\S]*value is not shown`),
			},
			// Create: models, the key sealed to the server, the endpoint (a held policy job, waited for), then active.
			{
				Config:            cfg("eu.anthropic.claude-sonnet-4-5", "1", key1, 3000000),
				ConfigStateChecks: woNull,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "id", "bedrock"),
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "active", "true"),
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "key_last4", "0001"),
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "key_sealed_to.#", "1"),
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "endpoint_host", "bedrock-runtime.eu-central-1.amazonaws.com"),
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "endpoint_set_on.0", aiBackupAgent1),
					resource.TestCheckResourceAttr("unrent_ai_budget.this", "monthly_limit", "3000000"),
					opened(key1, aiBackupAgent1),
					plaintextNowhere,
					func(*terraform.State) error {
						calls := strings.Join(orgCalls(f), " ")
						if !strings.Contains(calls, "setAiEndpoint getJob getJob") {
							t.Errorf("the provider did not wait for the held endpoint job: %s", calls)
						}
						if strings.Index(calls, "setAiActiveProvider") < strings.Index(calls, "setAiProviderKey") {
							t.Errorf("bedrock became active before its key was sealed: %s", calls)
						}
						return nil
					},
				),
			},
			// A new model, a new key (key_version) and a new budget: updates in place.
			{
				Config: cfg("eu.anthropic.claude-opus-4-5", "2", key2, 4000000),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("unrent_ai_provider.bedrock", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("unrent_ai_budget.this", plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: woNull,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "diagnosis_model", "eu.anthropic.claude-opus-4-5"),
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "key_last4", "0002"),
					resource.TestCheckResourceAttr("unrent_ai_budget.this", "monthly_limit", "4000000"),
					opened(key2, aiBackupAgent1),
					plaintextNowhere,
				),
			},
			{
				ResourceName: "unrent_ai_provider.bedrock", ImportState: true, ImportStateVerify: true, ImportStateId: "bedrock", Config: cfg("eu.anthropic.claude-opus-4-5", "2", key2, 4000000),
				ImportStateVerifyIdentifierAttribute: "provider_id",
				// The key is write-only and key_version a config-only trigger.
				ImportStateVerifyIgnore: []string{"key_wo", "key_version"},
			},
			{ResourceName: "unrent_ai_budget.this", ImportState: true, ImportStateVerify: true, Config: cfg("eu.anthropic.claude-opus-4-5", "2", key2, 4000000)},
			// From the console: Anthropic chosen again, the endpoint removed, and a server enrolled since. The plan shows the
			// drift; the apply makes bedrock active again, asks for the endpoint again and seals the key to both servers.
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					ai.active = "anthropic"
					ai.providers["bedrock"].endpoint, ai.providers["bedrock"].epSet = nil, map[string]bool{}
					ai.servers = []string{aiBackupAgent1, aiBackupAgent2}
				},
				Config:           cfg("eu.anthropic.claude-opus-4-5", "2", key2, 4000000),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_ai_provider.bedrock", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "active", "true"),
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "key_sealed_to.#", "2"),
					resource.TestCheckResourceAttr("unrent_ai_provider.bedrock", "endpoint_set_on.#", "2"),
					opened(key2, aiBackupAgent1, aiBackupAgent2),
					plaintextNowhere,
				),
			},
		},
	})
	for _, b := range orgBodies(f, bodies) {
		for _, p := range secrets {
			if strings.Contains(b, p) {
				t.Errorf("a plaintext key was sent: %.80s", b)
			}
		}
	}
}

// aiBackupFakeBackup: the backup recipient per server (a held policy job each time it is sent) and off-site
// destinations on one server (held policy jobs; a password is opened with the server's identity).
type aiBackupFakeBackup struct {
	recipient, keyID string
	used             []string
	servers          map[string]string // server → state
	resent           int
	targets          map[string]map[string]any
	passwords        map[string]string
	applied          map[string]map[string]any
}

func aiBackupFakeBackups(t *testing.T, f *fakeAPI, id *age.X25519Identity) *aiBackupFakeBackup {
	orgFakeJobs(f)
	b := &aiBackupFakeBackup{servers: map[string]string{}, targets: map[string]map[string]any{}, passwords: map[string]string{}, applied: map[string]map[string]any{}}
	view := func() map[string]any {
		var servers []any
		for _, s := range []string{aiBackupAgent1} {
			st, ok := b.servers[s]
			if !ok {
				st = "not_sent"
			}
			servers = append(servers, map[string]any{"agent_id": s, "name": "db-1", "connected": true, "state": st, "job_id": nil, "error": nil, "data_keys": nil})
		}
		var r, k any
		if b.recipient != "" {
			r, k = b.recipient, b.keyID
		}
		return map[string]any{"key_id": k, "recipient": r, "created_at": 1, "created_by": "usr", "servers": servers, "databases": map[string]any{}}
	}
	send := func(s string) (int, any) {
		b.servers[s] = "pending_approval"
		return orgStartJob(f, "policy.backup.key.set", "backup-key/"+b.keyID, true, func() { b.servers[s] = "set" })
	}
	f.handle("getBackupEncryption", func(f *fakeAPI, r req) (int, any) { return 200, view() })
	f.handle("setBackupEncryption", func(f *fakeAPI, r req) (int, any) {
		rc, k := r.Body["recipient"].(string), r.Body["key_id"].(string)
		if r.Body["kit_saved"] != true || !regexp.MustCompile(`^rk_[0-9a-f]{20}$`).MatchString(k) || len(r.Body) != 3 {
			return 400, map[string]any{"error": "invalid_body"}
		}
		if slices.Contains(b.used, rc) || slices.Contains(b.used, k) {
			return 409, map[string]any{"error": "this kit was used before: make a new one"}
		}
		b.recipient, b.keyID, b.used = rc, k, append(b.used, rc, k)
		return send(aiBackupAgent1)
	})
	f.handle("resendBackupEncryption", func(f *fakeAPI, r req) (int, any) {
		b.resent++
		return send(r.P["agent"])
	})
	f.handle("listStorageTargets", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"servers": []map[string]any{{"agent_id": aiBackupAgent1, "name": "db-1", "recipient": id.Recipient().String(), "recipient_attestation": attested(aiBackupAgent1, id.Recipient().String())}}, "targets": []any{}}
	})
	f.handle("listOffsiteTargets", func(f *fakeAPI, r req) (int, any) {
		var keys []string
		for k := range b.targets {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		ts := []any{}
		for _, k := range keys {
			ts = append(ts, b.targets[k])
		}
		return 200, map[string]any{"targets": ts}
	})
	f.handle("putOffsiteTarget", func(f *fakeAPI, r req) (int, any) {
		if b.servers[aiBackupAgent1] != "set" {
			return 409, map[string]any{"error": "recovery_kit_required"}
		}
		key := aiBackupAgent1 + "/" + r.Body["id"].(string)
		applied := map[string]any{}
		for k, v := range r.Body {
			if k != "sealed" {
				applied[k] = v
			}
		}
		pw := ""
		if s, ok := r.Body["sealed"].(map[string]any); ok {
			pw = aiBackupOpen(t, s["password"], id)
		}
		tg := map[string]any{"agent_id": aiBackupAgent1, "id": r.Body["id"], "protocol": r.Body["protocol"], "kind": r.Body["protocol"], "user": r.Body["user"],
			"host": nil, "port": nil, "path": nil, "url": nil, "host_key_fingerprint": nil, "public_key": nil, "state": "testing", "usable": false, "error": nil, "used_by": []string{}}
		if r.Body["protocol"] == "sftp" {
			port := r.Body["port"]
			if port == nil {
				port = 22
			}
			tg["host"], tg["port"], tg["path"] = r.Body["host"], port, r.Body["path"]
			tg["host_key_fingerprint"] = "SHA256:" + strings.Repeat("A", 43)
			if r.Body["auth"] == "key" {
				tg["public_key"] = "ssh-ed25519 " + strings.Repeat("B", 68) + " unrent"
			}
		} else {
			tg["url"] = r.Body["url"]
		}
		if _, ok := b.targets[key]; !ok {
			b.targets[key] = map[string]any{"agent_id": aiBackupAgent1, "id": r.Body["id"], "protocol": r.Body["protocol"], "user": r.Body["user"], "state": "pending_approval", "used_by": []string{}}
		}
		return orgStartJob(f, "policy.storage.remote.set", "storage/"+r.Body["id"].(string), true, func() {
			b.targets[key], b.applied[key], b.passwords[key] = tg, applied, pw
		})
	})
	f.handle("deleteOffsiteTarget", func(f *fakeAPI, r req) (int, any) {
		key := r.P["agent"] + "/" + r.P["storage"]
		if _, ok := b.targets[key]; !ok {
			return notFound()
		}
		return orgStartJob(f, "policy.storage.delete", "storage/"+r.P["storage"], false, func() { delete(b.targets, key) })
	})
	return b
}

func TestBackupEncryptionAndOffsiteTargetLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ident, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	bk := aiBackupFakeBackups(t, f, ident)
	bodies := orgRecordBodies(f)
	r1, _ := age.GenerateX25519Identity()
	r2, _ := age.GenerateX25519Identity()
	const pw1, pw2 = "aiBackupDavPasswordOne", "aiBackupDavPasswordTwo"
	cfg := func(recipient string, port int, version, pw string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_backup_encryption" "this" {
  recipient = %q
  kit_saved = true
}

resource "unrent_offsite_target" "box" {
  server_id = %[2]q
  target_id = "box"
  protocol  = "sftp"
  host      = "u1.your-storagebox.de"
  port      = %[3]d
  path      = "backups"
  user      = "u1"
  host_key  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIICf9svRenC/PLKIL9nk6K/pxQgoiFC41wTNvoIncOxs"
  auth      = "key"

  depends_on = [unrent_backup_encryption.this]
}

resource "unrent_offsite_target" "dav" {
  server_id           = %[2]q
  target_id           = "dav"
  protocol            = "webdav"
  url                 = "https://u2.your-storagebox.de/backups"
  user                = "u2"
  password_wo         = %[5]q
  credentials_version = %[4]q

  depends_on = [unrent_backup_encryption.this]
}
`, recipient, aiBackupAgent1, port, version, pw)
	}
	plaintextNowhere := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			for _, p := range []string{pw1, pw2, "AGE-SECRET-KEY"} {
				if strings.Contains(b, p) {
					t.Errorf("a secret was sent: %.80s", b)
				}
			}
		}
		for name, res := range s.RootModule().Resources {
			for k, v := range res.Primary.Attributes {
				for _, p := range []string{pw1, pw2, "AGE-SECRET-KEY"} {
					if strings.Contains(v, p) {
						t.Errorf("state attribute %s.%s holds a secret", name, k)
					}
				}
			}
		}
		return nil
	}
	davPassword := func(want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if got := bk.passwords[aiBackupAgent1+"/dav"]; got != want {
				t.Errorf("the server opened %q, want the configured password", got)
			}
			return nil
		}
	}
	identity := strings.ToUpper(r1.String()) // what an identity looks like: AGE-SECRET-KEY-1…
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(bk.targets) != 0 {
				t.Errorf("destroy left the destinations %v", bk.targets)
			}
			if bk.recipient != r2.Recipient().String() {
				t.Errorf("destroy changed the backup recipient (it cannot be turned off): %q", bk.recipient)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// The identity is refused at plan time, and the error does not repeat it.
			{
				Config:      cfg(identity, 23, "1", pw1),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`That is the identity, not the recipient`),
			},
			{
				Config: cfg(r1.Recipient().String(), 23, "1", pw1),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("unrent_offsite_target.dav", tfjsonpath.New("password_wo"), knownvalue.Null()),
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_backup_encryption.this", "recipient", r1.Recipient().String()),
					resource.TestMatchResourceAttr("unrent_backup_encryption.this", "key_id", regexp.MustCompile(`^rk_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr("unrent_backup_encryption.this", "set_on.0", aiBackupAgent1),
					resource.TestCheckResourceAttr("unrent_offsite_target.box", "id", aiBackupAgent1+"/box"),
					resource.TestCheckResourceAttr("unrent_offsite_target.box", "public_key", "ssh-ed25519 "+strings.Repeat("B", 68)+" unrent"),
					resource.TestCheckResourceAttr("unrent_offsite_target.box", "state", "testing"),
					resource.TestCheckResourceAttr("unrent_offsite_target.dav", "url", "https://u2.your-storagebox.de/backups"),
					resource.TestCheckNoResourceAttr("unrent_offsite_target.dav", "port"),
					davPassword(pw1),
					plaintextNowhere,
					func(*terraform.State) error {
						calls := strings.Join(orgCalls(f), " ")
						if !strings.Contains(calls, "setBackupEncryption getJob getJob") || !strings.Contains(calls, "putOffsiteTarget getJob getJob") {
							t.Errorf("the provider did not wait for the held jobs: %s", calls)
						}
						f.mu.Lock()
						defer f.mu.Unlock()
						if a := bk.applied[aiBackupAgent1+"/box"]; a["host_key"] == nil || a["auth"] != "key" || a["port"] != float64(23) || a["sealed"] != nil {
							t.Errorf("the SFTP put did not carry its options: %v", a)
						}
						return nil
					},
				),
			},
			// A new recipient (a rotation, with a new kit id), another port and a new password: updates in place.
			{
				Config: cfg(r2.Recipient().String(), 2222, "2", pw2),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("unrent_backup_encryption.this", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("unrent_offsite_target.box", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("unrent_offsite_target.dav", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_backup_encryption.this", "recipient", r2.Recipient().String()),
					resource.TestCheckResourceAttr("unrent_offsite_target.box", "port", "2222"),
					davPassword(pw2),
					plaintextNowhere,
					func(*terraform.State) error {
						f.mu.Lock()
						defer f.mu.Unlock()
						if len(bk.used) != 4 || bk.used[1] == bk.used[3] {
							t.Errorf("the rotation did not send a new kit id: %v", bk.used)
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_backup_encryption.this", ImportState: true, ImportStateVerify: true, Config: cfg(r2.Recipient().String(), 2222, "2", pw2)},
			{
				ResourceName: "unrent_offsite_target.box", ImportState: true, ImportStateVerify: true, Config: cfg(r2.Recipient().String(), 2222, "2", pw2),
				// The API reports the host key's fingerprint, not the line, and not the login method.
				ImportStateVerifyIgnore: []string{"host_key", "auth"},
			},
			{
				ResourceName: "unrent_offsite_target.dav", ImportState: true, ImportStateVerify: true, Config: cfg(r2.Recipient().String(), 2222, "2", pw2),
				ImportStateVerifyIgnore: []string{"password_wo", "credentials_version"},
			},
			// From the console: the server's recipient job failed, and the SFTP user changed. The plan sends the recipient
			// again (a held job) and puts the configured user back.
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					bk.servers[aiBackupAgent1] = "failed"
					bk.targets[aiBackupAgent1+"/box"]["user"] = "changed-in-console"
				},
				Config: cfg(r2.Recipient().String(), 2222, "2", pw2),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("unrent_backup_encryption.this", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("unrent_offsite_target.box", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_backup_encryption.this", "set_on.0", aiBackupAgent1),
					resource.TestCheckResourceAttr("unrent_offsite_target.box", "user", "u1"),
					plaintextNowhere,
					func(*terraform.State) error {
						f.mu.Lock()
						defer f.mu.Unlock()
						if bk.resent != 1 {
							t.Errorf("the recipient was resent %d times, want 1", bk.resent)
						}
						return nil
					},
				),
			},
		},
	})
	bs, _ := json.Marshal(orgBodies(f, bodies))
	for _, p := range []string{pw1, pw2, "AGE-SECRET-KEY"} {
		if strings.Contains(string(bs), p) {
			t.Errorf("a secret was sent: %s", p)
		}
	}
}
