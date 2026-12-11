package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestReleasesDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	id := svcFakeServices(f)
	s := svcService("staging", "web", "ghcr.io/acme/web:1.0", id.Recipient().String())
	svcRelease(s, "ghcr.io/acme/web:1.1")
	// A release made before config versions were recorded.
	rels := s["releases"].([]any)
	old := rels[1].(map[string]any)
	old["config_version"] = nil
	old["release"] = nil
	f.set("svc_services", "staging/web", s)
	cfg := f.providerConfig() + `data "unrent_releases" "staging" {
  environment = "staging"
  service     = "web"
}
`
	const ds = "data.unrent_releases.staging"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(ds, "live_digest", svcDigest("ghcr.io/acme/web:1.1")),
					resource.TestCheckResourceAttr(ds, "releases.#", "2"),
					resource.TestCheckResourceAttr(ds, "releases.0.digest", svcDigest("ghcr.io/acme/web:1.1")),
					resource.TestCheckResourceAttr(ds, "releases.0.release", "r2"),
					resource.TestCheckResourceAttr(ds, "releases.0.config_version", "2"),
					resource.TestCheckResourceAttr(ds, "releases.0.live", "true"),
					resource.TestCheckResourceAttr(ds, "releases.0.deployed_at", "1767225600001"),
					resource.TestCheckResourceAttr(ds, "releases.1.digest", svcDigest("ghcr.io/acme/web:1.0")),
					resource.TestCheckResourceAttr(ds, "releases.1.live", "false"),
					resource.TestCheckNoResourceAttr(ds, "releases.1.release"),
					resource.TestCheckNoResourceAttr(ds, "releases.1.config_version"),
				),
			},
			// A deploy in the console shows on the next read.
			{
				PreConfig: func() {
					s, _ := f.get("svc_services", "staging/web")
					svcRelease(s, "ghcr.io/acme/web:1.2")
				},
				Config: cfg,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(ds, "live_digest", svcDigest("ghcr.io/acme/web:1.2")),
					resource.TestCheckResourceAttr(ds, "releases.#", "3"),
					resource.TestCheckResourceAttr(ds, "releases.0.live", "true"),
					resource.TestCheckResourceAttr(ds, "releases.1.live", "false"),
				),
			},
			// An unknown service is an error, not an empty list.
			{
				Config:      f.providerConfig() + `data "unrent_releases" "x" {` + "\n  environment = \"staging\"\n  service = \"nope\"\n}\n",
				ExpectError: regexp.MustCompile(`Reading the service failed`),
			},
		},
	})
}
