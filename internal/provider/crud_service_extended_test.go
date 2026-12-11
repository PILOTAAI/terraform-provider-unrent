package provider

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// P22 B (docs/terraform-v2.md §3.B): replicas, autoscale, isolation, GPU, watch paths and the builder change a
// service in place, through the same writes the console makes (PUT …/scale, …/spec, …/builder).

// svcExtras adds the fake's spec extras (isolation, gpu, watch), scale and builder, kept per service in "svc_extras"
// (defaults: standard, no GPU, no paths, one replica, no rule, auto). Call it after setServiceSpec is registered: its
// handler is wrapped so a spec write keeps the extras too.
func svcExtras(f *fakeAPI) {
	ext := func(f *fakeAPI, key string) map[string]any {
		e, ok := f.coll("svc_extras")[key]
		if !ok {
			e = map[string]any{"isolation": "standard", "gpu": nil, "watch": []any{}, "replicas": float64(1), "autoscale": nil, "builder": "auto", "memory_mb": nil, "args": map[string]any{}}
			f.coll("svc_extras")[key] = e
		}
		return e
	}
	key := func(r req) string { return r.P["env"] + "/" + r.P["name"] }
	if spec, ok := f.handlers["setServiceSpec"]; ok {
		f.handle("setServiceSpec", func(f *fakeAPI, r req) (int, any) {
			e := ext(f, key(r))
			if g, ok := r.Body["gpu"].(map[string]any); ok && g["count"] == float64(8) {
				return 409, map[string]any{"error": "gpu: gpu-1 has 2 GPUs, the service asks for 8", "no_gpu_server": svcAgent}
			}
			merge(e, r.Body, "isolation", "gpu", "watch")
			st, body := spec(f, r)
			f.coll("svc_spec_writes")[fmt.Sprint(len(f.coll("svc_spec_writes")))] = r.Body
			return st, body
		})
	}
	f.handle("getServiceSpec", func(f *fakeAPI, r req) (int, any) {
		e := ext(f, key(r))
		fields := []any{}
		for _, k := range []string{"isolation", "gpu", "watch"} {
			fields = append(fields, map[string]any{"field": k, "value": e[k], "from": "environment"})
		}
		return 200, map[string]any{"env": r.P["env"], "service": r.P["name"], "project": "prj_default", "fields": fields}
	})
	f.handle("getServiceScale", func(f *fakeAPI, r req) (int, any) {
		e := ext(f, key(r))
		return 200, map[string]any{"replicas": e["replicas"], "autoscale": e["autoscale"], "max": 20, "servers": []any{}}
	})
	f.handle("setServiceScale", func(f *fakeAPI, r req) (int, any) {
		e := ext(f, key(r))
		if a, ok := r.Body["autoscale"]; ok {
			if a == nil {
				e["autoscale"] = nil
			} else {
				rule := map[string]any{"min": float64(1), "max": float64(3), "cpu_up": float64(80), "cpu_down": float64(20), "mem_up": float64(85), "mem_down": float64(50), "window_s": float64(180), "cooldown_up_s": float64(120), "cooldown_down_s": float64(600)}
				for k, v := range a.(map[string]any) {
					rule[k] = v
				}
				e["autoscale"] = rule
			}
		}
		if n, ok := r.Body["replicas"]; ok {
			e["replicas"] = n
		}
		if rule, ok := e["autoscale"].(map[string]any); ok { // clamped into the rule's range, as the API does
			e["replicas"] = min(max(e["replicas"].(float64), rule["min"].(float64)), rule["max"].(float64))
		}
		job := svcJob(f, "app.scale", 0, nil)
		return 200, map[string]any{"replicas": e["replicas"], "autoscale": e["autoscale"], "jobs": []any{job}}
	})
	f.handle("getServiceBuilder", func(f *fakeAPI, r req) (int, any) {
		e := ext(f, key(r))
		return 200, map[string]any{"builder": e["builder"], "builders": serviceBuilders, "memory_mb": e["memory_mb"], "args": e["args"]}
	})
	f.handle("setServiceBuilder", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("svc_services")[key(r)]
		if !ok || s["source"].(map[string]any)["type"] == "image" {
			return notFound()
		}
		e := ext(f, key(r))
		for _, k := range []string{"builder", "memory_mb", "args"} { // docs/builds.md §13.1, §13.2: each optional
			if v, ok := r.Body[k]; ok {
				e[k] = v
			}
		}
		return 200, map[string]any{"builder": e["builder"], "builders": serviceBuilders, "memory_mb": e["memory_mb"], "args": e["args"]}
	})
}

func svcExtrasOf(f *fakeAPI, key string) map[string]any {
	e, _ := f.get("svc_extras", key)
	return e
}

