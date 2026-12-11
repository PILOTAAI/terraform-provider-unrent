package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func serviceVolumesFakeAPI(f *fakeAPI) {
	f.handle("getServiceVolumes", func(f *fakeAPI, r req) (int, any) {
		o, ok := f.coll("service_volumes")[r.P["env"]+"/"+r.P["name"]]
		if !ok {
			return notFound()
		}
		return 200, o
	})
	f.handle("setServiceVolumes", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		o := map[string]any{"volumes": r.Body["volumes"]}
		f.coll("service_volumes")[key] = o
		return 200, o
	})
}

func TestServiceVolumesLifecycleAndValidation(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	serviceVolumesFakeAPI(f)
	config := func(volume, mount string) string {
		return f.providerConfig() + `resource "unrent_service_volumes" "web" {
  environment = "production"
  service     = "web"
  mounts = [{
    volume = "` + volume + `"
    path   = "` + mount + `"
  }]
}
`
	}
	v1, v2 := config("files", "/var/lib/app"), config("cache", "/data/cache")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: config("files", "/etc/app"), ExpectError: regexp.MustCompile(`System paths cannot be mounted`)},
			{Config: f.providerConfig() + `resource "unrent_service_volumes" "web" {
  environment = "production"
  service     = "web"
  mounts = [
    { volume = "files", path = "/data" },
    { volume = "cache", path = "/data" }
  ]
}
`, ExpectError: regexp.MustCompile(`Mount paths must be unique`)},
			{Config: v1, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_service_volumes.web", "id", "production/web"),
				resource.TestCheckResourceAttr("unrent_service_volumes.web", "mounts.#", "1"),
				resource.TestCheckTypeSetElemNestedAttrs("unrent_service_volumes.web", "mounts.*", map[string]string{"volume": "files", "path": "/var/lib/app"}),
			)},
			{Config: v2, Check: resource.TestCheckTypeSetElemNestedAttrs("unrent_service_volumes.web", "mounts.*", map[string]string{"volume": "cache", "path": "/data/cache"})},
			{ResourceName: "unrent_service_volumes.web", ImportState: true, ImportStateId: "production/web", ImportStateVerify: true, Config: v2},
			{PreConfig: func() {
				f.set("service_volumes", "production/web", map[string]any{"volumes": []any{map[string]any{"volume": "files", "path": "/console-drift"}}})
			}, Config: v2, Check: func(*terraform.State) error {
				o, _ := f.get("service_volumes", "production/web")
				mounts, _ := o["volumes"].([]any)
				if len(mounts) != 1 || mounts[0].(map[string]any)["path"] != "/data/cache" {
					t.Errorf("drift was not corrected: %#v", o)
				}
				return nil
			}},
		},
		CheckDestroy: func(*terraform.State) error {
			o, ok := f.get("service_volumes", "production/web")
			if !ok {
				t.Fatal("destroy should clear the service mounts, not remove the service relationship")
			}
			mounts, _ := o["volumes"].([]any)
			if len(mounts) != 0 {
				t.Errorf("destroy left mounts behind: %#v", o)
			}
			return nil
		},
	})
}
