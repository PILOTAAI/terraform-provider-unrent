package provider

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"unrent.dev/terraform-provider-unrent/internal/attest"
)

// docs/agent-keys.md §8.1 through real OpenTofu or Terraform runs: every resource that seals to a server's own key
// (app.secret) reads it from a view that relays the server's signature beside it (recipient_attestation), and seals
// only once that signature holds for exactly that recipient with the signing key the resource pinned for the server:
// the storage targets view (unrent_storage_target, unrent_offsite_target, unrent_template_stack, unrent_service's
// repository token, unrent_service_build), the registries, log drains, secret sources, a server's network and
// settings, a domain's rules, the AI settings and the environment key's servers (unrent_mesh).

// relayed is what the fake views relay beside each server's recipient (docs/agent-keys.md §8.1).
type relayed int

const (
	relaySigned  relayed = iota // the server's own signature of its recipient
	relayNone                   // nothing: an agent that predates attestations, or an API that drops them
	relayOther                  // the server's signature, beside a recipient of the API's own
	relayRekeyed                // the right recipient, signed with another key than the one pinned
)

// rekeyed is the signing key relayRekeyed signs with (the same for every server).
var rekeyed = newFakeServer("agt_rekeyed", 0x77)

// relayTamper rewrites, in every answer of every handler registered so far, each object that carries a
// recipient_attestation (the server's id in agent_id or id, its recipient in recipient) as *mode says.
func relayTamper(f *fakeAPI, mode *relayed) {
	attacker, _ := age.GenerateX25519Identity()
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			if _, ok := x["recipient_attestation"]; ok {
				agent, _ := x["agent_id"].(string)
				if agent == "" {
					agent, _ = x["id"].(string)
				}
				rc, _ := x["recipient"].(string)
				switch *mode {
				case relayNone:
					x["recipient_attestation"] = nil
				case relayOther:
					x["recipient"] = attacker.Recipient().String()
				case relayRekeyed:
					x["recipient_attestation"] = rekeyed.sign(attestFor(agent, rc))
				}
			}
			for _, e := range x {
				walk(e)
			}
		}
	}
	for op, h := range f.handlers {
		h := h
		f.handlers[op] = func(f *fakeAPI, r req) (int, any) {
			st, body := h(f, r)
			if *mode == relaySigned || body == nil {
				return st, body
			}
			b, err := json.Marshal(body)
			if err != nil {
				return st, body
			}
			var out any
			if json.Unmarshal(b, &out) != nil {
				return st, body
			}
			walk(out)
			return st, out
		}
	}
}

// writes counts the calls so far of the operations whose id starts with one of prefixes.
func writes(f *fakeAPI, prefixes []string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		for _, p := range prefixes {
			if strings.HasPrefix(c, p) {
				n++
				break
			}
		}
	}
	return n
}

// sealServersCase is one resource that seals to servers' own keys.
type sealServersCase struct {
	name   string
	res    string
	setup  func(t *testing.T) *fakeAPI
	config func(f *fakeAPI, provider, version string) string
	// writes are the operations (id prefixes) that carry what is sealed: never called while the check refuses.
	writes []string
	// reseal: a changed version seals again in place (an update), so a changed server key is met there.
	reseal bool
}

