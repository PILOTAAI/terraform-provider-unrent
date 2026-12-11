package provider

import (
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestOrgStatusComponentLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	orgFakeStatus(f)
	// A component made in the console before: a new one goes after it.
	seed := f.id("cmp")
	f.set("orgComponents", seed, map[string]any{"id": seed, "name": "Website", "description": nil, "position": 0, "env": nil, "service": nil, "probe_host": "acme.dev", "probe_path": "/", "state": "operational"})
	cmpRe := regexp.MustCompile(`^cmp_[0-9a-f]{20}$`)
	const create = `
resource "unrent_status_component" "api" {
  name    = "API"
  service = { environment = "production", name = "api" }
}
resource "unrent_status_component" "docs" {
  name     = "Docs"
  position = 7
  probe    = { host = "docs.acme.dev", path = "/healthz" }
  # Created after api, so the positions the API assigns are deterministic (Terraform creates in parallel).
  depends_on = [unrent_status_component.api]
}
`
	const updated = `
resource "unrent_status_component" "api" {
  name        = "Public API"
  description = "REST and webhooks"
  position    = 3
  service     = { environment = "production", name = "api" }
  probe       = { host = "api.acme.dev" }
}
resource "unrent_status_component" "docs" {
  name     = "Docs"
  position = 7
  probe    = { host = "docs.acme.dev", path = "/healthz" }
  # Created after api, so the positions the API assigns are deterministic (Terraform creates in parallel).
  depends_on = [unrent_status_component.api]
}
`
	var apiID, docsID string
	cmp := func(id string) map[string]any { c, _ := f.get("orgComponents", id); return c }
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("orgComponents", apiID); ok {
				t.Errorf("destroy did not remove %s", apiID)
			}
			if _, ok := f.get("orgComponents", docsID); ok {
				t.Errorf("destroy did not remove %s", docsID)
			}
			if _, ok := f.get("orgComponents", seed); !ok {
				t.Errorf("destroy removed the console's component")
			}
			if !slices.Contains(orgCalls(f), "deleteStatusComponent") {
				t.Errorf("destroy did not call deleteStatusComponent")
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Created last (position 1); docs asks for position 7, which the provider sets with a follow-up update.
			{
				Config: f.providerConfig() + create,
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr("unrent_status_component.api", "id", cmpRe),
					resource.TestCheckResourceAttr("unrent_status_component.api", "position", "1"),
					resource.TestCheckResourceAttr("unrent_status_component.api", "state", "operational"),
					resource.TestCheckResourceAttr("unrent_status_component.api", "service.environment", "production"),
					resource.TestCheckNoResourceAttr("unrent_status_component.api", "probe"),
					resource.TestCheckResourceAttr("unrent_status_component.docs", "position", "7"),
					resource.TestCheckResourceAttr("unrent_status_component.docs", "probe.path", "/healthz"),
					func(s *terraform.State) error {
						apiID = s.RootModule().Resources["unrent_status_component.api"].Primary.ID
						docsID = s.RootModule().Resources["unrent_status_component.docs"].Primary.ID
						if c := cmp(docsID); c["position"] != 7 || c["probe_host"] != "docs.acme.dev" {
							t.Errorf("docs in the fake: %v", c)
						}
						return nil
					},
				),
			},
			// Name, description, position and a probe (path defaults to /) in place.
			{
				Config:           f.providerConfig() + updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_status_component.api", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_status_component.api", "probe.path", "/"),
					func(s *terraform.State) error {
						if got := s.RootModule().Resources["unrent_status_component.api"].Primary.ID; got != apiID {
							t.Errorf("the change replaced the component: %s → %s", apiID, got)
						}
						c := cmp(apiID)
						if c["name"] != "Public API" || c["description"] != "REST and webhooks" || c["position"] != 3 || c["probe_host"] != "api.acme.dev" || c["probe_path"] != "/" || c["service"] != "api" {
							t.Errorf("the fake has %v", c)
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_status_component.api", ImportState: true, ImportStateVerify: true, Config: f.providerConfig() + updated},
			// Renamed and its probe dropped in the console: detected and corrected.
			{
				PreConfig: func() {
					c := cmp(apiID)
					c["name"], c["probe_host"], c["probe_path"] = "renamed-in-console", nil, nil
				},
				Config:           f.providerConfig() + updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_status_component.api", plancheck.ResourceActionUpdate)}},
				Check: func(*terraform.State) error {
					if c := cmp(apiID); c["name"] != "Public API" || c["probe_host"] != "api.acme.dev" {
						t.Errorf("the console change was not corrected: %v", c)
					}
					return nil
				},
			},
			// The service link removed from the configuration: cleared on the component.
			{
				Config: f.providerConfig() + `
resource "unrent_status_component" "api" {
  name     = "Public API"
  position = 3
  probe    = { host = "api.acme.dev" }
}
resource "unrent_status_component" "docs" {
  name     = "Docs"
  position = 7
  probe    = { host = "docs.acme.dev", path = "/healthz" }
  # Created after api, so the positions the API assigns are deterministic (Terraform creates in parallel).
  depends_on = [unrent_status_component.api]
}
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr("unrent_status_component.api", "service"),
					resource.TestCheckNoResourceAttr("unrent_status_component.api", "description"),
					func(*terraform.State) error {
						if c := cmp(apiID); c["service"] != nil || c["env"] != nil || c["description"] != nil {
							t.Errorf("the service link or description was not cleared: %v", c)
						}
						return nil
					},
				),
			},
		},
	})
}
