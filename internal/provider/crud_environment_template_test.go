package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// envsFakeTemplates: as the API, POST answers the template without its spec (201 {template}); GET one answers it with
// the spec; DELETE removes it. Templates live in "templates" by id; their project is kept to scope lookups.
func envsFakeTemplates(f *fakeAPI) {
	view := func(t map[string]any, full bool) map[string]any {
		out := map[string]any{}
		for k, v := range t {
			if k == "spec" && !full {
				continue
			}
			out[k] = v
		}
		return out
	}
	f.handle("createEnvironmentTemplate", func(f *fakeAPI, r req) (int, any) {
		from, _ := r.Body["from"].(string)
		t := map[string]any{"id": f.id("etp"), "project": r.P["project"], "name": r.Body["name"], "from_env": from, "created_by": "usr_fake0000000000000", "created_at": 1767225600000,
			"services": []any{"web", "worker"}, "databases": []any{"main"}, "secret_names": []any{"DB_PASSWORD"},
			"spec": map[string]any{
				"services":  []any{map[string]any{"name": "web", "image": "ghcr.io/acme/web", "port": 8080}, map[string]any{"name": "worker", "image": "ghcr.io/acme/worker"}},
				"databases": []any{map[string]any{"name": "main", "engine": "postgres"}},
				"variables": map[string]any{"LOG_FORMAT": map[string]any{"kind": "plain", "value": "json"}, "DB_PASSWORD": map[string]any{"kind": "secret"}},
			}}
		f.coll("templates")[t["id"].(string)] = t
		return 201, map[string]any{"template": view(t, false)}
	})
	f.handle("getEnvironmentTemplate", func(f *fakeAPI, r req) (int, any) {
		t, ok := f.coll("templates")[r.P["etp"]]
		if !ok || t["project"] != r.P["project"] {
			return notFound()
		}
		return 200, map[string]any{"template": view(t, true)}
	})
	f.handle("deleteEnvironmentTemplate", func(f *fakeAPI, r req) (int, any) {
		t, ok := f.coll("templates")[r.P["etp"]]
		if !ok || t["project"] != r.P["project"] {
			return notFound()
		}
		delete(f.coll("templates"), r.P["etp"])
		return 200, map[string]any{"deleted": r.P["etp"]}
	})
}

func TestEnvironmentTemplateLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	envsFakeTemplates(f)
	envsFakeEnvironments(f)
	f.set("environments", "staging", envsEnvironment("staging", "staging"))
	cfg := func(name string) string {
		return f.providerConfig() + `
resource "unrent_environment_template" "t" {
  project_id       = "prj_default"
  name             = "` + name + `"
  from_environment = "staging"
}
`
	}
	// An environment made from the template (template_id is create-time).
	withEnv := cfg("review") + `
resource "unrent_environment" "r" {
  name        = "review"
  template_id = unrent_environment_template.t.id
}
`
	var first, second string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("templates"); n != 0 {
				t.Errorf("destroy left %d templates", n)
			}
			if _, ok := f.get("environments", "review"); ok {
				t.Errorf("destroy left the environment made from the template")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg("baseline"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr("unrent_environment_template.t", "id", regexpMust(`^etp_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr("unrent_environment_template.t", "from_environment", "staging"),
					// The spec comes from GET (POST answers without it).
					resource.TestCheckResourceAttrWith("unrent_environment_template.t", "spec", func(v string) error {
						if !regexpMust(`"image":"ghcr.io/acme/web"`).MatchString(v) {
							t.Errorf("spec %s", v)
						}
						return nil
					}),
					func(s *terraform.State) error {
						first = envsStateID(s, "unrent_environment_template.t")
						return nil
					},
				),
			},
			{ResourceName: "unrent_environment_template.t", ImportState: true, ImportStateIdFunc: func(*terraform.State) (string, error) { return "prj_default/" + first, nil }, ImportStateVerify: true, Config: cfg("baseline")},
			// A template is a snapshot: a new name saves a new one and deletes the old.
			{
				Config: cfg("review"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_environment_template.t", "name", "review"),
					func(s *terraform.State) error {
						second = envsStateID(s, "unrent_environment_template.t")
						if second == first {
							t.Errorf("renaming did not replace the template")
						}
						if _, ok := f.get("templates", first); ok {
							t.Errorf("the replaced template %s was not deleted", first)
						}
						return nil
					},
				),
			},
			// Deleted in the console: the next plan saves it again (a new id).
			{
				PreConfig: func() {
					f.mu.Lock()
					delete(f.coll("templates"), second)
					f.mu.Unlock()
				},
				Config: cfg("review"),
				Check: func(s *terraform.State) error {
					id := envsStateID(s, "unrent_environment_template.t")
					if _, ok := f.get("templates", id); !ok || id == second {
						t.Errorf("the template deleted in the console was not saved again: %s", id)
					}
					return nil
				},
			},
			{
				Config: withEnv,
				Check: func(s *terraform.State) error {
					e, ok := f.get("environments", "review")
					if !ok || e["template"] != envsStateID(s, "unrent_environment_template.t") {
						t.Errorf("the environment was not created from the template: %v", e)
					}
					return nil
				},
			},
		},
	})
}
