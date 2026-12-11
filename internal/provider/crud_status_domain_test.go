package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// statusDomainFake: the page's custom domains (statusDomains, by host), pending with the two records to create; at most
// three; a host already added is a 409.
func statusDomainFake(f *fakeAPI) {
	view := func(host, state string) map[string]any {
		return map[string]any{
			"host": host, "state": state, "ownership": "missing", "cname_ok": false, "checked_at": 1, "next_check_at": 2,
			"reasons": []any{"Add a TXT record _unrent-challenge." + host + " with the value unrent-verify=tok.", "Point " + host + " at status-acme.unrent.page with a CNAME record (DNS only)."},
			"records": []any{
				map[string]any{"type": "TXT", "name": "_unrent-challenge." + host, "value": "unrent-verify=tok"},
				map[string]any{"type": "CNAME", "name": host, "value": "status-acme.unrent.page"},
			},
		}
	}
	f.handle("addStatusDomain", func(f *fakeAPI, r req) (int, any) {
		host, _ := r.Body["host"].(string)
		if _, ok := f.coll("statusDomains")[host]; ok {
			return 409, map[string]any{"error": host + " is already added"}
		}
		if len(f.coll("statusDomains")) >= 3 {
			return 409, map[string]any{"error": "at most 3 custom domains per page"}
		}
		d := view(host, "pending")
		f.coll("statusDomains")[host] = d
		return 201, d
	})
	f.handle("getStatusDomain", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("statusDomains")[r.P["host"]]
		if !ok {
			return notFound()
		}
		return 200, d
	})
	f.handle("removeStatusDomain", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("statusDomains")[r.P["host"]]; !ok {
			return notFound()
		}
		delete(f.coll("statusDomains"), r.P["host"])
		return 200, map[string]any{"removed": r.P["host"]}
	})
}

func TestStatusDomainLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	statusDomainFake(f)
	cfg := func(host string) string {
		return f.providerConfig() + `
resource "unrent_status_domain" "d" {
  host = "` + host + `"
}
`
	}
	const res = "unrent_status_domain.d"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("statusDomains"); n != 0 {
				t.Errorf("destroy left %d domains", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: cfg("*.acme.example"), ExpectError: regexp.MustCompile(`status.example.com \(no\s+wildcard\)`)},
			// Pending, with the records to create at the DNS provider.
			{
				Config: cfg("status.acme.example"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "status.acme.example"),
					resource.TestCheckResourceAttr(res, "state", "pending"),
					resource.TestCheckResourceAttr(res, "reasons.#", "2"),
					resource.TestCheckResourceAttr(res, "records.0.type", "TXT"),
					resource.TestCheckResourceAttr(res, "records.0.name", "_unrent-challenge.status.acme.example"),
					resource.TestCheckResourceAttr(res, "records.1.value", "status-acme.unrent.page"),
				),
			},
			// Unrent verified it on its own schedule: the refresh shows it active, nothing to change.
			{
				PreConfig: func() {
					f.mu.Lock()
					d := f.coll("statusDomains")["status.acme.example"]
					d["state"], d["reasons"], d["ownership"] = "active", []any{}, "ok"
					f.mu.Unlock()
				},
				Config:           cfg("status.acme.example"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionNoop)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "state", "active"),
					resource.TestCheckResourceAttr(res, "reasons.#", "0"),
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: cfg("status.acme.example")},
			{ResourceName: res, ImportState: true, ImportStateId: "*.acme.example", Config: cfg("status.acme.example"), ExpectError: regexp.MustCompile(`expected the domain's host`)},
			// Removed in the console: the next apply adds it again.
			{
				PreConfig:        func() { f.mu.Lock(); delete(f.coll("statusDomains"), "status.acme.example"); f.mu.Unlock() },
				Config:           cfg("status.acme.example"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionCreate)}},
				Check:            resource.TestCheckResourceAttr(res, "state", "pending"),
			},
			// Another name replaces it: the old one is released.
			{
				Config:           cfg("status2.acme.example"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionReplace)}},
				Check: func(*terraform.State) error {
					if _, ok := f.get("statusDomains", "status.acme.example"); ok {
						t.Errorf("the old name was not released")
					}
					if c := svcCalls(f, "addStatusDomain"); c != 3 {
						t.Errorf("addStatusDomain calls: %d, want 3", c)
					}
					return nil
				},
			},
		},
	})
}
