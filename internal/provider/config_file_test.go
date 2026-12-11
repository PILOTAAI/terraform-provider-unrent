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

// P22 A5 (docs/terraform-v2.md): fields an unrent.toml sets are the file's. The provider says so at plan time for a
// service and its variables (it reads …/config-file), turns the API's 409 managed_by_file into what to do everywhere
// else, and sends the audited override_file only when the configuration says override_file = true.

const a5Commit = "0123456789abcdef0123456789abcdef01234567"

// a5File makes production/web governed by an unrent.toml that sets these fields (scope service, e.g. "port",
// "var:LOG_LEVEL", or "env:<env>:<NAME>" for an environment variable), wrapping the existing handlers so a write
// to one of them answers 409 managed_by_file unless the body (or ?override_file) says override_file. Returns a
// pointer to the number of overrides the fake accepted.
func a5File(f *fakeAPI, fields ...string) *int {
	owned := map[string]bool{}
	var managed []map[string]any
	for _, fl := range fields {
		owned[fl] = true
		if strings.HasPrefix(fl, "env:") {
			p := strings.SplitN(fl, ":", 3)
			managed = append(managed, map[string]any{"field": p[2], "scope": "environment", "owner": p[1]})
		} else {
			managed = append(managed, map[string]any{"field": fl, "scope": "service", "owner": "production/web"})
		}
	}
	overrides := new(int)
	refuse := func(hit []string) (int, any) {
		return 409, map[string]any{"error": "managed_by_file", "fields": hit, "file": map[string]any{"path": "unrent.toml", "commit": a5Commit, "env": "production", "service": "web"},
			"detail": "set by unrent.toml @ " + a5Commit[:12] + ": change the file, or send override_file: true (shown as drift until the file applies again)"}
	}
	guard := func(op string, touched func(r req) []string) {
		next := f.handlers[op]
		f.handle(op, func(f *fakeAPI, r req) (int, any) {
			var hit []string
			for _, fl := range touched(r) {
				if owned[fl] {
					hit = append(hit, fl)
				}
			}
			if len(hit) > 0 {
				if r.Body["override_file"] != true && r.Q.Get("override_file") != "true" {
					return refuse(hit)
				}
				*overrides++
			}
			delete(r.Body, "override_file")
			return next(f, r)
		})
	}
	f.handle("getConfigFile", func(f *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["name"] != "web" {
			return 200, map[string]any{"file": nil, "managed": []any{}, "drift": []any{}}
		}
		return 200, map[string]any{"file": map[string]any{"path": "unrent.toml", "commit": a5Commit}, "managed": managed, "drift": []any{}}
	})
	if f.handlers["setServiceSpec"] != nil {
		guard("setServiceSpec", func(r req) []string { return keysOf(r.Body) })
	}
	if f.handlers["setEnv"] != nil {
		guard("setEnv", func(r req) []string {
			var out []string
			if set, ok := r.Body["set"].(map[string]any); ok {
				for k := range set {
					out = append(out, "var:"+k)
				}
			}
			if del, ok := r.Body["delete"].([]any); ok {
				for _, k := range del {
					out = append(out, fmt.Sprint("var:", k))
				}
			}
			return out
		})
	}
	for _, op := range []string{"setEnvironmentVariable", "deleteEnvironmentVariable"} {
		if f.handlers[op] != nil {
			guard(op, func(r req) []string { return []string{"env:" + r.P["env"] + ":" + r.P["var"]} })
		}
	}
	return overrides
}

func keysOf(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

var a5PlanError = regexp.MustCompile(`(?s)Set by unrent\.toml.*unrent\.toml @ 0123456789ab.*override_file = true`)

func TestConfigFileOwnsServiceFieldsAtPlanTime(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeServices(f)
	overrides := a5File(f, "port")
	cfg := func(port int, override string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_service" "web" {
  environment = "production"
  name        = "web"
  server_id   = %q
  image       = "ghcr.io/acme/web:1.0"
  port        = %d
  %s
}`, svcAgent, port, override)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg(8080, "")},
			// The file sets the port: refused at plan time, naming the file and the fix; nothing is sent.
			{Config: cfg(9090, ""), PlanOnly: true, ExpectError: a5PlanError},
			{
				Config: cfg(9090, ""), ExpectError: a5PlanError,
				Check: func(*terraform.State) error { return nil },
			},
			// override_file = true: the change is made with the audited override.
			{
				Config: cfg(9090, "override_file = true"),
				Check: func(*terraform.State) error {
					if s, _ := f.get("svc_services", "production/web"); fmt.Sprint(s["port"]) != "9090" {
						t.Errorf("port %v", s["port"])
					}
					if *overrides != 1 {
						t.Errorf("overrides: %d, want 1", *overrides)
					}
					return nil
				},
			},
		},
	})
	if n := countCalls(f, "setServiceSpec"); n != 1 {
		t.Errorf("setServiceSpec calls: %d, want 1 (the refused plans send nothing)", n)
	}
}

func TestConfigFileOwnsServiceVariablesAtPlanTime(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	id := svcFakeServices(f)
	svcFakeEnv(f, id)
	f.set("svc_services", "production/web", svcService("production", "web", "ghcr.io/acme/web:1.0", id.Recipient().String()))
	overrides := a5File(f, "var:LOG_LEVEL")
	cfg := func(vars, override string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_service_variables" "web" {
  environment = "production"
  service     = "web"
  variables   = {%s}
  %s
}`, vars, override)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			// Variables the file does not set are fine.
			{Config: cfg(`REGION = "eu"`, "")},
			// One it sets: refused at plan time (the resource exists or not).
			{Config: cfg(`REGION = "eu", LOG_LEVEL = "debug"`, ""), ExpectError: a5PlanError},
			{
				Config: cfg(`REGION = "eu", LOG_LEVEL = "debug"`, "override_file = true"),
				Check: func(*terraform.State) error {
					if v := svcVar(f, "LOG_LEVEL"); v == nil || v["value"] != "debug" {
						t.Errorf("LOG_LEVEL %v", v)
					}
					if *overrides != 1 {
						t.Errorf("overrides: %d, want 1", *overrides)
					}
					return nil
				},
			},
		},
	})
	// The refused step sent nothing: setEnv ran for the first apply, the override and the final destroy only.
	if n := countCalls(f, "setEnv"); n != 3 {
		t.Errorf("setEnv calls: %d, want 3 (the refusal is at plan time): %v", n, f.calls)
	}
}

// Environment variables have no per-service view to read at plan time: the API's 409 becomes the same guidance at
// apply (never a bare "409 managed_by_file"), and override_file = true sends the override, also on delete.
func TestConfigFileOwnsEnvironmentVariablesAtApply(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	staging, _ := age.GenerateX25519Identity()
	envsFakeVariables(f, map[string]*age.X25519Identity{"staging": staging}, nil)
	overrides := a5File(f, "env:staging:REGION")
	cfg := func(vars, override string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_variables" "v" {
  scope       = "environment"
  environment = "staging"
  variables   = {%s}
  %s
}`, vars, override)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg(`REGION = "eu"`, ""), ExpectError: a5PlanError},
			{Config: cfg(`REGION = "eu"`, "override_file = true")},
			// Removing it from the configuration deletes it, with the override.
			{
				Config: cfg(`OTHER = "x"`, "override_file = true"),
				Check: func(*terraform.State) error {
					if *overrides != 2 {
						t.Errorf("overrides: %d, want 2 (set, then delete)", *overrides)
					}
					return nil
				},
			},
		},
	})
}
