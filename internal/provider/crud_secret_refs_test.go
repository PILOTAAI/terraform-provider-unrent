package provider

// P22 C: secrets (docs/terraform-v2.md §3.C): references to a secret manager (kind ref) in unrent_service_variables
// and unrent_variables, through OpenTofu against the fake API: create, an empty plan, a changed reference in place, a
// plain variable becoming a reference, import, a reference changed in the console corrected, destroy removing only
// what the configuration owns; a name in two kinds is refused at plan time.

import (
	"fmt"
	"testing"

	"filippo.io/age"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestServiceVariablesReferences(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	id := svcFakeServices(f)
	svcFakeEnv(f, id)
	f.set("svc_services", "production/web", svcService("production", "web", "ghcr.io/acme/web:1.0", id.Recipient().String()))
	const res = "unrent_service_variables.web"
	cfg := func(plain, refs string) string {
		return f.providerConfig() + fmt.Sprintf(`resource "unrent_service_variables" "web" {
  environment = "production"
  service     = "web"
  variables   = {%s}
  references  = {%s}
}
`, plain, refs)
	}
	kindIs := func(name, kind, value string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if v := svcVar(f, name); v == nil || v["kind"] != kind || v["value"] != value {
				t.Errorf("%s: %v, want %s %q", name, v, kind, value)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			for _, n := range []string{"DB_PASSWORD", "API_KEY", "MODE"} {
				if v := svcVar(f, n); v != nil {
					t.Errorf("destroy left %s: %v", n, v)
				}
			}
			if v := svcVar(f, "CONSOLE_REF"); v == nil {
				t.Error("destroy removed a reference it does not own")
			}
			return nil
		},
		Steps: []resource.TestStep{
			// A name in two kinds, or something that is not a reference: refused at plan time, before anything is sent.
			{
				Config:      cfg(`MODE = "fast"`, `MODE = "ref+vault://secret/a#k"`),
				PlanOnly:    true,
				ExpectError: secretSourceErrRe("MODE is in both variables and references"),
			},
			{
				Config:      cfg(`MODE = "fast"`, `DB_PASSWORD = "vault://secret/a#k"`),
				PlanOnly:    true,
				ExpectError: secretSourceErrRe("a reference such as ref+vault://secret/app#password"),
			},
			{
				Config: cfg(`MODE = "fast", API_KEY = "plain-for-now"`, `DB_PASSWORD = "ref+vault://secret/{env}/web#password"`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "references.DB_PASSWORD", "ref+vault://secret/{env}/web#password"),
					resource.TestCheckResourceAttr(res, "variables.%", "2"),
					resource.TestCheckResourceAttr(res, "secret_names.#", "0"),
					kindIs("DB_PASSWORD", "ref", "ref+vault://secret/{env}/web#password"),
					kindIs("MODE", "plain", "fast"),
				),
			},
			// A changed reference, and API_KEY moving from a plain value to a reference: in place.
			{
				Config:           cfg(`MODE = "fast"`, `DB_PASSWORD = "ref+vault://secret/{env}/web#pw2", API_KEY = "ref+vault-eu://kv/api#key"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "variables.%", "1"),
					resource.TestCheckResourceAttr(res, "references.%", "2"),
					kindIs("DB_PASSWORD", "ref", "ref+vault://secret/{env}/web#pw2"),
					kindIs("API_KEY", "ref", "ref+vault-eu://kv/api#key"),
				),
			},
			{
				ResourceName: res, ImportState: true, ImportStateVerify: true,
				Config: cfg(`MODE = "fast"`, `DB_PASSWORD = "ref+vault://secret/{env}/web#pw2", API_KEY = "ref+vault-eu://kv/api#key"`),
			},
			// In the console: a managed reference changed, another added. Apply puts ours back and leaves the other.
			{
				PreConfig: func() {
					e, _ := f.get("svc_env", "production/web")
					vs := e["vars"].(map[string]any)
					vs["DB_PASSWORD"] = map[string]any{"kind": "ref", "value": "ref+vault://secret/other#password"}
					vs["CONSOLE_REF"] = map[string]any{"kind": "ref", "value": "ref+vault://secret/console#k"}
				},
				Config:           cfg(`MODE = "fast"`, `DB_PASSWORD = "ref+vault://secret/{env}/web#pw2", API_KEY = "ref+vault-eu://kv/api#key"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "references.%", "2"),
					kindIs("DB_PASSWORD", "ref", "ref+vault://secret/{env}/web#pw2"),
					kindIs("CONSOLE_REF", "ref", "ref+vault://secret/console#k"),
				),
			},
		},
	})
}

func TestEnvironmentVariablesReferences(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	staging, _ := age.GenerateX25519Identity()
	envsFakeVariables(f, map[string]*age.X25519Identity{"staging": staging}, nil)
	const res = "unrent_variables.v"
	cfg := func(refs string) string {
		return f.providerConfig() + `
resource "unrent_variables" "v" {
  scope       = "environment"
  environment = "staging"
  variables   = { LOG_FORMAT = "json" }
  references  = {` + refs + `}
}
`
	}
	refIs := func(name, want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			v, ok := f.get("vars", "environment/staging/"+name)
			if want == "" {
				if ok {
					t.Errorf("%s left: %v", name, v)
				}
				return nil
			}
			if !ok || v["kind"] != "ref" || v["value"] != want {
				t.Errorf("%s: %v, want ref %q", name, v, want)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("vars"); n != 0 {
				t.Errorf("destroy left %d variables", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(`API_TOKEN = "ref+doppler://acme/stg/API_TOKEN", DB_URL = "ref+vault://kv/{env}/db#url"`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "references.API_TOKEN", "ref+doppler://acme/stg/API_TOKEN"),
					resource.TestCheckResourceAttr(res, "variables.LOG_FORMAT", "json"),
					refIs("API_TOKEN", "ref+doppler://acme/stg/API_TOKEN"), refIs("DB_URL", "ref+vault://kv/{env}/db#url"),
				),
			},
			{
				Config: cfg(`API_TOKEN = "ref+doppler://acme/stg/API_TOKEN_2"`),
				Check:  resource.ComposeTestCheckFunc(refIs("API_TOKEN", "ref+doppler://acme/stg/API_TOKEN_2"), refIs("DB_URL", "")),
			},
			{ResourceName: res, ImportState: true, ImportStateId: "environment/staging", ImportStateVerify: true, Config: cfg(`API_TOKEN = "ref+doppler://acme/stg/API_TOKEN_2"`)},
			{
				PreConfig: func() {
					f.set("vars", "environment/staging/API_TOKEN", map[string]any{"name": "API_TOKEN", "kind": "ref", "value": "ref+doppler://acme/prd/API_TOKEN"})
				},
				Config:           cfg(`API_TOKEN = "ref+doppler://acme/stg/API_TOKEN_2"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check:            refIs("API_TOKEN", "ref+doppler://acme/stg/API_TOKEN_2"),
			},
		},
	})
}