func TestServiceScaleIsolationAndGPUInPlace(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeServices(f)
	bodies := svcRecordBodies(f)
	const res = "unrent_service.web"
	cfg := func(extra string) string {
		return f.providerConfig() + fmt.Sprintf(`resource "unrent_service" "web" {
  environment = "production"
  name        = "web"
  server_id   = %q
  port        = 8080
  image       = "ghcr.io/acme/web:1.0"
%s
}
`, svcAgent, extra)
	}
	deploys := func() int { return svcCalls(f, "deploy") }
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			// Created with two replicas, a rule and the strict profile: the spec, a deployment that applies the
			// profile (the image again), then the scale; app.scale is waited for.
			{
				Config: cfg(`  replicas = 2
  autoscale = { min = 2, max = 4, cpu_up = 70 }
  isolation = "strict"`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "replicas", "2"),
					resource.TestCheckResourceAttr(res, "autoscale.max", "4"),
					resource.TestCheckResourceAttr(res, "autoscale.cpu_up", "70"),
					resource.TestCheckResourceAttr(res, "autoscale.cpu_down", "20"),
					resource.TestCheckResourceAttr(res, "isolation", "strict"),
					resource.TestCheckResourceAttr(res, "builder", "auto"),
					resource.TestCheckResourceAttr(res, "watch_paths.#", "0"),
					resource.TestCheckNoResourceAttr(res, "gpu"),
					func(*terraform.State) error {
						e := svcExtrasOf(f, "production/web")
						if e["isolation"] != "strict" || e["replicas"] != float64(2) {
							t.Errorf("extras not written: %v", e)
						}
						if deploys() != 1 {
							t.Errorf("the strict profile was not applied by a deployment: %d deploys", deploys())
						}
						if len(svcJobsOfKind(f, "app.scale")) != 1 || svcJobsOfKind(f, "app.scale")[0]["polls"].(int) < 1 {
							t.Errorf("the app.scale job was not waited for: %v", svcJobsOfKind(f, "app.scale"))
						}
						return nil
					},
				),
			},
			{Config: cfg(`  replicas = 2
  autoscale = { min = 2, max = 4, cpu_up = 70 }
  isolation = "strict"`), PlanOnly: true},
			// The count goes outside the rule: refused at plan time, nothing sent.
			{Config: cfg(`  replicas = 5
  autoscale = { min = 2, max = 4 }`), PlanOnly: true, ExpectError: regexp.MustCompile(`outside autoscale's 2–4`)},
			// A GPU and three replicas, the rule removed, the profile back to standard: in place (one more
			// deployment for the profile and the GPU, no new service); autoscale goes as null.
			{
				Config: cfg(`  replicas  = 3
  isolation = "standard"
  gpu = { count = "all", capabilities = ["compute"] }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "replicas", "3"),
					resource.TestCheckNoResourceAttr(res, "autoscale"),
					resource.TestCheckResourceAttr(res, "gpu.count", "all"),
					resource.TestCheckResourceAttr(res, "gpu.capabilities.#", "1"),
					resource.TestCheckResourceAttr(res, "isolation", "standard"),
					func(*terraform.State) error {
						e := svcExtrasOf(f, "production/web")
						if e["autoscale"] != nil || e["replicas"] != float64(3) {
							t.Errorf("scale %v", e)
						}
						if g, _ := e["gpu"].(map[string]any); g["count"] != "all" {
							t.Errorf("gpu %v", e["gpu"])
						}
						if deploys() != 2 || svcCalls(f, "createService") != 1 || svcCalls(f, "applyEnv") != 0 {
							t.Errorf("deploys %d creates %d applies %d: %v", deploys(), svcCalls(f, "createService"), svcCalls(f, "applyEnv"), f.calls)
						}
						var sawNull bool
						for _, b := range *bodies {
							sawNull = sawNull || strings.Contains(b, `"autoscale":null`)
						}
						if !sawNull {
							t.Errorf("removing the rule did not send autoscale: null: %v", *bodies)
						}
						return nil
					},
				),
			},
			// A GPU no server has: the API's 409 is the error, the state keeps the old request.
			{Config: cfg(`  replicas  = 3
  gpu = { count = "8" }`), ExpectError: regexp.MustCompile(`gpu-1 has 2 GPUs`)},
			// The GPU removed: null, in place.
			{
				Config: cfg(`  replicas = 3`),
				Check: func(*terraform.State) error {
					if e := svcExtrasOf(f, "production/web"); e["gpu"] != nil {
						t.Errorf("gpu not removed: %v", e["gpu"])
					}
					return nil
				},
			},
			// Drift from the console (replicas 4) shows and is set back.
			{
				PreConfig: func() {
					f.mu.Lock()
					f.coll("svc_extras")["production/web"]["replicas"] = float64(4)
					f.mu.Unlock()
				},
				Config: cfg(`  replicas = 3`),
				Check: func(*terraform.State) error {
					if e := svcExtrasOf(f, "production/web"); e["replicas"] != float64(3) {
						t.Errorf("drift not corrected: %v", e["replicas"])
					}
					return nil
				},
			},
			{ResourceName: res, ImportState: true, ImportStateId: "production/web", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"wait_for_deployment"}},
		},
	})
}

func TestServiceBuilderAndWatchPaths(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeServices(f)
	const res = "unrent_service.api"
	cfg := func(extra string) string {
		return f.providerConfig() + fmt.Sprintf(`resource "unrent_service" "api" {
  environment = "staging"
  name        = "api"
  server_id   = %q
  port        = 3000
  wait_for_deployment = false
  repository = {
    type = "git"
    url  = "git@git.example.com:team/api.git"
    branch = "main"
  }
%s
}
`, svcAgent, extra)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: cfg(`  builder = "railpack"
  watch_paths = ["services/api/**", "!**/*.md"]`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "builder", "railpack"),
					resource.TestCheckResourceAttr(res, "watch_paths.#", "2"),
					resource.TestCheckResourceAttr(res, "watch_paths.1", "!**/*.md"),
					resource.TestCheckResourceAttr(res, "replicas", "1"),
					func(*terraform.State) error {
						e := svcExtrasOf(f, "staging/api")
						if e["builder"] != "railpack" || len(e["watch"].([]any)) != 2 {
							t.Errorf("extras %v", e)
						}
						if svcCalls(f, "setServiceScale") != 0 {
							t.Errorf("one replica (the default) was sent: %v", f.calls)
						}
						return nil
					},
				),
			},
			// Builder and paths change in place; paths go as a config change (applied), never a redeploy.
			{
				Config: cfg(`  builder = "cnb"
  watch_paths = []`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "builder", "cnb"),
					resource.TestCheckResourceAttr(res, "watch_paths.#", "0"),
					func(*terraform.State) error {
						if svcCalls(f, "deploy") != 0 || svcCalls(f, "createService") != 1 {
							t.Errorf("calls: %v", f.calls)
						}
						return nil
					},
				),
			},
			// docs/builds.md §13.1, §13.2: the build memory and build arguments change in place, on the builder route.
			{
				Config: cfg(`  builder = "cnb"
  watch_paths = []
  build_memory_mb = 6144
  build_args = { NEXT_PUBLIC_API_URL = "https://api.example.com" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "build_memory_mb", "6144"),
					resource.TestCheckResourceAttr(res, "build_args.NEXT_PUBLIC_API_URL", "https://api.example.com"),
					func(*terraform.State) error {
						e := svcExtrasOf(f, "staging/api")
						if e["memory_mb"] != float64(6144) || e["args"].(map[string]any)["NEXT_PUBLIC_API_URL"] != "https://api.example.com" || e["builder"] != "cnb" || svcCalls(f, "deploy") != 0 {
							t.Errorf("extras %v", e)
						}
						return nil
					},
				),
			},
			// A repository service's new isolation profile is stored and waits for its next build (a warning, no deploy).
			{
				Config: cfg(`  builder = "cnb"
  watch_paths = []
  isolation = "compat"`),
				Check: func(*terraform.State) error {
					if svcExtrasOf(f, "staging/api")["isolation"] != "compat" || svcCalls(f, "deploy") != 0 {
						t.Errorf("isolation %v, deploys %d", svcExtrasOf(f, "staging/api")["isolation"], svcCalls(f, "deploy"))
					}
					return nil
				},
			},
			{ResourceName: res, ImportState: true, ImportStateId: "staging/api", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"wait_for_deployment", "repository.url"}},
		},
	})
}

