package provider

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// orgFakeStatus: the status page (orgStatusPage, key "page"; absent until first set) and its components
// (orgComponents, by id). getStatusPage and setStatusPage answer { page, components } as the API does.
func orgFakeStatus(f *fakeAPI) {
	view := func(f *fakeAPI) map[string]any {
		cs := []map[string]any{}
		for _, c := range f.coll("orgComponents") {
			cs = append(cs, c)
		}
		slices.SortFunc(cs, func(a, b map[string]any) int {
			if d := a["position"].(int) - b["position"].(int); d != 0 {
				return d
			}
			return strings.Compare(a["id"].(string), b["id"].(string))
		})
		var page any
		if p, ok := f.coll("orgStatusPage")["page"]; ok {
			page = p
		}
		return map[string]any{"page": page, "components": cs}
	}
	f.handle("getStatusPage", func(f *fakeAPI, r req) (int, any) { return 200, view(f) })
	f.handle("setStatusPage", func(f *fakeAPI, r req) (int, any) {
		p, ok := f.coll("orgStatusPage")["page"]
		if !ok {
			p = map[string]any{"slug": nil, "title": "", "description": nil, "enabled": false, "url": nil, "dns_error": nil}
			f.coll("orgStatusPage")["page"] = p
		}
		merge(p, r.Body, "slug", "title", "description", "enabled")
		if s, ok := p["slug"].(string); ok {
			p["url"] = "https://status-" + s + ".unrent.page"
		}
		return 200, view(f)
	})
	f.handle("createStatusComponent", func(f *fakeAPI, r req) (int, any) {
		c := map[string]any{"id": f.id("cmp"), "position": len(f.coll("orgComponents")), "state": "operational"}
		orgApplyComponent(c, r.Body)
		f.coll("orgComponents")[c["id"].(string)] = c
		return 201, c
	})
	f.handle("updateStatusComponent", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("orgComponents")[r.P["component"]]
		if !ok {
			return notFound()
		}
		orgApplyComponent(c, r.Body)
		if p, ok := r.Body["position"].(float64); ok {
			c["position"] = int(p)
		}
		return 200, c
	})
	f.handle("deleteStatusComponent", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("orgComponents")[r.P["component"]]; !ok {
			return notFound()
		}
		delete(f.coll("orgComponents"), r.P["component"])
		return 200, map[string]any{"removed": r.P["component"]}
	})
}

// orgApplyComponent applies a create or update body: a key present with null clears that part.
func orgApplyComponent(c, b map[string]any) {
	merge(c, b, "name", "description")
	if v, ok := b["service"]; ok {
		c["env"], c["service"] = nil, nil
		if s, ok := v.(map[string]any); ok {
			c["env"], c["service"] = s["env"], s["name"]
		}
	}
	if v, ok := b["probe"]; ok {
		c["probe_host"], c["probe_path"] = nil, nil
		if p, ok := v.(map[string]any); ok {
			c["probe_host"], c["probe_path"] = p["host"], "/"
			if s, ok := p["path"].(string); ok {
				c["probe_path"] = s
			}
		}
	}
	for _, k := range []string{"description", "env", "service", "probe_host", "probe_path"} {
		if _, ok := c[k]; !ok {
			c[k] = nil
		}
	}
}

func TestOrgStatusPageLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	orgFakeStatus(f)
	cfg := func(title, extra string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_status_page" "s" {
  slug  = "acme"
  title = %q
  %s
}
`, title, extra)
	}
	page := func() map[string]any { p, _ := f.get("orgStatusPage", "page"); return p }
	wantID := fakeOrg + "/status-page"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		// Destroy unpublishes: the page stays (address, title) with enabled false.
		CheckDestroy: func(*terraform.State) error {
			if p := page(); p["enabled"] != false || p["slug"] != "acme" {
				t.Errorf("destroy did not unpublish the page: %v", p)
			}
			if c := orgCalls(f); c[len(c)-1] != "setStatusPage" {
				t.Errorf("destroy did not end with setStatusPage: %v", c)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg("Acme status", ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_status_page.s", "id", wantID),
					resource.TestCheckResourceAttr("unrent_status_page.s", "enabled", "true"),
					resource.TestCheckResourceAttr("unrent_status_page.s", "url", "https://status-acme.unrent.page"),
					resource.TestCheckNoResourceAttr("unrent_status_page.s", "description"),
				),
			},
			// Title and description in place (the id is fixed: one page per organisation).
			{
				Config:           cfg("Acme Cloud status", `description = "Live status of Acme Cloud"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_status_page.s", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_status_page.s", "id", wantID),
					resource.TestCheckResourceAttr("unrent_status_page.s", "description", "Live status of Acme Cloud"),
					func(*terraform.State) error {
						if p := page(); p["title"] != "Acme Cloud status" || p["description"] != "Live status of Acme Cloud" {
							t.Errorf("the fake has %v", p)
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_status_page.s", ImportState: true, ImportStateVerify: true, ImportStateId: wantID, Config: cfg("Acme Cloud status", `description = "Live status of Acme Cloud"`)},
			// Unpublished and retitled in the console: detected and corrected.
			{
				PreConfig: func() {
					p := page()
					p["enabled"], p["title"] = false, "changed in console"
				},
				Config:           cfg("Acme Cloud status", `description = "Live status of Acme Cloud"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_status_page.s", plancheck.ResourceActionUpdate)}},
				Check: func(*terraform.State) error {
					if p := page(); p["enabled"] != true || p["title"] != "Acme Cloud status" {
						t.Errorf("the console change was not corrected: %v", p)
					}
					return nil
				},
			},
			// Description removed from the configuration: cleared on the page.
			{
				Config: cfg("Acme Cloud status", ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr("unrent_status_page.s", "description"),
					func(*terraform.State) error {
						if p := page(); p["description"] != nil {
							t.Errorf("the description was not cleared: %v", p["description"])
						}
						return nil
					},
				),
			},
		},
	})
}