func runSealServersCase(t *testing.T, c sealServersCase) {
	acceptanceBinary(t)
	f := c.setup(t)
	mode := relaySigned
	relayTamper(f, &mode)
	mark := 0
	// start relays m from this step on; then also checks that the refused step before sent nothing.
	start := func(m relayed) func() {
		return func() {
			mode = m
			mark = writes(f, c.writes)
		}
	}
	nothingSent := func() {
		if got := writes(f, c.writes); got != mark {
			t.Errorf("%s: %d calls of %v while the check refused, want none", c.name, got-mark, c.writes)
		}
	}
	then := func(m relayed) func() {
		return func() {
			nothingSent()
			start(m)()
		}
	}
	sent := func(*terraform.State) error {
		if writes(f, c.writes) <= mark {
			return fmt.Errorf("%s: nothing was sent", c.name)
		}
		return nil
	}
	steps := []resource.TestStep{
		// An agent that predates attestations, or an API that drops them: refused unless trust_unattested.
		{PreConfig: start(relayNone), Config: c.config(f, f.providerConfig(), "1"), ExpectError: diagRe("it did not sign its key", "trust_unattested = true", "Nothing was sealed or sent")},
		// The API names a key of its own beside the server's signature of its real one: refused.
		{PreConfig: then(relayOther), Config: c.config(f, f.providerConfig(), "1"), ExpectError: diagRe("the server's signature over the key Unrent's API named does not hold", "another recipient", "Nothing was sealed or sent")},
		// Signed by the server: sealed, its signing key pinned in the private state only.
		{PreConfig: then(relaySigned), Config: c.config(f, f.providerConfig(), "1"), Check: resource.ComposeTestCheckFunc(sent, noPins(c.res, rekeyed))},
	}
	if c.reseal {
		steps = append(steps,
			// The servers now sign with another key: refused with both fingerprints.
			resource.TestStep{PreConfig: start(relayRekeyed), Config: c.config(f, f.providerConfig(), "2"), ExpectError: diagRe("signing key of server", "changed: pinned", "now", rekeyed.fingerprint(), "accept_server_keys", "Nothing was sealed or sent")},
			// accept_server_keys lists the new key: sealed again.
			resource.TestStep{PreConfig: then(relayRekeyed), Config: c.config(f, withProvider(f, fmt.Sprintf("accept_server_keys = [%q]", rekeyed.fingerprint())), "2"), Check: sent},
			// trust_unattested trusts the API for servers that sign nothing.
			resource.TestStep{PreConfig: start(relayNone), Config: c.config(f, withProvider(f, "trust_unattested = true"), "3"), Check: sent},
		)
	}
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: protoV6Factories(), Steps: steps})
}

// attestFor is the app.secret claim of agent's recipient (signed by whichever key signs it).
func attestFor(agent, recipient string) attest.Attestation {
	return attest.Attestation{Purpose: attest.PurposeSecret, Agent: agent, Recipient: recipient}
}

func TestStorageTargetSealsOnlyToASignedKey(t *testing.T) {
	const agent = "agt_00000000000000000042"
	runSealServersCase(t, sealServersCase{
		name: "unrent_storage_target", res: "unrent_storage_target.t", writes: []string{"putStorageTarget"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			id, _ := age.GenerateX25519Identity()
			orgFakeStorageTargets(f, agent, id)
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return provider + fmt.Sprintf(`
resource "unrent_storage_target" "t" {
  server_id            = %q
  target_id            = "offsite"
  storage_provider     = "aws"
  bucket               = "acme-backups"
  region               = "eu-central-1"
  access_key_id_wo     = "AKIAORGFAKE000000001"
  secret_access_key_wo = "orgSecretKeyOne/fake+0000000000000000001"
  credentials_version  = %q
}
`, agent, version)
		},
	})
}

func TestOffsiteTargetSealsOnlyToASignedKey(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_offsite_target", res: "unrent_offsite_target.dav", writes: []string{"putOffsiteTarget"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			id, _ := age.GenerateX25519Identity()
			aiBackupFakeBackups(t, f, id)
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return provider + fmt.Sprintf(`
resource "unrent_backup_encryption" "this" {
  recipient = %q
  kit_saved = true
}

resource "unrent_offsite_target" "dav" {
  server_id           = %q
  target_id           = "dav"
  protocol            = "webdav"
  url                 = "https://u2.your-storagebox.de/backups"
  user                = "u2"
  password_wo         = "aiBackupDavPasswordOne"
  credentials_version = %q

  depends_on = [unrent_backup_encryption.this]
}
`, sealServersBackupRecipient, aiBackupAgent1, version)
		},
	})
}

// sealServersBackupRecipient is a fixed backup recipient (its identity is not needed: nothing is decrypted).
const sealServersBackupRecipient = "age1lggyhqrw2nlhcxprm67z43rta597azn8gknawjehu9d9dl0jq3yqqvfafg"

