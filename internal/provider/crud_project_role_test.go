package provider

import (
	"fmt"
	"slices"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// orgFakeMembers: the organisation's members (collection orgMembers, by user id) and project role overrides
// (orgOverrides, keyed <project>/<user>). Owners and admins keep their role everywhere, as in the API.
func orgFakeMembers(f *fakeAPI) {
	f.handle("listMembers", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"members": orgSortedMembers(f)}
	})
	f.handle("listProjectMembers", func(f *fakeAPI, r req) (int, any) {
		if p, ok := f.coll("projects")[r.P["project"]]; !ok || p["archived"] == true {
			return notFound()
		}
		out := []map[string]any{}
		for _, m := range orgSortedMembers(f) {
			pm := map[string]any{"id": m["id"], "name": m["name"], "email": m["email"], "org_role": m["role"], "override": nil, "role": m["role"], "approver": m["approver"]}
			if o, ok := f.coll("orgOverrides")[r.P["project"]+"/"+m["id"].(string)]; ok {
				pm["override"], pm["role"] = o["role"], o["role"]
			}
			out = append(out, pm)
		}
		return 200, map[string]any{"members": out}
	})
	f.handle("setProjectRole", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("projects")[r.P["project"]]; !ok {
			return notFound()
		}
		m, ok := f.coll("orgMembers")[r.P["user"]]
		if !ok {
			return notFound()
		}
		if m["role"] == "owner" || m["role"] == "admin" {
			return 409, map[string]any{"error": "conflict", "detail": "owners and admins keep their role in every project"}
		}
		f.coll("orgOverrides")[r.P["project"]+"/"+r.P["user"]] = map[string]any{"role": r.Body["role"]}
		return 200, map[string]any{"id": m["id"], "name": m["name"], "email": m["email"], "org_role": m["role"], "override": r.Body["role"], "role": r.Body["role"], "approver": m["approver"]}
	})
	f.handle("removeProjectRole", func(f *fakeAPI, r req) (int, any) {
		delete(f.coll("orgOverrides"), r.P["project"]+"/"+r.P["user"])
		return 200, map[string]any{"ok": true}
	})
}

func orgSortedMembers(f *fakeAPI) []map[string]any {
	out := []map[string]any{}
	for _, m := range f.coll("orgMembers") {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["id"].(string) < out[j]["id"].(string) })
	return out
}

// orgSeedMembers adds an owner, a developer and a viewer and returns their ids in that order.
func orgSeedMembers(f *fakeAPI) (owner, dev, viewer string) {
	owner, dev, viewer = f.id("usr"), f.id("usr"), f.id("usr")
	f.set("orgMembers", owner, map[string]any{"id": owner, "name": "Ada Owner", "email": "ada@acme.dev", "role": "owner", "approver": true, "has_passkey": true})
	f.set("orgMembers", dev, map[string]any{"id": dev, "name": "Dev Eloper", "email": "dev@acme.dev", "role": "developer", "approver": false, "has_passkey": true})
	f.set("orgMembers", viewer, map[string]any{"id": viewer, "name": "Vi Ewer", "email": "vi@acme.dev", "role": "viewer", "approver": false, "has_passkey": false})
	return
}

func TestOrgProjectRoleLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	fakeProjects(f)
	orgFakeMembers(f)
	_, dev, viewer := orgSeedMembers(f)
	var prj string
	cfg := func(user, role string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_project" "p" { name = "shop" }
resource "unrent_project_role" "r" {
  project_id = unrent_project.p.id
  user_id    = %q
  role       = %q
}
`, user, role)
	}
	override := func(user string) any {
		o, ok := f.get("orgOverrides", prj+"/"+user)
		if !ok {
			return nil
		}
		return o["role"]
	}
	keepPrj := func(s *terraform.State) error {
		prj = s.RootModule().Resources["unrent_project.p"].Primary.ID
		return nil
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("orgOverrides"); n != 0 {
				t.Errorf("destroy left %d overrides", n)
			}
			if !slices.Contains(orgCalls(f), "removeProjectRole") {
				t.Errorf("destroy did not call removeProjectRole")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(viewer, "developer"),
				Check: resource.ComposeTestCheckFunc(
					keepPrj,
					resource.TestCheckResourceAttrPair("unrent_project_role.r", "project_id", "unrent_project.p", "id"),
					resource.TestCheckResourceAttr("unrent_project_role.r", "role", "developer"),
					func(s *terraform.State) error {
						if got, want := s.RootModule().Resources["unrent_project_role.r"].Primary.ID, prj+"/"+viewer; got != want {
							t.Errorf("id %s, want %s", got, want)
						}
						if o := override(viewer); o != "developer" {
							t.Errorf("override in the fake: %v", o)
						}
						return nil
					},
				),
			},
			// A new role: in place (same id).
			{
				Config:           cfg(viewer, "admin"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_project_role.r", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_project_role.r", "role", "admin"),
					func(s *terraform.State) error {
						if got := s.RootModule().Resources["unrent_project_role.r"].Primary.ID; got != prj+"/"+viewer {
							t.Errorf("the role change replaced the resource: %s", got)
						}
						if o := override(viewer); o != "admin" {
							t.Errorf("override in the fake: %v", o)
						}
						return nil
					},
				),
			},
			// Another member (user_id is RequiresReplace): the old override goes, the new one is set.
			{
				Config:           cfg(dev, "admin"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_project_role.r", plancheck.ResourceActionDestroyBeforeCreate)}},
				Check: resource.ComposeTestCheckFunc(
					func(s *terraform.State) error {
						if got := s.RootModule().Resources["unrent_project_role.r"].Primary.ID; got != prj+"/"+dev {
							t.Errorf("id %s after replacement", got)
						}
						if o := override(viewer); o != nil {
							t.Errorf("the old member keeps an override: %v", o)
						}
						if o := override(dev); o != "admin" {
							t.Errorf("the new member's override: %v", o)
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_project_role.r", ImportState: true, ImportStateVerify: true, Config: cfg(dev, "admin")},
			// Lowered in the console: detected and corrected.
			{
				PreConfig: func() { f.set("orgOverrides", prj+"/"+dev, map[string]any{"role": "viewer"}) },
				Config:    cfg(dev, "admin"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("unrent_project_role.r", plancheck.ResourceActionUpdate),
				}},
				Check: func(*terraform.State) error {
					if o := override(dev); o != "admin" {
						t.Errorf("the console change was not corrected: %v", o)
					}
					return nil
				},
			},
			// Removed in the console: the resource is gone from the refresh and apply sets it again.
			{
				PreConfig: func() {
					f.mu.Lock()
					delete(f.coll("orgOverrides"), prj+"/"+dev)
					f.mu.Unlock()
				},
				Config:           cfg(dev, "admin"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_project_role.r", plancheck.ResourceActionCreate)}},
				Check: func(*terraform.State) error {
					if o := override(dev); o != "admin" {
						t.Errorf("the removed override was not set again: %v", o)
					}
					return nil
				},
			},
		},
	})
}
