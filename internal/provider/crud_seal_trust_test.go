package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// docs/agent-keys.md §8.1 through real OpenTofu or Terraform runs: unrent_variables and unrent_service_variables seal
// only to a key a server signed, with the signing key the resource pinned in its private state on first use.

// diagRe matches a diagnostic's text as the CLI prints it: its words, wrapped anywhere between them.
func diagRe(parts ...string) *regexp.Regexp {
	var out []string
	for _, p := range parts {
		words := strings.Fields(p)
		for i, w := range words {
			words[i] = regexp.QuoteMeta(w)
		}
		out = append(out, strings.Join(words, `\s+`))
	}
	return regexp.MustCompile("(?s)" + strings.Join(out, ".*"))
}

// withProvider adds lines to the provider block of f's configuration.
func withProvider(f *fakeAPI, lines ...string) string {
	return strings.Replace(f.providerConfig(), "\n}\n", "\n  "+strings.Join(lines, "\n  ")+"\n}\n", 1)
}

// noPins: neither a pinned key nor its fingerprint is in any attribute of the state (they are private state only).
func noPins(name string, servers ...fakeServer) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		r, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not in state", name)
		}
		for k, v := range r.Primary.Attributes {
			for _, sv := range servers {
				if strings.Contains(v, sv.agentKey()) || strings.Contains(v, sv.fingerprint()) || strings.Contains(v, pinsKey) {
					return fmt.Errorf("a pinned key is in the state at %s", k)
				}
			}
		}
		return nil
	}
}

func TestEnvironmentVariablesSealOnlyToASignedKey(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	production, _ := age.GenerateX25519Identity()
	attacker, _ := age.GenerateX25519Identity()
	rc := production.Recipient().String()
	envsFakeVariables(f, map[string]*age.X25519Identity{"production": production}, nil)
	bodies := envsRecordBodies(f)
	const canary = "canary-pinned-91be"
	rotated := envsKeyServer.withKey(0x22)
	cfg := func(provider, version string) string {
		return provider + `
resource "unrent_variables" "v" {
  scope           = "environment"
  environment     = "production"
  secrets_wo      = { DB_PASSWORD = "` + canary + `" }
  secrets_version = "` + version + `"
}
`
	}
	attested := func(list ...any) func() {
		return func() { f.set("key_attestations", "production", map[string]any{"list": list}) }
	}
	sent := func(want int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := svcCalls(f, "setEnvironmentVariable"); got != want {
				return fmt.Errorf("DB_PASSWORD sent %d times, want %d", got, want)
			}
			if want > 0 {
				v, _ := f.get("vars", "environment/production/DB_PASSWORD")
				if envsOpen(t, production, v["sealed"]) != sealedFor(fakeOrg, "production", "app.secret", "DB_PASSWORD", canary) {
					return fmt.Errorf("not sealed to the environment's key")
				}
			}
			if len(bodies.containing(canary)) > 0 {
				return fmt.Errorf("the plaintext was sent")
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			// accept_server_keys takes fingerprints as `unrent servers show` prints them, nothing else.
			{Config: cfg(withProvider(f, `accept_server_keys = ["SHA256:not-a-fingerprint"]`), "1"), ExpectError: diagRe("a server key fingerprint")},
			// The server that holds the key signed it: sealed, and its signing key pinned on first use.
			{Config: cfg(f.providerConfig(), "1"), Check: resource.ComposeTestCheckFunc(sent(1), noPins("unrent_variables.v", envsKeyServer), envsNoSecretInState("unrent_variables.v", canary))},
			// The same server now signs with another key: refused with both fingerprints, nothing sent.
			{
				PreConfig:   attested(rotated.envKey("production", rc)),
				Config:      cfg(f.providerConfig(), "2"),
				ExpectError: diagRe("Environment production: the signing key of server "+envsKeyServer.id+" changed: pinned", envsKeyServer.fingerprint(), "now", rotated.fingerprint(), "accept_server_keys", "Nothing was sealed or sent"),
			},
			// accept_server_keys lists the new key: sealed, and the new key pinned.
			{Config: cfg(withProvider(f, fmt.Sprintf("accept_server_keys = [%q]", rotated.fingerprint())), "2"), Check: resource.ComposeTestCheckFunc(sent(2), noPins("unrent_variables.v", envsKeyServer, rotated))},
			// The old key is now the changed one.
			{
				PreConfig:   attested(envsKeyServer.envKey("production", rc)),
				Config:      cfg(f.providerConfig(), "3"),
				ExpectError: diagRe("signing key of server "+envsKeyServer.id+" changed: pinned", rotated.fingerprint(), "now", envsKeyServer.fingerprint()),
			},
			// No server signed the key (older agents, or an API that drops the signatures): refused unless trust_unattested.
			{PreConfig: attested(), Config: cfg(f.providerConfig(), "3"), ExpectError: diagRe("Environment production: no server of it signed its key", "trust_unattested = true", "Nothing was sealed or sent")},
			{Config: cfg(withProvider(f, "trust_unattested = true"), "3"), Check: sent(3)},
			// The API names a key of its own beside the server's signature of the real one: refused, even with
			// trust_unattested (a signature that is there must hold), and the other key never gets a value.
			{
				PreConfig: func() {
					attested(rotated.envKey("production", rc))()
					f.set("env_recipients", "production", map[string]any{"recipient": attacker.Recipient().String()})
				},
				Config:      cfg(withProvider(f, "trust_unattested = true"), "4"),
				ExpectError: diagRe("Environment production: the server's signature over the key Unrent's API named does not hold", "another recipient"),
			},
			{
				PreConfig: func() { f.set("env_recipients", "production", map[string]any{"recipient": rc}) },
				Config:    cfg(f.providerConfig(), "4"),
				Check:     sent(4),
			},
		},
	})
}

