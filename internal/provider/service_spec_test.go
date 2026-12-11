package provider

import (
	"fmt"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// P22 A3 (docs/terraform-v2.md): port, memory and the health check change in place: PUT …/spec writes them (a new
// config version) and POST …/env/apply applies it, under the environment's own gates; the service is never deleted
// and created again. With a new image in the same apply, the deployment carries the new config instead.
func a3FakeServices(f *fakeAPI) {
	key := func(env, name string) string { return env + "/" + name }
	f.handle("createService", func(f *fakeAPI, r req) (int, any) {
		s := map[string]any{"env": r.Body["env"], "name": r.Body["name"], "agent_id": r.Body["agent_id"], "image": r.Body["image"], "port": r.Body["port"], "memory_mb": r.Body["memory_mb"], "state": "running", "health": map[string]any{"type": "tcp", "path": ""}, "source": map[string]any{"type": "image"}, "config_version": 1}
		if h, ok := r.Body["health"].(map[string]any); ok {
			s["health"] = h
		}
		f.coll("services")[key(fmt.Sprint(s["env"]), fmt.Sprint(s["name"]))] = s
		return 201, map[string]any{"deployment": map[string]any{"id": f.id("dep"), "state": "queued"}}
	})
	f.handle("getService", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("services")[key(r.P["env"], r.P["name"])]
		if !ok {
			return notFound()
		}
		return 200, s
	})
	f.handle("getDeployment", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"id": r.P["deployment"], "state": "succeeded", "steps": []any{}}
	})
	f.handle("setServiceSpec", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("services")[key(r.P["env"], r.P["name"])]
		if !ok {
			return notFound()
		}
		merge(s, r.Body, "port", "memory_mb", "health")
		s["config_version"] = s["config_version"].(int) + 1
		return 200, map[string]any{"env": r.P["env"], "service": r.P["name"]}
	})
	f.handle("applyEnv", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("services")[key(r.P["env"], r.P["name"])]
		if !ok {
			return notFound()
		}
		s["applied_version"] = s["config_version"]
		return 200, map[string]any{"deployment": map[string]any{"id": f.id("dep"), "state": "queued"}}
	})
	f.handle("deploy", func(f *fakeAPI, r req) (int, any) {
		s := f.coll("services")[key(r.P["env"], r.P["name"])]
		s["image"] = r.Body["image"]
		s["applied_version"] = s["config_version"]
		return 201, map[string]any{"deployment": map[string]any{"id": f.id("dep"), "state": "queued"}}
	})
	f.handle("deleteService", func(f *fakeAPI, r req) (int, any) {
		delete(f.coll("services"), key(r.P["env"], r.P["name"]))
		return 200, map[string]any{"jobs": []any{}}
	})
	svcExtras(f) // P22 B: spec extras, scale and builder
}

func TestServiceSpecChangesInPlace(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a3FakeServices(f)
	cfg := func(image string, port int, memory string, health string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_service" "web" {
  environment = "production"
  name        = "web"
  server_id   = "agt_0123456789abcdefgh"
  image       = %q
  port        = %d
  %s
  %s
}`, image, port, memory, health)
	}
	creates := func() int { return countCalls(f, "createService") }
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg("nginx:1.27", 8080, "", "")},
			// Port, memory and health check: one spec write, one config apply, the same service.
			{
				Config: cfg("nginx:1.27", 9090, "memory_mb = 512", `health_check_path = "/healthz"`),
				Check: func(*terraform.State) error {
					s, _ := f.get("services", "production/web")
					if s["port"] != float64(9090) || s["memory_mb"] != float64(512) {
						t.Errorf("spec not written: port %v memory %v", s["port"], s["memory_mb"])
					}
					if h := s["health"].(map[string]any); h["type"] != "http" || h["path"] != "/healthz" {
						t.Errorf("health %v", h)
					}
					if s["applied_version"] != s["config_version"] {
						t.Errorf("the new config version was not applied: %v of %v", s["applied_version"], s["config_version"])
					}
					if creates() != 1 || countCalls(f, "deleteService") != 0 {
						t.Errorf("the service was replaced: %v", f.calls)
					}
					return nil
				},
			},
			// Memory and health check removed: no limit (null) and back to a TCP check, still in place.
			{
				Config: cfg("nginx:1.27", 9090, "", ""),
				Check: func(*terraform.State) error {
					s, _ := f.get("services", "production/web")
					if s["memory_mb"] != nil || s["health"].(map[string]any)["type"] != "tcp" {
						t.Errorf("not reset: memory %v health %v", s["memory_mb"], s["health"])
					}
					if creates() != 1 {
						t.Errorf("the service was replaced")
					}
					return nil
				},
			},
			// A new image and a new port together: the spec first, then one deployment (which carries the config).
			{
				Config: cfg("nginx:1.28", 8081, "", ""),
				Check: func(*terraform.State) error {
					s, _ := f.get("services", "production/web")
					if s["image"] != "nginx:1.28" || s["port"] != float64(8081) || s["applied_version"] != s["config_version"] {
						t.Errorf("image %v port %v applied %v of %v", s["image"], s["port"], s["applied_version"], s["config_version"])
					}
					last := f.calls[slices.Index(f.calls, "deploy"):]
					if slices.Contains(last, "applyEnv") {
						t.Errorf("an extra config apply after the deployment: %v", last)
					}
					return nil
				},
			},
		},
	})
}

func countCalls(f *fakeAPI, op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == op {
			n++
		}
	}
	return n
}
