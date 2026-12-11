package provider

import (
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func baseSpecFakeAPI(f *fakeAPI) {
	f.coll("base_specs")["prj_shop0001/web"] = map[string]any{
		"port": float64(8080), "memory_mb": nil, "health": map[string]any{"type": "tcp"},
		"root_dir": nil, "dockerfile": nil, "watch": []any{}, "isolation": "standard", "gpu": nil,
	}
	f.handle("getBaseSpec", func(f *fakeAPI, r req) (int, any) {
		key := r.P["project"] + "/" + r.P["name"]
		base, ok := f.coll("base_specs")[key]
		if !ok {
			return notFound()
		}
		return 200, map[string]any{"project": r.P["project"], "service": r.P["name"], "base": base, "environments": []any{}}
	})
	f.handle("setBaseSpec", func(f *fakeAPI, r req) (int, any) {
		key := r.P["project"] + "/" + r.P["name"]
		base, ok := f.coll("base_specs")[key]
		if !ok {
			return notFound()
		}
		spec, _ := r.Body["spec"].(map[string]any)
		for k, v := range spec {
			base[k] = v
		}
		return 200, map[string]any{"base": base, "affected": []any{}}
	})
}

func TestServiceBaseSpecLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	baseSpecFakeAPI(f)
	cfg := func(port, memory int, health string) string {
		return f.providerConfig() + `resource "unrent_service_base_spec" "web" {
  project_id = "prj_shop0001"
  service    = "web"
  port       = ` + fmtInt(port) + `
  memory_mb  = ` + fmtInt(memory) + `
  isolation  = "strict"
  watch_paths = ["src/**"]
  health = {
    type = "` + health + `"
    path = ` + map[bool]string{true: `"/health"`, false: "null"}[health == "http"] + `
  }
}
`
	}
	v1, v2 := cfg(8080, 512, "tcp"), cfg(9090, 1024, "http")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: v1, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_service_base_spec.web", "id", "prj_shop0001/web"),
				resource.TestCheckResourceAttr("unrent_service_base_spec.web", "port", "8080"),
				resource.TestCheckResourceAttr("unrent_service_base_spec.web", "health.type", "tcp"),
				resource.TestCheckResourceAttr("unrent_service_base_spec.web", "watch_paths.#", "1"),
			)},
			{Config: v2, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_service_base_spec.web", "port", "9090"),
				resource.TestCheckResourceAttr("unrent_service_base_spec.web", "memory_mb", "1024"),
				resource.TestCheckResourceAttr("unrent_service_base_spec.web", "health.path", "/health"),
			)},
			{ResourceName: "unrent_service_base_spec.web", ImportState: true, ImportStateId: "prj_shop0001/web", ImportStateVerify: true, Config: v2},
			{PreConfig: func() {
				f.mu.Lock()
				f.coll("base_specs")["prj_shop0001/web"]["port"] = float64(1234)
				f.mu.Unlock()
			}, Config: v2, Check: func(*terraform.State) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				if got := f.coll("base_specs")["prj_shop0001/web"]["port"]; got != float64(9090) {
					t.Errorf("drift was not corrected: %v", got)
				}
				return nil
			}},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.coll("base_specs")["prj_shop0001/web"]; !ok {
				t.Error("destroy removed the intrinsic base instead of only forgetting it")
			}
			return nil
		},
	})
}

func fmtInt(v int) string { return strconv.Itoa(v) }