// A project secret is sealed to every environment that has a key: each needs a server's signature, and one that has
// none stops the secret for all of them, before any is sent.
func TestProjectVariablesCheckEveryEnvironmentsKey(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	staging, _ := age.GenerateX25519Identity()
	production, _ := age.GenerateX25519Identity()
	envsFakeVariables(f, map[string]*age.X25519Identity{"staging": staging, "production": production},
		map[string][]string{"prj_1234567890abcdef": {"staging", "production", "preview-x"}})
	bodies := envsRecordBodies(f)
	const canary = "canary-project-5a0c"
	cfg := func(provider string) string {
		return provider + `
resource "unrent_variables" "p" {
  scope      = "project"
  project_id = "prj_1234567890abcdef"
  secrets_wo = { API_KEY = "` + canary + `" }
}
`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				PreConfig:   func() { f.set("key_attestations", "production", map[string]any{"list": []any{}}) },
				Config:      cfg(f.providerConfig()),
				ExpectError: diagRe("Environment production: no server of it signed its key"),
			},
			{
				Config: cfg(withProvider(f, "trust_unattested = true")),
				Check: func(*terraform.State) error {
					if got := svcCalls(f, "setProjectVariable"); got != 1 {
						return fmt.Errorf("API_KEY sent %d times, want once (after trust_unattested, none before)", got)
					}
					if len(bodies.containing(canary)) > 0 {
						return fmt.Errorf("the plaintext was sent")
					}
					v, _ := f.get("vars", "project/prj_1234567890abcdef/API_KEY")
					per, _ := v["sealed_for_env"].(map[string]any)
					if len(per) != 2 || envsOpen(t, staging, per["staging"]) != sealedFor(fakeOrg, "staging", "app.secret", "API_KEY", canary) ||
						envsOpen(t, production, per["production"]) != sealedFor(fakeOrg, "production", "app.secret", "API_KEY", canary) {
						return fmt.Errorf("sealed for %v", per)
					}
					return nil
				},
			},
		},
	})
}

func TestServiceVariablesSealOnlyToTheServersSignedKey(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	id := svcFakeServices(f)
	svcFakeEnv(f, id)
	attacker, _ := age.GenerateX25519Identity()
	rc := id.Recipient().String()
	svc := func(change func(map[string]any)) func() {
		return func() {
			s := svcService("production", "web", "ghcr.io/acme/web:1.0", rc)
			change(s)
			f.set("svc_services", "production/web", s)
		}
	}
	svc(func(map[string]any) {})()
	const secret = "s3cr3t-signed-only"
	cfg := func(provider, version string) string {
		return strings.Replace(svcVarsConfig(f, "", secret, version), f.providerConfig(), provider, 1)
	}
	sent := func(want int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if n, p := svcSecretSent(f, "API_KEY"); n != want || p != sealedFor(fakeOrg, "production", "app.secret", "API_KEY", secret) {
				return fmt.Errorf("API_KEY sent %d times (want %d), the server opened %q", n, want, p)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg(f.providerConfig(), "1"), Check: resource.ComposeTestCheckFunc(sent(1), noPins("unrent_service_variables.web", svcServer))},
			// An agent that predates attestations (or an API that drops them): refused unless trust_unattested.
			{
				PreConfig:   svc(func(s map[string]any) { s["recipient_attestation"] = nil }),
				Config:      cfg(f.providerConfig(), "2"),
				ExpectError: diagRe("Server "+svcAgent+": it did not sign its key", "trust_unattested = true", "Nothing was sealed or sent"),
			},
			{Config: cfg(withProvider(f, "trust_unattested = true"), "2"), Check: sent(2)},
			// The API names a key of its own beside the server's signature of its real one.
			{
				PreConfig:   svc(func(s map[string]any) { s["recipient"] = attacker.Recipient().String() }),
				Config:      cfg(f.providerConfig(), "3"),
				ExpectError: diagRe("Server "+svcAgent+": the server's signature over the key Unrent's API named does not hold", "another recipient"),
			},
			// Another server's signature, or the right server's under a key this resource did not pin.
			{
				PreConfig: svc(func(s map[string]any) {
					s["recipient_attestation"] = newFakeServer("agt_someotherserver0001", 0x41).secret(rc)
				}),
				Config:      cfg(f.providerConfig(), "3"),
				ExpectError: diagRe("another server"),
			},
			{
				PreConfig:   svc(func(s map[string]any) { s["recipient_attestation"] = svcServer.withKey(0x42).secret(rc) }),
				Config:      cfg(f.providerConfig(), "3"),
				ExpectError: diagRe("signing key of server "+svcAgent+" changed", svcServer.fingerprint(), svcServer.withKey(0x42).fingerprint()),
			},
			{PreConfig: svc(func(map[string]any) {}), Config: cfg(f.providerConfig(), "3"), Check: sent(3)},
		},
	})
}
