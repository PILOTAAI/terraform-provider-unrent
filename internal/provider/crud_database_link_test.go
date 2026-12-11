package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func svcLinkConfig(f *fakeAPI, apply bool) string {
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_database_link" "web" {
  environment = "production"
  database    = "main"
  service     = "web"
  apply       = %t
}
`, apply)
}

func svcLinks(f *fakeAPI) string {
	d, _ := f.get("svc_databases", "production/main")
	return fmt.Sprint(d["links"])
}

func TestDatabaseLinkLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	id := svcFakeServices(f)
	svcFakeEnv(f, id)
	svcFakeDatabases(f)
	f.set("svc_services", "production/web", svcService("production", "web", "ghcr.io/acme/web:1.0", id.Recipient().String()))
	f.set("svc_databases", "production/main", svcDatabase("production", "main", "postgres", "17", 1024, "local"))
	const res = "unrent_database_link.web"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if l := svcLinks(f); l != "[]" {
				t.Errorf("destroy left the link: %s", l)
			}
			// Unlinked, then (apply = true) the service reconfigured.
			if u, a := svcCalls(f, "unlinkDatabase"), svcCalls(f, "applyEnv"); u != 1 || a != 2 {
				t.Errorf("destroy: unlinkDatabase %d (want 1), applyEnv %d (want 2)", u, a)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: svcLinkConfig(f, true),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "production/main/web"),
					resource.TestCheckResourceAttr(res, "names.#", "5"),
					resource.TestCheckResourceAttr(res, "names.2", "DB_PASSWORD"),
					func(*terraform.State) error {
						if l := svcLinks(f); l != "[web]" {
							t.Errorf("links: %s", l)
						}
						if a := svcCalls(f, "applyEnv"); a != 1 {
							t.Errorf("applyEnv calls: %d, want 1", a)
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: svcLinkConfig(f, true)},
			// apply changes in place (nothing is sent).
			{
				Config: svcLinkConfig(f, false),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "production/main/web"),
					resource.TestCheckResourceAttr(res, "apply", "false"),
					func(*terraform.State) error {
						if l, u := svcCalls(f, "linkDatabase"), svcCalls(f, "unlinkDatabase"); l != 1 || u != 0 {
							t.Errorf("apply change: linkDatabase %d, unlinkDatabase %d", l, u)
						}
						return nil
					},
				),
			},
			// Unlinked in the console: the plan links it again (apply = false: no reconfiguration).
			{
				PreConfig: func() {
					d, _ := f.get("svc_databases", "production/main")
					d["links"] = []any{}
				},
				Config: svcLinkConfig(f, false),
				Check: func(*terraform.State) error {
					if l := svcLinks(f); l != "[web]" {
						t.Errorf("the console unlink was not corrected: %s", l)
					}
					if l, a := svcCalls(f, "linkDatabase"), svcCalls(f, "applyEnv"); l != 2 || a != 1 {
						t.Errorf("relink: linkDatabase %d (want 2), applyEnv %d (want 1)", l, a)
					}
					return nil
				},
			},
			{Config: svcLinkConfig(f, true)},
		},
	})
}