func TestTemplateStackSealsOnlyToASignedKey(t *testing.T) {
	const agent = "agt_00000000000000000077"
	runSealServersCase(t, sealServersCase{
		name: "unrent_template_stack", res: "unrent_template_stack.kuma", writes: []string{"deployTemplate", "updateTemplateStack", "setTemplateGatePassword"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			id, _ := age.GenerateX25519Identity()
			fakeTemplateStacks(f, agent, id)
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return provider + fmt.Sprintf(`
resource "unrent_template_stack" "kuma" {
  environment            = "production"
  name                   = "status"
  template               = "kuma"
  version                = 3
  server_id              = %q
  domain                 = "status.example.com"
  variables              = { TITLE = "Ops" }
  secrets_wo             = { API_KEY = "key-%[2]s-plaintext" }
  secrets_version        = %[2]q
  setup_gate_password_wo = "gate-one-plaintext"
  setup_gate_version     = "1"
}
`, agent, version)
		},
	})
}

func TestServiceRepositoryTokenSealsOnlyToASignedKey(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_service (repository_access_token_wo)", res: "unrent_service.api", writes: []string{"createService"},
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			id := svcFakeServices(f)
			f.handle("listStorageTargets", func(f *fakeAPI, r req) (int, any) {
				rc := id.Recipient().String()
				return 200, map[string]any{"servers": []map[string]any{{"agent_id": svcAgent, "name": "web-1", "recipient": rc, "recipient_attestation": attested(svcAgent, rc)}}, "targets": []any{}}
			})
			return f
		},
		config: func(f *fakeAPI, provider, _ string) string {
			return provider + fmt.Sprintf(`resource "unrent_service" "api" {
  environment = "staging"
  name        = "api"
  server_id   = %q
  port        = 3000
  repository = {
    type       = "bitbucket"
    connection = "bitbucket.org"
    repo_id    = "{2b6f5d1e-0000-4000-8000-000000000001}"
    branch     = "main"
  }
  repository_access_token_wo = "bitbucket-repo-token-plaintext"
}
`, svcAgent)
		},
	})
}

func TestServiceBuildSecretsSealOnlyToSignedKeys(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_service_build", res: "unrent_service_build.web", writes: []string{"setServiceBuildSecret"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI { return newBldFake(t, bldA, bldB).f },
		config: func(f *fakeAPI, provider, version string) string {
			return strings.Replace(bldConfig(f, "npm-s3cr3t-"+version, version), f.providerConfig(), provider, 1)
		},
	})
}

func TestRegistryCredentialSealsOnlyToSignedKeys(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_registry_credential", res: "unrent_registry_credential.acme", writes: []string{"createRegistryCredential", "replaceRegistryCredential"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			ids := map[string]*age.X25519Identity{}
			for _, a := range []string{regAgent1, regAgent2} {
				ids[a], _ = age.GenerateX25519Identity()
			}
			regFake(f, ids)
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return provider + fmt.Sprintf(`
resource "unrent_registry_host" "acme" {
  host = "registry.example.com:5000"
}
resource "unrent_registry_credential" "acme" {
  registry            = unrent_registry_host.acme.host
  username            = "deploy"
  password_wo         = "registry-password-%[1]s"
  credentials_version = %[1]q
}
`, version)
		},
	})
}

func TestLogDrainSealsOnlyToSignedKeys(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_log_drain", res: "unrent_log_drain.dd", writes: []string{"createLogDrain"},
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			logsFake(f, logsIdentities(t))
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return provider + fmt.Sprintf(`
resource "unrent_log_drain" "dd" {
  name         = "Datadog EU"
  vendor       = "datadog"
  site         = "datadoghq.eu"
  environments = ["production"]
  key_wo       = "dd-api-key-one-000000000001"
  key_version  = %q
}
`, version)
		},
	})
}

