package provider

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// fakeTemplateStacks: the catalog's "kuma" (version 3: TITLE and REGION with defaults, the secret API_KEY, a setup
// gate) deployed as stacks ("stacks" by env/name). Secrets and the gate password must arrive sealed to the server;
// the fake opens them with its identity ("stackSecrets", "stackGate"). The first deployment's prepare step is held
// for an approval once; a change redeploys ("stackUpdates" counts them); removing is a held compose.remove.
func fakeTemplateStacks(f *fakeAPI, agent string, id *age.X25519Identity) {
	orgFakeJobs(f)
	defaults := map[string]any{"TITLE": "Status", "REGION": "eu"}
	open := func(s any) (string, error) {
		a, _ := s.(string)
		if !strings.HasPrefix(a, "-----BEGIN AGE ENCRYPTED FILE-----") {
			return "", fmt.Errorf("not age armor")
		}
		rd, err := age.Decrypt(armor.NewReader(strings.NewReader(a)), id)
		if err != nil {
			return "", err
		}
		b, _ := io.ReadAll(rd)
		return string(b), nil
	}
	f.handle("listStorageTargets", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"servers": []map[string]any{{"agent_id": agent, "name": "apps-1", "recipient": id.Recipient().String(), "recipient_attestation": attested(agent, id.Recipient().String())}}, "targets": []any{}}
	})
	f.handle("getTemplate", func(f *fakeAPI, r req) (int, any) {
		if r.P["template"] != "kuma" {
			return notFound()
		}
		return 200, map[string]any{"template": map[string]any{"id": "kuma", "version": 3, "variables": []any{
			map[string]any{"name": "TITLE", "type": "string", "default": "Status"},
			map[string]any{"name": "REGION", "type": "string", "default": "eu"},
			map[string]any{"name": "API_KEY", "type": "secret"},
		}}}
	})
	newDep := func(hold bool) map[string]any {
		d := map[string]any{"id": f.id("dep"), "state": "succeeded", "error": nil, "steps": []any{}}
		if hold {
			job := f.id("job")
			d["state"] = "pending_approval"
			d["steps"] = []any{map[string]any{"name": "prepare", "job_id": job, "state": "pending_approval"}}
			f.coll("orgJobs")[job] = map[string]any{"kind": "db.create", "polls": 0, "hold": true, "effect": func() { d["state"] = "succeeded" }}
		}
		f.coll("deps")[d["id"].(string)] = d
		return d
	}
	f.handle("getDeployment", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("deps")[r.P["deployment"]]
		if !ok {
			return notFound()
		}
		return 200, d
	})
	putSecrets := func(key string, body any) (int, any) {
		s, _ := body.(map[string]any)
		for k, v := range s {
			p, err := open(v)
			if err != nil {
				return 400, map[string]any{"error": "secrets." + k + ": " + err.Error()}
			}
			if f.coll("stackSecrets")[key] == nil {
				f.coll("stackSecrets")[key] = map[string]any{}
			}
			f.coll("stackSecrets")[key][k] = p
		}
		return 0, nil
	}
	view := func(key string) map[string]any {
		s := f.coll("stacks")[key]
		names := []any{}
		for k := range f.coll("stackSecrets")[key] {
			names = append(names, map[string]any{"name": k, "source": "sealed"})
		}
		s["secret_variables"] = names
		return s
	}
	f.handle("deployTemplate", func(f *fakeAPI, r req) (int, any) {
		if r.P["template"] != "kuma" || r.Body["agent_id"] != agent {
			return notFound()
		}
		key := r.P["env"] + "/" + r.Body["name"].(string)
		if _, ok := f.coll("stacks")[key]; ok {
			return 409, map[string]any{"error": "a service named " + r.Body["name"].(string) + " already exists"}
		}
		if st, b := putSecrets(key, r.Body["secrets"]); st != 0 {
			return st, b
		}
		g, _ := r.Body["setup_gate"].(map[string]any)
		pw, err := open(g["password"])
		if err != nil {
			return 400, map[string]any{"error": "setup_gate.password: " + err.Error()}
		}
		f.coll("stackGate")[key] = map[string]any{"password": pw}
		vals := map[string]any{}
		for k, v := range defaults {
			vals[k] = v
		}
		if v, ok := r.Body["variables"].(map[string]any); ok {
			for k, x := range v {
				vals[k] = x
			}
		}
		d := newDep(true)
		f.coll("stacks")[key] = map[string]any{
			"env": r.P["env"], "name": r.Body["name"], "template": "kuma", "template_name": "Kuma", "version": 3, "latest_version": 3, "update_available": false, "retired": false,
			"digest": "sha256:" + strings.Repeat("c", 64), "agent_id": agent, "storage_id": r.Body["storage_id"], "domain": r.Body["domain"],
			"address": "https://" + r.Body["name"].(string) + ".example.dev", "variables": vals, "gate": map[string]any{"state": "closed", "username": "setup"},
			"deployment": map[string]any{"id": d["id"], "state": d["state"], "steps": []any{}},
		}
		return 201, map[string]any{"deployment": d, "stack": view(key)}
	})
	f.handle("getTemplateStack", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		if _, ok := f.coll("stacks")[key]; !ok {
			return notFound()
		}
		return 200, view(key)
	})
	f.handle("updateTemplateStack", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		s, ok := f.coll("stacks")[key]
		if !ok {
			return notFound()
		}
		if v, ok := r.Body["version"]; ok && v != float64(3) {
			return 409, map[string]any{"error": fmt.Sprintf("version %v of Kuma is not in the catalog: a redeploy runs version 3", v)}
		}
		vals := s["variables"].(map[string]any)
		if v, ok := r.Body["variables"].(map[string]any); ok {
			for k, x := range v {
				if x == nil {
					vals[k] = defaults[k]
				} else {
					vals[k] = x
				}
			}
		}
		if st, b := putSecrets(key, r.Body["secrets"]); st != 0 {
			return st, b
		}
		f.coll("stackUpdates")[f.id("upd")] = r.Body
		d := newDep(false)
		s["deployment"] = map[string]any{"id": d["id"], "state": d["state"], "steps": []any{}}
		return 201, map[string]any{"deployment": d, "stack": view(key)}
	})
	f.handle("setTemplateGatePassword", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		if _, ok := f.coll("stacks")[key]; !ok {
			return notFound()
		}
		pw, err := open(r.Body["password"])
		if err != nil {
			return 400, map[string]any{"error": "password: " + err.Error()}
		}
		f.coll("stackGate")[key] = map[string]any{"password": pw}
		return 200, map[string]any{"gate": f.coll("stacks")[key]["gate"]}
	})
	f.handle("deleteTemplateStack", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		if _, ok := f.coll("stacks")[key]; !ok {
			return notFound()
		}
		if r.Body["confirm"] != r.P["name"] {
			return 400, map[string]any{"error": "type the stack's name to confirm"}
		}
		f.coll("stackRemovals")[key] = r.Body
		return orgStartJob(f, "compose.remove", "stack:"+key, true, func() { delete(f.coll("stacks"), key) })
	})
}

func TestTemplateStackLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ident, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	agent := "agt_00000000000000000077"
	fakeTemplateStacks(f, agent, ident)
	bodies := orgRecordBodies(f)
	const res = "unrent_template_stack.kuma"
	cfg := func(vars, version, key, secretsVersion, pw, gateVersion string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_template_stack" "kuma" {
  environment                 = "production"
  name                        = "status"
  template                    = "kuma"
  version                     = %s
  server_id                   = %q
  domain                      = "status.example.com"
  variables                   = %s
  secrets_wo                  = { API_KEY = %q }
  secrets_version             = %q
  setup_gate_password_wo      = %q
  setup_gate_version = %q
}
`, version, agent, vars, key, secretsVersion, pw, gateVersion)
	}
	v1 := cfg(`{ TITLE = "Ops" }`, "3", "key-one-plaintext", "1", "gate-one-plaintext", "1")
	v2 := cfg(`{ TITLE = "Ops 2", REGION = "us" }`, "3", "key-two-plaintext", "2", "gate-one-plaintext", "1")
	v3 := cfg(`{ TITLE = "Ops 2", REGION = "us" }`, "3", "key-two-plaintext", "2", "gate-two-plaintext", "2")
	v4 := cfg(`{ TITLE = "Ops 2" }`, "3", "key-two-plaintext", "2", "gate-two-plaintext", "2")
	v5 := cfg(`{ TITLE = "Ops 2" }`, "4", "key-two-plaintext", "2", "gate-two-plaintext", "2")
	stack := func() map[string]any { s, _ := f.get("stacks", "production/status"); return s }
	updates := func() int { return f.count("stackUpdates") }
	plaintext := []string{"key-one-plaintext", "key-two-plaintext", "gate-one-plaintext", "gate-two-plaintext"}
	noPlaintext := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			for _, p := range plaintext {
				if strings.Contains(b, p) {
					t.Errorf("a plaintext secret was sent: %s", b)
				}
			}
		}
		for k, v := range s.RootModule().Resources[res].Primary.Attributes {
			if strings.HasPrefix(k, "secrets_wo") || strings.HasPrefix(k, "setup_gate_password_wo") {
				t.Errorf("state has the write-only attribute %s", k)
			}
			for _, p := range plaintext {
				if strings.Contains(v, p) {
					t.Errorf("state attribute %s holds a secret", k)
				}
			}
		}
		return nil
	}
	opened := func(c, k, want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if v, _ := f.get(c, "production/status"); v[k] != want {
				t.Errorf("the server opened %s %s = %v, want %s", c, k, v[k], want)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if stack() != nil {
				t.Errorf("destroy left the stack")
			}
			if rm, _ := f.get("stackRemovals", "production/status"); rm["volumes"] != "keep" || rm["confirm"] != "status" {
				t.Errorf("destroy sent %v", rm)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "production/status"),
					resource.TestCheckResourceAttr(res, "version", "3"),
					resource.TestCheckResourceAttr(res, "latest_version", "3"),
					resource.TestCheckResourceAttr(res, "storage_id", "local"),
					resource.TestCheckResourceAttr(res, "variables.%", "1"),
					resource.TestCheckResourceAttr(res, "all_variables.REGION", "eu"),
					resource.TestCheckResourceAttr(res, "all_variables.TITLE", "Ops"),
					resource.TestCheckResourceAttr(res, "secret_names.0", "API_KEY"),
					resource.TestCheckResourceAttr(res, "gate_state", "closed"),
					resource.TestCheckResourceAttr(res, "address", "https://status.example.dev"),
					resource.TestCheckResourceAttr(res, "domain", "status.example.com"),
					opened("stackSecrets", "API_KEY", "key-one-plaintext"),
					opened("stackGate", "password", "gate-one-plaintext"),
					noPlaintext,
					func(*terraform.State) error {
						// The first deployment's held step was waited for (its job polled until approved).
						j := 0
						for _, c := range orgCalls(f) {
							if c == "getJob" {
								j++
							}
						}
						if j < 2 {
							t.Errorf("the held step was not waited for: %d job polls", j)
						}
						return nil
					},
				),
			},
			{Config: v1, PlanOnly: true},
			// New values and a new secret: one redeploy.
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "all_variables.REGION", "us"),
					resource.TestCheckResourceAttr(res, "variables.TITLE", "Ops 2"),
					opened("stackSecrets", "API_KEY", "key-two-plaintext"),
					opened("stackGate", "password", "gate-one-plaintext"),
					noPlaintext,
					func(*terraform.State) error {
						if n := updates(); n != 1 {
							t.Errorf("%d redeploys, want 1", n)
						}
						return nil
					},
				),
			},
			// A new gate password: its own call, no redeploy.
			{
				Config: v3,
				Check: resource.ComposeTestCheckFunc(
					opened("stackGate", "password", "gate-two-plaintext"),
					noPlaintext,
					func(*terraform.State) error {
						if n := updates(); n != 1 {
							t.Errorf("%d redeploys, want 1", n)
						}
						return nil
					},
				),
			},
			// REGION no longer set here: back to its default.
			{
				Config: v4,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "all_variables.REGION", "eu"),
					resource.TestCheckResourceAttr(res, "variables.%", "1"),
					func(*terraform.State) error {
						if n := updates(); n != 2 {
							t.Errorf("%d redeploys, want 2", n)
						}
						return nil
					},
				),
			},
			{Config: v4, PlanOnly: true},
			// A version the catalog does not have is refused by the API, naming the one it has.
			{Config: v5, ExpectError: regexpMust(`a redeploy runs version 3`)},
			{ResourceName: res, ImportState: true, ImportStateId: "production/status", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"secrets_version", "setup_gate_version"}, Config: v4},
			// Changed in the console: corrected by the next apply.
			{
				PreConfig: func() { stack()["variables"].(map[string]any)["TITLE"] = "someone else" },
				Config:    v4,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "all_variables.TITLE", "Ops 2"),
					func(*terraform.State) error {
						if v := stack()["variables"].(map[string]any)["TITLE"]; v != "Ops 2" {
							t.Errorf("the console change was not corrected: %v", v)
						}
						return nil
					},
				),
			},
		},
	})
}
