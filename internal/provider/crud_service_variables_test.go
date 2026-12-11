package provider

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// svcFakeEnv: a service's variables (getEnv, setEnv, applyEnv). Secrets arrive sealed; the fake opens them with
// the service's identity into svc_plain (what the server would run with) and counts each send in svc_sent.
func svcFakeEnv(f *fakeAPI, id *age.X25519Identity) {
	vars := func(f *fakeAPI, key string) map[string]any {
		e, ok := f.coll("svc_env")[key]
		if !ok {
			e = map[string]any{"version": 1, "vars": map[string]any{}}
			f.coll("svc_env")[key] = e
		}
		return e
	}
	answer := func(e map[string]any) map[string]any {
		vs := e["vars"].(map[string]any)
		names := make([]string, 0, len(vs))
		for k := range vs {
			names = append(names, k)
		}
		sort.Strings(names)
		out := []any{}
		for _, n := range names {
			v := vs[n].(map[string]any)
			row := map[string]any{"name": n, "kind": v["kind"], "value": nil}
			if v["kind"] == "plain" || v["kind"] == "ref" { // P22 C: secrets (a reference is shown as is)
				row["value"] = v["value"]
			}
			out = append(out, row)
		}
		return map[string]any{"version": e["version"], "vars": out}
	}
	f.handle("getEnv", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		if _, ok := f.coll("svc_services")[key]; !ok {
			return notFound()
		}
		return 200, answer(vars(f, key))
	})
	f.handle("setEnv", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		if _, ok := f.coll("svc_services")[key]; !ok {
			return notFound()
		}
		e := vars(f, key)
		vs := e["vars"].(map[string]any)
		set, _ := r.Body["set"].(map[string]any)
		for name, x := range set {
			v := x.(map[string]any)
			switch v["kind"] {
			case "plain":
				vs[name] = map[string]any{"kind": "plain", "value": v["value"]}
			case "secret":
				sealed, _ := v["sealed"].(string)
				if _, has := v["value"]; has || !strings.HasPrefix(sealed, armor.Header) {
					return 400, map[string]any{"error": "secret_not_sealed"}
				}
				rd, err := age.Decrypt(armor.NewReader(strings.NewReader(sealed)), id)
				if err != nil {
					return 400, map[string]any{"error": "unsealable", "detail": err.Error()}
				}
				plain, _ := io.ReadAll(rd)
				vs[name] = map[string]any{"kind": "secret", "sealed": sealed}
				f.coll("svc_plain")[key+"/"+name] = map[string]any{"value": string(plain)}
				sent := f.coll("svc_sent")
				if sent[name] == nil {
					sent[name] = map[string]any{"n": 0}
				}
				sent[name]["n"] = sent[name]["n"].(int) + 1
			case "ref": // P22 C: secrets
				ref, _ := v["value"].(string)
				if !strings.HasPrefix(ref, "ref+") || v["sealed"] != nil {
					return 400, map[string]any{"error": "bad_ref"}
				}
				vs[name] = map[string]any{"kind": "ref", "value": ref}
			default:
				return 400, map[string]any{"error": "bad_kind"}
			}
		}
		del, _ := r.Body["delete"].([]any)
		for _, n := range del {
			delete(vs, n.(string))
		}
		e["version"] = e["version"].(int) + 1
		return 200, answer(e)
	})
	f.handle("applyEnv", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("svc_services")[r.P["env"]+"/"+r.P["name"]]; !ok {
			return notFound()
		}
		return 201, map[string]any{"deployment": svcDeployment(f)}
	})
}

// svcVar is a variable of production/web in the fake (nil if unset).
func svcVar(f *fakeAPI, name string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.coll("svc_env")["production/web"]
	if !ok {
		return nil
	}
	v, _ := e["vars"].(map[string]any)[name].(map[string]any)
	return v
}

func svcSecretSent(f *fakeAPI, name string) (int, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	if s, ok := f.coll("svc_sent")[name]; ok {
		n = s["n"].(int)
	}
	p, _ := f.coll("svc_plain")["production/web/"+name]["value"].(string)
	return n, p
}

