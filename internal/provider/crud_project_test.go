package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// fakeProjects: create, get, rename, archive (destroy archives; an archived project reads as gone).
func fakeProjects(f *fakeAPI) {
	f.handle("createProject", func(f *fakeAPI, r req) (int, any) {
		p := map[string]any{"id": f.id("prj"), "name": r.Body["name"], "default": false, "archived": false, "environments": []string{}}
		f.coll("projects")[p["id"].(string)] = p
		return 201, p
	})
	f.handle("getProject", func(f *fakeAPI, r req) (int, any) {
		p, ok := f.coll("projects")[r.P["project"]]
		if !ok {
			return notFound()
		}
		return 200, p
	})
	f.handle("updateProject", func(f *fakeAPI, r req) (int, any) {
		p, ok := f.coll("projects")[r.P["project"]]
		if !ok {
			return notFound()
		}
		merge(p, r.Body, "name", "archived")
		return 200, p
	})
}

func TestProjectLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	fakeProjects(f)
	var id string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if p, _ := f.get("projects", id); p["archived"] != true {
				t.Errorf("destroy did not archive %s: %v", id, p)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `resource "unrent_project" "p" { name = "shop" }`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_project.p", "name", "shop"),
					resource.TestMatchResourceAttr("unrent_project.p", "id", projectRe),
					func(s *terraform.State) error {
						id = s.RootModule().Resources["unrent_project.p"].Primary.ID
						return nil
					},
				),
			},
			// Rename in place (same id).
			{
				Config: f.providerConfig() + `resource "unrent_project" "p" { name = "shop-eu" }`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_project.p", "name", "shop-eu"),
					func(s *terraform.State) error {
						if got := s.RootModule().Resources["unrent_project.p"].Primary.ID; got != id {
							t.Errorf("rename replaced the project: %s → %s", id, got)
						}
						return nil
					},
				),
			},
			// Import by id gives the same state.
			{ResourceName: "unrent_project.p", ImportState: true, ImportStateVerify: true, Config: f.providerConfig() + `resource "unrent_project" "p" { name = "shop-eu" }`},
			// Renamed in the console: the next plan shows the drift and apply corrects it.
			{
				PreConfig: func() {
					p, _ := f.get("projects", id)
					p["name"] = "renamed-in-console"
				},
				Config: f.providerConfig() + `resource "unrent_project" "p" { name = "shop-eu" }`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_project.p", "name", "shop-eu"),
					func(*terraform.State) error {
						if p, _ := f.get("projects", id); p["name"] != "shop-eu" {
							t.Errorf("the console rename was not corrected: %v", p["name"])
						}
						return nil
					},
				),
			},
		},
	})
}
