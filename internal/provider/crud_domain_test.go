package provider

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// svcFakeDomains: add (with www the apex, then www.<apex>, each the other's pair), list (by env), remove (a job;
// the domain goes once it is done).
func svcFakeDomains(f *fakeAPI) {
	svcFakeJobs(f)
	mk := func(host, env, service string, pair any, rec map[string]any) map[string]any {
		return map[string]any{"host": host, "env": env, "service": service, "state": "pending", "pair": pair, "records": []any{
			map[string]any{"type": "TXT", "name": "_unrent-challenge." + host, "value": "unrent-verify=" + svcDigest(host)[7:23]}, rec}}
	}
	f.handle("addDomain", func(f *fakeAPI, r req) (int, any) {
		host, env, service := r.Body["host"].(string), r.Body["env"].(string), r.Body["service"].(string)
		if _, ok := f.coll("svc_domains")[host]; ok {
			return 409, map[string]any{"error": "conflict"}
		}
		var pair any
		if r.Body["www"] == true {
			pair = "www." + host
		}
		apex := mk(host, env, service, pair, map[string]any{"type": "A", "name": host, "value": "203.0.113.10"})
		f.coll("svc_domains")[host] = apex
		out := []any{apex}
		if pair != nil {
			www := mk("www."+host, env, service, host, map[string]any{"type": "CNAME", "name": "www." + host, "value": host})
			f.coll("svc_domains")["www."+host] = www
			out = append(out, www)
		}
		return 201, map[string]any{"domains": out}
	})
	f.handle("listDomains", func(f *fakeAPI, r req) (int, any) {
		hosts := []string{}
		for h, d := range f.coll("svc_domains") {
			if env := r.Q.Get("env"); env == "" || d["env"] == env {
				hosts = append(hosts, h)
			}
		}
		sort.Strings(hosts)
		out := []any{}
		for _, h := range hosts {
			out = append(out, f.coll("svc_domains")[h])
		}
		return 200, map[string]any{"domains": out}
	})
	// P22 B: in place to another service, with the www half; a job for the route tables.
	f.handle("updateDomain", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("svc_domains")[r.P["host"]]
		if !ok {
			return notFound()
		}
		out := []any{d}
		if p, ok := d["pair"].(string); ok {
			if w, ok := f.coll("svc_domains")[p]; ok && strings.HasPrefix(p, "www.") {
				out = append(out, w)
			}
		}
		for _, x := range out {
			merge(x.(map[string]any), r.Body, "env", "service")
		}
		return 200, map[string]any{"domains": out, "jobs": []string{svcJob(f, "ingress.update", 0, nil)}}
	})
	f.handle("removeDomain", func(f *fakeAPI, r req) (int, any) {
		host := r.P["host"]
		if _, ok := f.coll("svc_domains")[host]; !ok {
			return notFound()
		}
		return 200, map[string]any{"job_id": svcJob(f, "domain.remove", 0, func(f *fakeAPI) { delete(f.coll("svc_domains"), host) })}
	})
}

func svcDomainConfig(f *fakeAPI, service string) string {
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_domain" "app" {
  host        = "app.example.com"
  environment = "production"
  service     = %q
  www         = true
}
`, service)
}

func TestDomainLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeDomains(f)
	const res = "unrent_domain.app"
	service := func() any {
		d, _ := f.get("svc_domains", "app.example.com")
		return d["service"]
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("svc_domains"); n != 0 {
				t.Errorf("destroy left %d domains", n)
			}
			// apex and www, at the destroy only: a new service is a change in place.
			if n := svcCalls(f, "removeDomain"); n != 2 {
				t.Errorf("removeDomain calls: %d, want 2", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: svcDomainConfig(f, "web"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "app.example.com"),
					resource.TestCheckResourceAttr(res, "www", "true"),
					resource.TestCheckResourceAttr(res, "state", "pending"),
					resource.TestCheckResourceAttr(res, "records.#", "4"),
					resource.TestCheckResourceAttr(res, "records.1.type", "A"),
					resource.TestCheckResourceAttr(res, "records.3.type", "CNAME"),
					resource.TestCheckResourceAttr(res, "records.3.name", "www.app.example.com"),
					func(*terraform.State) error {
						if _, ok := f.get("svc_domains", "www.app.example.com"); !ok {
							t.Errorf("www was not added")
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: svcDomainConfig(f, "web")},
			// Another service: routed there in place (P22 B), apex and www together, never removed.
			{
				Config: svcDomainConfig(f, "api"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "service", "api"),
					func(*terraform.State) error {
						if s := service(); s != "api" {
							t.Errorf("the fake routes to %v", s)
						}
						if a, r, u := svcCalls(f, "addDomain"), svcCalls(f, "removeDomain"), svcCalls(f, "updateDomain"); a != 1 || r != 0 || u != 1 {
							t.Errorf("in place: addDomain %d (want 1), removeDomain %d (want 0), updateDomain %d (want 1)", a, r, u)
						}
						if w, _ := f.get("svc_domains", "www.app.example.com"); w["service"] != "api" {
							t.Errorf("www stayed on %v", w["service"])
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: svcDomainConfig(f, "api")},
			// The plan is empty after the move.
			{Config: svcDomainConfig(f, "api"), PlanOnly: true},
			// Moved to another environment too, in place.
			{
				Config: strings.Replace(svcDomainConfig(f, "api"), `"production"`, `"staging"`, 1),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "environment", "staging"),
					func(*terraform.State) error {
						if d, _ := f.get("svc_domains", "app.example.com"); d["env"] != "staging" {
							t.Errorf("the fake routes to %v", d["env"])
						}
						return nil
					},
				),
			},
			// Moved to another service in the console (and verified meanwhile): the plan moves it back in place.
			{
				PreConfig: func() {
					d, _ := f.get("svc_domains", "app.example.com")
					d["service"] = "web"
					d["state"] = "active"
				},
				Config: strings.Replace(svcDomainConfig(f, "api"), `"production"`, `"staging"`, 1),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "service", "api"),
					func(*terraform.State) error {
						if s := service(); s != "api" {
							t.Errorf("the console move was not corrected: %v", s)
						}
						if a, u := svcCalls(f, "addDomain"), svcCalls(f, "updateDomain"); a != 1 || u != 3 {
							t.Errorf("addDomain calls: %d (want 1), updateDomain %d (want 3)", a, u)
						}
						return nil
					},
				),
			},
		},
	})
}
