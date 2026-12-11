package provider

import (
	"sort"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// envsFakeVariables: the project and environment layers. Variables live in "vars" keyed "<scope>/<owner>/<NAME>";
// a secret keeps its ciphertext (sealed, or sealed_for_env per environment) and is listed by name and kind only.
// keys maps an environment to its age identity (no entry: the environment has no key yet); projectEnvs lists the
// environments of each project. docs/agent-keys.md §8.1: beside each key, key_attestations has envsKeyServer's env.key
// attestation of it, unless a test put its own in "key_attestations" (by environment, {"list": […]}); a test can also
// make the API name another key in "env_recipients" ({"recipient": …}).
func envsFakeVariables(f *fakeAPI, keys map[string]*age.X25519Identity, projectEnvs map[string][]string) {
	recipient := func(env string) any {
		if o, ok := f.coll("env_recipients")[env]; ok {
			return o["recipient"]
		}
		if id, ok := keys[env]; ok {
			return id.Recipient().String()
		}
		return nil
	}
	attestations := func(env string) []any {
		if o, ok := f.coll("key_attestations")[env]; ok {
			return o["list"].([]any)
		}
		if id, ok := keys[env]; ok {
			return []any{envsKeyServer.envKey(env, id.Recipient().String())}
		}
		return []any{}
	}
	layer := func(f *fakeAPI, prefix string) []map[string]any {
		out := []map[string]any{}
		for k, v := range f.coll("vars") {
			if !strings.HasPrefix(k, prefix) {
				continue
			}
			row := map[string]any{"name": v["name"], "kind": v["kind"], "value": nil}
			if v["kind"] == "plain" || v["kind"] == "ref" { // P22 C: secrets (a reference is shown as is)
				row["value"] = v["value"]
			}
			out = append(out, row)
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
		return out
	}
	set := func(f *fakeAPI, key, name string, b map[string]any) (int, any) {
		v := map[string]any{"name": name, "kind": b["kind"]}
		switch b["kind"] {
		case "plain":
			v["value"] = b["value"]
		case "secret":
			if b["sealed"] == nil && b["sealed_for_env"] == nil {
				return 400, map[string]any{"error": "a secret is sent sealed"}
			}
			v["sealed"], v["sealed_for_env"] = b["sealed"], b["sealed_for_env"]
		case "ref": // P22 C: secrets
			if s, _ := b["value"].(string); !strings.HasPrefix(s, "ref+") || b["sealed"] != nil {
				return 400, map[string]any{"error": "value: ref+<source>://…"}
			}
			v["value"] = b["value"]
		default:
			return 400, map[string]any{"error": "kind: plain, secret or ref"}
		}
		f.coll("vars")[key] = v
		return 200, map[string]any{"affected": []any{}}
	}
	del := func(f *fakeAPI, key string) (int, any) {
		if _, ok := f.coll("vars")[key]; !ok {
			return notFound()
		}
		delete(f.coll("vars"), key)
		return 200, map[string]any{"affected": []any{}}
	}
	f.handle("listEnvironmentVariables", func(f *fakeAPI, r req) (int, any) {
		env := r.P["env"]
		return 200, map[string]any{"env": env, "tier": "staging", "recipient": recipient(env), "key_attestations": attestations(env), "vars": layer(f, "environment/"+env+"/")}
	})
	f.handle("setEnvironmentVariable", func(f *fakeAPI, r req) (int, any) {
		return set(f, "environment/"+r.P["env"]+"/"+r.P["var"], r.P["var"], r.Body)
	})
	f.handle("deleteEnvironmentVariable", func(f *fakeAPI, r req) (int, any) {
		return del(f, "environment/"+r.P["env"]+"/"+r.P["var"])
	})
	f.handle("listProjectVariables", func(f *fakeAPI, r req) (int, any) {
		p := r.P["project"]
		envs, ok := projectEnvs[p]
		if !ok {
			return notFound()
		}
		rows := []map[string]any{}
		for _, e := range envs {
			rows = append(rows, map[string]any{"env": e, "tier": "development", "recipient": recipient(e), "key_attestations": attestations(e)})
		}
		return 200, map[string]any{"project": p, "environments": rows, "vars": layer(f, "project/"+p+"/")}
	})
	f.handle("setProjectVariable", func(f *fakeAPI, r req) (int, any) {
		return set(f, "project/"+r.P["project"]+"/"+r.P["var"], r.P["var"], r.Body)
	})
	f.handle("deleteProjectVariable", func(f *fakeAPI, r req) (int, any) {
		return del(f, "project/"+r.P["project"]+"/"+r.P["var"])
	})
}

func TestEnvironmentVariablesLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	staging, _ := age.GenerateX25519Identity()
	envsFakeVariables(f, map[string]*age.X25519Identity{"staging": staging}, nil)
	bodies := envsRecordBodies(f)
	const canary1, canary2 = "canary-pw-7f3a91", "canary-pw-rotated-2c8e"
	// A secret this configuration does not own (set in the console): never deleted, listed in secret_names.
	f.set("vars", "environment/staging/LEGACY_TOKEN", map[string]any{"name": "LEGACY_TOKEN", "kind": "secret", "sealed": "-----BEGIN AGE ENCRYPTED FILE-----"})
	cfg := func(vars, secret, version string) string {
		return f.providerConfig() + `
resource "unrent_variables" "v" {
  scope           = "environment"
  environment     = "staging"
  variables       = {` + vars + `}
  secrets_wo      = { DB_PASSWORD = "` + secret + `" }
  secrets_version = "` + version + `"
}
`
	}
	v1 := cfg(`LOG_FORMAT = "json", REGION = "eu"`, canary1, "1")
	v2 := cfg(`LOG_FORMAT = "text", FEATURE_X = "on"`, canary2, "2")
	sealedIs := func(want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			v, ok := f.get("vars", "environment/staging/DB_PASSWORD")
			if !ok || v["kind"] != "secret" {
				t.Errorf("DB_PASSWORD not stored as a secret: %v", v)
				return nil
			}
			if got := envsOpen(t, staging, v["sealed"]); got != sealedFor(fakeOrg, "staging", "app.secret", "DB_PASSWORD", want) {
				t.Errorf("DB_PASSWORD opens to %q, want %q", got, want)
			}
			return nil
		}
	}
	plain := func(name string) any {
		v, ok := f.get("vars", "environment/staging/"+name)
		if !ok {
			return nil
		}
		return v["value"]
	}
	noPlaintext := func(*terraform.State) error {
		for _, c := range []string{canary1, canary2} {
			if got := bodies.containing(c); len(got) > 0 {
				t.Errorf("a request body carried the secret's plaintext: %v", got)
			}
		}
		if bodies.count() == 0 {
			t.Errorf("no request body was recorded")
		}
		return nil
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			for _, n := range []string{"LOG_FORMAT", "FEATURE_X", "REGION", "DB_PASSWORD"} {
				if _, ok := f.get("vars", "environment/staging/"+n); ok {
					t.Errorf("destroy left %s", n)
				}
			}
			if _, ok := f.get("vars", "environment/staging/LEGACY_TOKEN"); !ok {
				t.Errorf("destroy deleted LEGACY_TOKEN, which the configuration does not own")
			}
			if envsCalls(f, "deleteEnvironmentVariable") < 3 {
				t.Errorf("deleteEnvironmentVariable calls: %d", envsCalls(f, "deleteEnvironmentVariable"))
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_variables.v", "id", "environment/staging"),
					resource.TestCheckResourceAttr("unrent_variables.v", "variables.LOG_FORMAT", "json"),
					resource.TestCheckResourceAttr("unrent_variables.v", "variables.REGION", "eu"),
					resource.TestCheckResourceAttr("unrent_variables.v", "secret_names.#", "2"),
					resource.TestCheckResourceAttr("unrent_variables.v", "secret_names.0", "DB_PASSWORD"),
					resource.TestCheckResourceAttr("unrent_variables.v", "secret_names.1", "LEGACY_TOKEN"),
					resource.TestCheckNoResourceAttr("unrent_variables.v", "secrets_wo.%"),
					envsNoSecretInState("unrent_variables.v", canary1),
					sealedIs(canary1), noPlaintext,
				),
			},
			// In place: a value changes, one goes, one comes; secrets_version sends the rotated secret.
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_variables.v", "id", "environment/staging"),
					resource.TestCheckResourceAttr("unrent_variables.v", "variables.LOG_FORMAT", "text"),
					resource.TestCheckNoResourceAttr("unrent_variables.v", "variables.REGION"),
					envsNoSecretInState("unrent_variables.v", canary1, canary2),
					sealedIs(canary2), noPlaintext,
					func(*terraform.State) error {
						if plain("LOG_FORMAT") != "text" || plain("FEATURE_X") != "on" {
							t.Errorf("fake after update: LOG_FORMAT=%v FEATURE_X=%v", plain("LOG_FORMAT"), plain("FEATURE_X"))
						}
						if _, ok := f.get("vars", "environment/staging/REGION"); ok {
							t.Errorf("REGION, removed from the configuration, is still set")
						}
						return nil
					},
				),
			},
			// secrets_version is configuration only (the API never returns it); secrets_wo is write-only, not in state.
			{ResourceName: "unrent_variables.v", ImportState: true, ImportStateId: "environment/staging", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"secrets_version"}, Config: v2},
			// In the console: a value changed and the managed secret deleted. The plan shows both; the apply sets the
			// value back and seals the secret again.
			{
				PreConfig: func() {
					v, _ := f.get("vars", "environment/staging/LOG_FORMAT")
					v["value"] = "changed-in-console"
					f.mu.Lock()
					delete(f.coll("vars"), "environment/staging/DB_PASSWORD")
					f.mu.Unlock()
				},
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_variables.v", "secrets_version", "2"),
					sealedIs(canary2), noPlaintext,
					func(*terraform.State) error {
						if plain("LOG_FORMAT") != "text" {
							t.Errorf("the console change was not corrected: %v", plain("LOG_FORMAT"))
						}
						return nil
					},
				),
			},
		},
	})
}

func TestProjectVariablesLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	staging, _ := age.GenerateX25519Identity()
	production, _ := age.GenerateX25519Identity()
	// dev has no key yet: a project secret is sealed only where it can be opened.
	envsFakeVariables(f, map[string]*age.X25519Identity{"staging": staging, "production": production}, map[string][]string{"prj_shop0001": {"production", "staging", "dev"}})
	bodies := envsRecordBodies(f)
	const canary = "canary-api-key-5d1e0b"
	cfg := func(tz string) string {
		return f.providerConfig() + `
resource "unrent_variables" "p" {
  scope      = "project"
  project_id = "prj_shop0001"
  variables  = { TZ = "` + tz + `" }
  secrets_wo = { API_KEY = "` + canary + `" }
}
`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("vars"); n != 0 {
				t.Errorf("destroy left %d project variables", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg("UTC"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_variables.p", "id", "project/prj_shop0001"),
					resource.TestCheckResourceAttr("unrent_variables.p", "variables.TZ", "UTC"),
					resource.TestCheckResourceAttr("unrent_variables.p", "secret_names.0", "API_KEY"),
					envsNoSecretInState("unrent_variables.p", canary),
					func(*terraform.State) error {
						v, _ := f.get("vars", "project/prj_shop0001/API_KEY")
						per, _ := v["sealed_for_env"].(map[string]any)
						if len(per) != 2 || per["dev"] != nil {
							t.Errorf("sealed for %v, want staging and production only", per)
						}
						// NV-28: each ciphertext is bound to its own environment, so neither opens as the other's.
						if envsOpen(t, staging, per["staging"]) != sealedFor(fakeOrg, "staging", "app.secret", "API_KEY", canary) || envsOpen(t, production, per["production"]) != sealedFor(fakeOrg, "production", "app.secret", "API_KEY", canary) {
							t.Errorf("a per-environment ciphertext does not open to the secret")
						}
						if got := bodies.containing(canary); len(got) > 0 {
							t.Errorf("a request body carried the secret's plaintext: %v", got)
						}
						return nil
					},
				),
			},
			{
				Config: cfg("Europe/Berlin"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_variables.p", "id", "project/prj_shop0001"),
					resource.TestCheckResourceAttr("unrent_variables.p", "variables.TZ", "Europe/Berlin"),
					func(*terraform.State) error {
						// The secret is not sent again: neither its names nor secrets_version changed.
						if n := envsCalls(f, "setProjectVariable"); n != 3 {
							t.Errorf("setProjectVariable calls: %d, want 3 (TZ twice, API_KEY once)", n)
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_variables.p", ImportState: true, ImportStateId: "project/prj_shop0001", ImportStateVerify: true, Config: cfg("Europe/Berlin")},
			{
				PreConfig: func() {
					v, _ := f.get("vars", "project/prj_shop0001/TZ")
					v["value"] = "America/New_York"
				},
				Config: cfg("Europe/Berlin"),
				Check: func(*terraform.State) error {
					if v, _ := f.get("vars", "project/prj_shop0001/TZ"); v["value"] != "Europe/Berlin" {
						t.Errorf("the console change was not corrected: %v", v)
					}
					return nil
				},
			},
		},
	})
}