func svcVarsConfig(f *fakeAPI, plain, secret, version string) string {
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_service_variables" "web" {
  environment     = "production"
  service         = "web"
  variables       = {%s}
  secrets_wo      = { API_KEY = %q }
  secrets_version = %q
}
`, plain, secret, version)
}

func TestServiceVariablesLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	id := svcFakeServices(f)
	svcFakeEnv(f, id)
	bodies := svcRecordBodies(f)
	f.set("svc_services", "production/web", svcService("production", "web", "ghcr.io/acme/web:1.0", id.Recipient().String()))
	const res = "unrent_service_variables.web"
	secrets := []string{"s3cr3t-one-plaintext", "s3cr3t-two-plaintext"}
	// No secret in any request body (only sealed), and none in the state; secrets_wo is null there.
	noPlaintext := func(s *terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, b := range *bodies {
			for _, p := range secrets {
				if strings.Contains(b, p) {
					t.Errorf("a request body carries a secret in plaintext: %s", b)
				}
			}
		}
		for k, v := range s.RootModule().Resources[res].Primary.Attributes {
			for _, p := range secrets {
				if strings.Contains(v, p) {
					t.Errorf("state attribute %s holds a secret", k)
				}
			}
			if strings.HasPrefix(k, "secrets_wo") {
				t.Errorf("state holds %s = %q (write-only)", k, v)
			}
		}
		return nil
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			for _, n := range []string{"LOG_LEVEL", "API_KEY", "REGION"} {
				if v := svcVar(f, n); v != nil {
					t.Errorf("destroy left %s: %v", n, v)
				}
			}
			if v := svcVar(f, "OTHER"); v == nil || v["value"] != "console" {
				t.Errorf("destroy removed a variable it does not own: %v", v)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: svcVarsConfig(f, `LOG_LEVEL = "info", REGION = "eu"`, secrets[0], "1"),
				Check: resource.ComposeTestCheckFunc(
					noPlaintext,
					resource.TestCheckResourceAttr(res, "id", "production/web"),
					resource.TestCheckResourceAttr(res, "variables.LOG_LEVEL", "info"),
					resource.TestCheckResourceAttr(res, "variables.REGION", "eu"),
					resource.TestCheckResourceAttr(res, "secret_names.#", "1"),
					resource.TestCheckResourceAttr(res, "secret_names.0", "API_KEY"),
					resource.TestCheckNoResourceAttr(res, "secrets_wo"),
					resource.TestCheckResourceAttr(res, "secrets_version", "1"),
					func(*terraform.State) error {
						if n, p := svcSecretSent(f, "API_KEY"); n != 1 || p != sealedFor(fakeOrg, "production", "app.secret", "API_KEY", secrets[0]) {
							t.Errorf("API_KEY: sent %d times, the server opened %q", n, p)
						}
						if n := svcCalls(f, "applyEnv"); n != 1 {
							t.Errorf("applyEnv calls: %d, want 1", n)
						}
						return nil
					},
				),
			},
			// A plain change and a removed variable in place; a new secret value without a new secrets_version is
			// not sent (write-only values are not compared).
			{
				Config: svcVarsConfig(f, `LOG_LEVEL = "debug"`, secrets[1], "1"),
				Check: resource.ComposeTestCheckFunc(
					noPlaintext,
					resource.TestCheckResourceAttr(res, "id", "production/web"),
					resource.TestCheckResourceAttr(res, "variables.%", "1"),
					resource.TestCheckResourceAttr(res, "variables.LOG_LEVEL", "debug"),
					func(*terraform.State) error {
						if v := svcVar(f, "REGION"); v != nil {
							t.Errorf("REGION was not deleted: %v", v)
						}
						if v := svcVar(f, "LOG_LEVEL"); v["value"] != "debug" {
							t.Errorf("LOG_LEVEL: %v", v)
						}
						if n, p := svcSecretSent(f, "API_KEY"); n != 1 || p != sealedFor(fakeOrg, "production", "app.secret", "API_KEY", secrets[0]) {
							t.Errorf("API_KEY re-sent without a version bump: sent %d, opened %q", n, p)
						}
						return nil
					},
				),
			},
			// A new secrets_version sends the secrets again.
			{
				Config: svcVarsConfig(f, `LOG_LEVEL = "debug"`, secrets[1], "2"),
				Check: resource.ComposeTestCheckFunc(
					noPlaintext,
					resource.TestCheckResourceAttr(res, "secrets_version", "2"),
					func(*terraform.State) error {
						if n, p := svcSecretSent(f, "API_KEY"); n != 2 || p != sealedFor(fakeOrg, "production", "app.secret", "API_KEY", secrets[1]) {
							t.Errorf("secrets_version bump: sent %d, opened %q", n, p)
						}
						return nil
					},
				),
			},
			{
				ResourceName: res, ImportState: true, ImportStateVerify: true, Config: svcVarsConfig(f, `LOG_LEVEL = "debug"`, secrets[1], "2"),
				// secrets_version is the configuration's own marker: the API has no such value to import.
				ImportStateVerifyIgnore: []string{"secrets_version"},
			},
			// In the console: LOG_LEVEL changed, the managed secret deleted, another variable added. The plan
			// shows both; apply corrects LOG_LEVEL, sends the secret again and leaves OTHER alone.
			{
				PreConfig: func() {
					e, _ := f.get("svc_env", "production/web")
					vs := e["vars"].(map[string]any)
					vs["LOG_LEVEL"] = map[string]any{"kind": "plain", "value": "trace"}
					delete(vs, "API_KEY")
					vs["OTHER"] = map[string]any{"kind": "plain", "value": "console"}
				},
				Config: svcVarsConfig(f, `LOG_LEVEL = "debug"`, secrets[1], "2"),
				Check: resource.ComposeTestCheckFunc(
					noPlaintext,
					resource.TestCheckResourceAttr(res, "variables.%", "1"),
					resource.TestCheckResourceAttr(res, "secrets_version", "2"),
					func(*terraform.State) error {
						if v := svcVar(f, "LOG_LEVEL"); v["value"] != "debug" {
							t.Errorf("the console change was not corrected: %v", v)
						}
						if n, p := svcSecretSent(f, "API_KEY"); n != 3 || p != sealedFor(fakeOrg, "production", "app.secret", "API_KEY", secrets[1]) || svcVar(f, "API_KEY") == nil {
							t.Errorf("the deleted secret was not sent again: sent %d, opened %q", n, p)
						}
						if v := svcVar(f, "OTHER"); v["value"] != "console" {
							t.Errorf("OTHER was touched: %v", v)
						}
						return nil
					},
				),
			},
		},
	})
}
