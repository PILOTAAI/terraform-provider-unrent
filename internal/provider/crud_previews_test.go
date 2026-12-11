package provider

import (
	"fmt"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// fakePreviews: the organisation's preview limits ("previews"/"limits") and each repository service's preview settings
// ("previewSettings" by env/name; "web" in production is a repository service, "img" is not). PUTs merge the fields
// sent, as the API does; settings answer {settings, limits}.
func fakePreviews(f *fakeAPI) {
	f.coll("previews")["limits"] = map[string]any{"max_open": 5, "memory_mb": 512, "build_memory_mb": 1024}
	f.coll("previewSettings")["production/web"] = map[string]any{"enabled": false, "config_from": "production", "allow_secrets": []any{}, "agent_id": nil}
	f.handle("getPreviewLimits", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"limits": f.coll("previews")["limits"]}
	})
	f.handle("setPreviewLimits", func(f *fakeAPI, r req) (int, any) {
		l := f.coll("previews")["limits"]
		merge(l, r.Body, "max_open", "memory_mb", "build_memory_mb")
		return 200, map[string]any{"limits": l}
	})
	settings := func(r req) (map[string]any, bool) {
		s, ok := f.coll("previewSettings")[r.P["env"]+"/"+r.P["name"]]
		return s, ok
	}
	f.handle("getPreviewSettings", func(f *fakeAPI, r req) (int, any) {
		s, ok := settings(r)
		if !ok {
			return notFound()
		}
		return 200, map[string]any{"settings": s, "limits": f.coll("previews")["limits"]}
	})
	f.handle("setPreviewSettings", func(f *fakeAPI, r req) (int, any) {
		s, ok := settings(r)
		if !ok {
			return 404, map[string]any{"error": "previews are for services built from a repository"}
		}
		if a, ok := r.Body["allow_secrets"].([]any); ok {
			names := []string{}
			for _, n := range a {
				names = append(names, n.(string))
			}
			sort.Strings(names)
			r.Body["allow_secrets"] = names
		}
		merge(s, r.Body, "enabled", "config_from", "allow_secrets", "agent_id")
		return 200, map[string]any{"settings": s, "limits": f.coll("previews")["limits"]}
	})
}

func TestPreviewLimitsLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	fakePreviews(f)
	cfg := func(body string) string {
		return f.providerConfig() + "resource \"unrent_preview_limits\" \"l\" {\n" + body + "\n}\n"
	}
	v1 := cfg(`  max_open = 2`)
	v2 := cfg(`  max_open        = 3
  memory_mb       = 1024
  build_memory_mb = 2048`)
	limits := func() map[string]any { l, _ := f.get("previews", "limits"); return l }
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if l := limits(); fmt.Sprint(l["max_open"], l["memory_mb"], l["build_memory_mb"]) != "5 512 1024" {
				t.Errorf("destroy did not put the defaults back: %v", l)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_preview_limits.l", "id", fakeOrg+"/preview-limits"),
					resource.TestCheckResourceAttr("unrent_preview_limits.l", "max_open", "2"),
					resource.TestCheckResourceAttr("unrent_preview_limits.l", "memory_mb", "512"),
					func(*terraform.State) error {
						if l := limits(); l["max_open"] != float64(2) {
							t.Errorf("fake after create: %v", l)
						}
						return nil
					},
				),
			},
			{Config: v1, PlanOnly: true},
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_preview_limits.l", "build_memory_mb", "2048"),
					func(*terraform.State) error {
						if l := limits(); fmt.Sprint(l["max_open"], l["memory_mb"], l["build_memory_mb"]) != "3 1024 2048" {
							t.Errorf("fake after update: %v", l)
						}
						return nil
					},
				),
			},
			{ResourceName: "unrent_preview_limits.l", ImportState: true, ImportStateId: fakeOrg + "/preview-limits", ImportStateVerify: true, Config: v2},
			// Changed in the console: corrected by the next apply.
			{
				PreConfig: func() { limits()["max_open"] = 1 },
				Config:    v2,
				Check: func(*terraform.State) error {
					if l := limits(); l["max_open"] != float64(3) {
						t.Errorf("the console change was not corrected: %v", l)
					}
					return nil
				},
			},
		},
	})
}

func TestPreviewSettingsLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	fakePreviews(f)
	cfg := func(body string) string {
		return f.providerConfig() + "resource \"unrent_preview_settings\" \"web\" {\n  environment = \"production\"\n  service     = \"web\"\n" + body + "\n}\n"
	}
	v1 := cfg(``)
	v2 := cfg(`  config_from   = "staging"
  allow_secrets = ["STRIPE_TEST_KEY", "API_TOKEN"]
  server_id     = "agt_aaaaaaaaaaaaaaaa"`)
	settings := func() map[string]any { s, _ := f.get("previewSettings", "production/web"); return s }
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			s := settings()
			if s["enabled"] != false || s["config_from"] != "production" || fmt.Sprint(s["allow_secrets"]) != "[]" || s["agent_id"] != nil {
				t.Errorf("destroy did not turn previews off: %v", s)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_preview_settings.web", "id", "production/web"),
					resource.TestCheckResourceAttr("unrent_preview_settings.web", "enabled", "true"),
					resource.TestCheckResourceAttr("unrent_preview_settings.web", "config_from", "production"),
					resource.TestCheckResourceAttr("unrent_preview_settings.web", "allow_secrets.#", "0"),
					resource.TestCheckNoResourceAttr("unrent_preview_settings.web", "server_id"),
					func(*terraform.State) error {
						if s := settings(); s["enabled"] != true {
							t.Errorf("fake after create: %v", s)
						}
						return nil
					},
				),
			},
			{Config: v1, PlanOnly: true},
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_preview_settings.web", "config_from", "staging"),
					resource.TestCheckTypeSetElemAttr("unrent_preview_settings.web", "allow_secrets.*", "API_TOKEN"),
					resource.TestCheckResourceAttr("unrent_preview_settings.web", "server_id", "agt_aaaaaaaaaaaaaaaa"),
					func(*terraform.State) error {
						s := settings()
						if fmt.Sprint(s["allow_secrets"]) != "[API_TOKEN STRIPE_TEST_KEY]" || s["agent_id"] != "agt_aaaaaaaaaaaaaaaa" {
							t.Errorf("fake after update: %v", s)
						}
						return nil
					},
				),
			},
			{Config: v2, PlanOnly: true},
			{ResourceName: "unrent_preview_settings.web", ImportState: true, ImportStateId: "production/web", ImportStateVerify: true, Config: v2},
			// Back to the defaults: config_from is the service's environment again, no secret, the service's server.
			{
				Config: v1,
				Check: func(*terraform.State) error {
					s := settings()
					if s["config_from"] != "production" || fmt.Sprint(s["allow_secrets"]) != "[]" || s["agent_id"] != nil {
						t.Errorf("fake after going back to the defaults: %v", s)
					}
					return nil
				},
			},
		},
	})
}

func TestPreviewSettingsOfAnImageServiceFail(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	fakePreviews(f)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config:      f.providerConfig() + "resource \"unrent_preview_settings\" \"img\" {\n  environment = \"production\"\n  service     = \"img\"\n}\n",
			ExpectError: regexpMust(`previews are for services built from a\s+repository`),
		}},
	})
}