func TestSecretSourceSealsOnlyToSignedKeys(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_secret_source", res: "unrent_secret_source.vault", writes: []string{"setSecretSource"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			k1, _ := age.GenerateX25519Identity()
			servers := []secretSourceFakeServer{{"agt_00000000000000000071", k1, []string{"production"}}}
			secretSourceFake(f, &servers)
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return provider + fmt.Sprintf(`
resource "unrent_secret_source" "vault" {
  name               = "vault"
  secret_provider    = "vault"
  address            = "https://vault.example.com:8200/"
  auth_method        = "approle"
  environments       = ["production"]
  credential_wo      = { role_id = "role-1234", secret_id = "s3cr3t-id-%[1]s" }
  credential_version = %[1]q
}
`, version)
		},
	})
}

func TestTunnelSealsOnlyToASignedKey(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_tunnel", res: "unrent_tunnel.edge", writes: []string{"setNetworkTunnel"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			servers := networkFakeServers()
			members := []string{}
			networkFake(f, &servers, &members)
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return provider + fmt.Sprintf(`
resource "unrent_tunnel" "edge" {
  server_id          = %q
  tunnel_token_wo    = %q
  credential_version = %q
}
`, networkAgent1, networkFakeToken("c1744f8b-faa1-48a4-9e5c-02ac921467fa", "secret-"+version), version)
		},
	})
}

func TestMeshKeyWrapsOnlyToSignedKeys(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_mesh", res: "unrent_mesh.prod", writes: []string{"enableNetworkMesh", "createNetworkEnvironmentKey"},
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			servers := networkFakeServers()
			members := []string{networkAgent1, networkAgent2}
			networkFake(f, &servers, &members)
			return f
		},
		config: func(f *fakeAPI, provider, _ string) string {
			return provider + "resource \"unrent_mesh\" \"prod\" {\n  environment = \"production\"\n  enabled = true\n  environment_key = true\n}\n"
		},
	})
}

func TestAiProviderKeySealsOnlyToSignedKeys(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_ai_provider", res: "unrent_ai_provider.bedrock", writes: []string{"setAiProvider"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			ids := map[string]*age.X25519Identity{}
			for _, a := range []string{aiBackupAgent1, aiBackupAgent2} {
				ids[a], _ = age.GenerateX25519Identity()
			}
			aiBackupFakeAIs(t, f, ids)
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return provider + fmt.Sprintf(`
resource "unrent_ai_provider" "bedrock" {
  provider_id      = "bedrock"
  extraction_model = "eu.anthropic.claude-haiku-4-5"
  diagnosis_model  = "eu.anthropic.claude-sonnet-4-5"
  key_wo           = %q
  key_version      = %q
}
`, `{"access_key_id":"AKIAAIBACKUP00000001","secret_access_key":"aiBackupSecretOne/fake+000000000000000001"}`, version)
		},
	})
}

func TestDomainRulesPasswordSealsOnlyToSignedKeys(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_domain_rules", res: "unrent_domain_rules.app", writes: []string{"setDomainRules"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			newRulesFake(t, f, "agt_00000000000000000001")
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return strings.Replace(rulesConfig(f, fmt.Sprintf("  basic_auth_username    = \"alice\"\n  basic_auth_password_wo = \"correct-horse-%[1]s\"\n  basic_auth_version     = %[1]q\n", version)), f.providerConfig(), provider, 1)
		},
	})
}

func TestServerSettingsTailscaleKeySealsOnlyToASignedKey(t *testing.T) {
	runSealServersCase(t, sealServersCase{
		name: "unrent_server_settings", res: "unrent_server_settings.byo", writes: []string{"raiseServerSettings", "setServerSettings"}, reseal: true,
		setup: func(t *testing.T) *fakeAPI {
			f := newFakeAPI(t)
			id, _ := age.GenerateX25519Identity()
			serverSettingsFakeAPI(t, f, id)
			return f
		},
		config: func(f *fakeAPI, provider, version string) string {
			return provider + fmt.Sprintf(`
resource "unrent_server_settings" "byo" {
  server_id = %q
  exposure = {
    web = "closed"
    ssh = "tailscale"
  }
  tailscale_auth_key_wo      = "tskey-auth-serverSettings-%[2]s"
  tailscale_auth_key_version = %[2]q
}
`, serverSettingsAgent, version)
		},
	})
}
