package provider

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// scanGateFake: an environment's gate {enabled, max_critical, max_high} and its exceptions by id (expires_at in Unix
// ms, within 90 days as the API demands). "nowhere" is an environment that does not exist.
func scanGateFake(f *fakeAPI) {
	gate := func(env string) map[string]any {
		g, ok := f.coll("scan_gate")[env]
		if !ok {
			g = map[string]any{"enabled": false, "max_critical": float64(0), "max_high": float64(0)}
			f.coll("scan_gate")[env] = g
		}
		return g
	}
	view := func(env string) (int, any) {
		allow := []any{}
		keys := []string{}
		for k := range f.coll("scan_allow_" + env) {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			allow = append(allow, f.coll("scan_allow_" + env)[k])
		}
		return 200, map[string]any{"env": env, "gate": gate(env), "allow": allow}
	}
	f.handle("getScanGate", func(f *fakeAPI, r req) (int, any) {
		if r.P["env"] == "nowhere" {
			return notFound()
		}
		return view(r.P["env"])
	})
	f.handle("setScanGate", func(f *fakeAPI, r req) (int, any) {
		if _, ok := r.Body["enabled"].(bool); !ok {
			return 400, map[string]any{"error": "enabled must be true or false"}
		}
		g := gate(r.P["env"])
		delete(g, "mode")
		merge(g, r.Body, "enabled", "mode", "max_critical", "max_high")
		return view(r.P["env"])
	})
	f.handle("setScanGateAllow", func(f *fakeAPI, r req) (int, any) {
		at, err := time.Parse(time.RFC3339, fmt.Sprint(r.Body["expires_at"]))
		if err != nil || !at.After(time.Now()) || at.After(time.Now().Add(90*24*time.Hour)) {
			return 400, map[string]any{"error": "expires_at: a time in the next 90 days (every exception expires)"}
		}
		f.coll("scan_allow_" + r.P["env"])[r.P["vuln"]] = map[string]any{"vuln": r.P["vuln"], "reason": r.Body["reason"], "expires_at": at.UnixMilli(), "expired": false, "added_by": map[string]any{"id": "usr_x", "name": "tf"}, "added_at": 1}
		return view(r.P["env"])
	})
	f.handle("deleteScanGateAllow", func(f *fakeAPI, r req) (int, any) {
		c := f.coll("scan_allow_" + r.P["env"])
		if _, ok := c[r.P["vuln"]]; !ok {
			return notFound()
		}
		delete(c, r.P["vuln"])
		return view(r.P["env"])
	})
}

func scanGateConfig(f *fakeAPI, body string) string {
	return f.providerConfig() + "resource \"unrent_scan_gate\" \"prod\" {\n  environment = \"production\"\n" + body + "}\n"
}

func TestScanGateReportMode(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	scanGateFake(f)
	const address = "unrent_scan_gate.prod"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: scanGateConfig(f, "  enabled = false\n  report_only = true\n"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(address, "enabled", "false"),
					resource.TestCheckResourceAttr(address, "report_only", "true"),
					func(*terraform.State) error {
						gate, _ := f.get("scan_gate", "production")
						if gate["mode"] != "report" {
							return fmt.Errorf("API gate mode: got %v, want report", gate["mode"])
						}
						return nil
					},
				),
			},
			{
				Config: scanGateConfig(f, "  enabled = false\n"),
				Check:  resource.TestCheckResourceAttr(address, "report_only", "false"),
			},
		},
	})
}

func TestScanGateLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	scanGateFake(f)
	const res = "unrent_scan_gate.prod"
	in30 := time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second)
	in60 := time.Now().Add(60 * 24 * time.Hour).UTC().Truncate(time.Second)
	// The same instant as in30, spelled in another zone: it is not drift.
	in30Berlin := in30.In(time.FixedZone("CET", 3600)).Format(time.RFC3339)
	v1 := scanGateConfig(f, fmt.Sprintf(`  max_high = 2
  allow = [{
    vuln       = "CVE-2024-1111"
    reason     = "not reachable from the network"
    expires_at = %q
  }]
`, in30.Format(time.RFC3339)))
	v2 := scanGateConfig(f, fmt.Sprintf(`  max_critical = 1
  max_high     = 5
  allow = [{
    vuln       = "CVE-2024-1111"
    reason     = "not reachable from the network"
    expires_at = %q
  }, {
    vuln       = "GHSA-2345-6789-cfgh"
    reason     = "mitigated by the WAF"
    expires_at = %q
  }]
`, in30Berlin, in60.Format(time.RFC3339)))
	// An exception added in the console before Terraform managed the gate: the resource owns the list from its create.
	f.set("scan_allow_production", "CVE-2020-0001", map[string]any{"vuln": "CVE-2020-0001", "reason": "console", "expires_at": in30.UnixMilli(), "expired": false})
	allowed := func() string {
		keys := []string{}
		f.mu.Lock()
		for k := range f.coll("scan_allow_production") {
			keys = append(keys, k)
		}
		f.mu.Unlock()
		sort.Strings(keys)
		return strings.Join(keys, ",")
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			g, _ := f.get("scan_gate", "production")
			if g["enabled"] != false || g["max_critical"] != float64(0) || g["max_high"] != float64(0) {
				t.Errorf("destroy left the gate %v", g)
			}
			if a := allowed(); a != "" {
				t.Errorf("destroy left exceptions: %s", a)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: v1,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "production"),
					resource.TestCheckResourceAttr(res, "enabled", "true"),
					resource.TestCheckResourceAttr(res, "max_critical", "0"),
					resource.TestCheckResourceAttr(res, "max_high", "2"),
					resource.TestCheckResourceAttr(res, "allow.#", "1"),
					resource.TestCheckResourceAttr(res, "allow.0.expires_at", in30.Format(time.RFC3339)),
					func(*terraform.State) error {
						if a := allowed(); a != "CVE-2024-1111" {
							t.Errorf("exceptions after create: %s (the console's one is not in the configuration)", a)
						}
						return nil
					},
				),
			},
			// In place: thresholds, one exception added; the unchanged one (same reason, same instant) is not sent
			// again, so its 90 days do not restart.
			{
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "max_critical", "1"),
					resource.TestCheckResourceAttr(res, "allow.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(res, "allow.*", map[string]string{"vuln": "CVE-2024-1111", "expires_at": in30Berlin}),
					func(*terraform.State) error {
						if a := allowed(); a != "CVE-2024-1111,GHSA-2345-6789-cfgh" {
							t.Errorf("exceptions after update: %s", a)
						}
						if n := svcCalls(f, "setScanGateAllow"); n != 2 {
							t.Errorf("setScanGateAllow calls: %d, want 2 (one per new or changed exception)", n)
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateId: "production", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"allow"}, Config: v2},
			// Drift from the console: the gate turned off and an exception added; apply puts the configuration back.
			{
				PreConfig: func() {
					f.set("scan_gate", "production", map[string]any{"enabled": false, "max_critical": float64(1), "max_high": float64(5)})
					f.set("scan_allow_production", "CVE-2021-0002", map[string]any{"vuln": "CVE-2021-0002", "reason": "console", "expires_at": in30.UnixMilli(), "expired": false})
				},
				Config: v2,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "enabled", "true"),
					func(*terraform.State) error {
						if g, _ := f.get("scan_gate", "production"); g["enabled"] != true {
							t.Errorf("the gate was not turned back on: %v", g)
						}
						if a := allowed(); a != "CVE-2024-1111,GHSA-2345-6789-cfgh" {
							t.Errorf("exceptions after drift: %s", a)
						}
						return nil
					},
				),
			},
			// Plan-time checks of the API's rules.
			{Config: scanGateConfig(f, "  max_high = 1001\n"), ExpectError: regexp.MustCompile(`max_high`)},
			{Config: scanGateConfig(f, "  allow = [{\n    vuln = \"not-an-id\"\n    reason = \"x y z\"\n    expires_at = \"2027-01-01T00:00:00Z\"\n  }]\n"), ExpectError: regexp.MustCompile(`vulnerability id`)},
			{Config: scanGateConfig(f, "  allow = [{\n    vuln = \"CVE-2024-1\"\n    reason = \"x y z\"\n    expires_at = \"next week\"\n  }]\n"), ExpectError: regexp.MustCompile(`RFC 3339`)},
			// The API's 90 days: refused at apply with its reason.
			{Config: scanGateConfig(f, fmt.Sprintf("  allow = [{\n    vuln = \"CVE-2024-1\"\n    reason = \"forever\"\n    expires_at = %q\n  }]\n", time.Now().Add(400*24*time.Hour).UTC().Format(time.RFC3339))), ExpectError: regexp.MustCompile(`every exception expires`)},
			{Config: v2},
		},
	})
}

func TestScanGateImportID(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	scanGateFake(f)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: scanGateConfig(f, ""), ResourceName: "unrent_scan_gate.prod", ImportState: true, ImportStateId: "production/extra", ExpectError: regexp.MustCompile(`expected <environment>`)},
		},
	})
}