// A builder or watch paths on an image service are refused at plan time (they are a repository service's).
func TestServiceBuilderNeedsARepository(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeServices(f)
	for _, extra := range []string{`builder = "cnb"`, `watch_paths = ["src/**"]`} {
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: protoV6Factories(),
			Steps: []resource.TestStep{{
				Config: f.providerConfig() + fmt.Sprintf(`resource "unrent_service" "web" {
  environment = "production"
  name        = "web"
  server_id   = %q
  port        = 8080
  image       = "ghcr.io/acme/web:1.0"
  %s
}
`, svcAgent, extra),
				PlanOnly: true, ExpectError: regexp.MustCompile(`cannot be configured together: \[image,`),
			}},
		})
	}
	if n := svcCalls(f, "createService"); n != 0 {
		t.Errorf("created %d", n)
	}
}

// The spec bodies the provider sent include gpu exactly as the API's schema has it: count an integer or "all".
func TestGPUBodyShape(t *testing.T) {
	g := &gpuModel{}
	for in, want := range map[string]string{"2": `{"count":2}`, "all": `{"count":"all"}`} {
		g.Count = types.StringValue(in)
		g.Capabilities = types.SetNull(types.StringType)
		g.MinVRAMMB = types.Int64Null()
		b, _ := json.Marshal(gpuBody(t.Context(), g))
		if string(b) != want {
			t.Errorf("%s: %s, want %s", in, b, want)
		}
	}
	if gpuBody(t.Context(), nil) != nil {
		t.Error("no GPU must be null")
	}
}
