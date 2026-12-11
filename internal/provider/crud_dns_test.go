package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_dns_connection, unrent_acme_delegation and unrent_domain's
// dns_connection_id through OpenTofu against the fake API.

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// dnsFake: connections keep their credential inside (as the Org DO keeps it, sealed) and answer only its last four
// characters; an account-wide DigitalOcean token needs the acknowledgement; gcloud is keyless (a pending setup first);
// delegations answer their CNAME; syncDomainDns refuses any connection but the one covering the domain, and fails
// with no_server_address while dnsNoAddress is set.
type dnsFakeState struct{ noAddress bool }

func dnsFake(f *fakeAPI) *dnsFakeState {
	st := &dnsFakeState{}
	view := func(c map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range c {
			if !strings.HasPrefix(k, "_") {
				out[k] = v
			}
		}
		return out
	}
	f.handle("createDnsConnection", func(f *fakeAPI, r req) (int, any) {
		cred, _ := r.Body["credential"].(map[string]any)
		provider, zoneID := r.Body["provider"].(string), r.Body["zone_id"].(string)
		for _, c := range f.coll("dnsConnections") {
			if c["zone_id"] == zoneID {
				return 409, map[string]any{"error": zoneID + " is already connected"}
			}
		}
		c := map[string]any{"provider": provider, "zone_id": zoneID, "zone": zoneID, "account_id": nil, "project": nil, "_cred": cred}
		switch provider {
		case "digitalocean":
			tok, _ := cred["token"].(string)
			if !strings.HasPrefix(tok, "dop_v1_") {
				return 400, map[string]any{"error": "credential_refused", "detail": "DigitalOcean refused the token"}
			}
			if r.Body["acknowledge_project_scope"] != true {
				return 409, map[string]any{"error": "project_wide_token", "detail": "This token can change every domain in its DigitalOcean account, not only " + zoneID + "."}
			}
			c["label"], c["auth_method"], c["last4"] = "DigitalOcean", "token", tok[len(tok)-4:]
			c["project"] = map[string]any{"other_zones": 1, "servers": 2, "acknowledged_by": "usr_1"}
			f.seq++
			c["id"] = fmt.Sprintf("dnc_%020x", f.seq)
		case "gcloud":
			id, ok := r.Body["connection_id"].(string)
			if !ok || f.coll("dnsPending")[id] == nil {
				f.seq++
				id = fmt.Sprintf("dnc_%020x", f.seq)
				f.coll("dnsPending")[id] = map[string]any{}
				return 200, map[string]any{"pending": map[string]any{"connection_id": id, "provider": "gcloud", "issuer": "https://api.unrent.dev/oidc/" + fakeOrg, "subject": "org:" + fakeOrg + ":conn:" + id, "audience": "//iam.googleapis.com/x", "steps": []any{map[string]any{"title": "Create the pool", "command": "gcloud iam workload-identity-pools create unrent"}}}}
			}
			delete(f.coll("dnsPending"), id)
			c["id"], c["label"], c["auth_method"], c["last4"], c["zone"] = id, "Google Cloud DNS", "federated", "", "example.com"
		default:
			return 400, map[string]any{"error": "provider: one of digitalocean, gcloud"}
		}
		f.coll("dnsConnections")[c["id"].(string)] = c
		return 201, map[string]any{"connection": view(c)}
	})
	f.handle("getDnsConnection", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("dnsConnections")[r.P["dnsconn"]]
		if !ok {
			return notFound()
		}
		return 200, map[string]any{"connection": view(c)}
	})
	f.handle("deleteDnsConnection", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("dnsConnections")[r.P["dnsconn"]]; !ok {
			return notFound()
		}
		delete(f.coll("dnsConnections"), r.P["dnsconn"])
		return 200, map[string]any{"removed": r.P["dnsconn"]}
	})

	dlg := func(d map[string]any) map[string]any {
		return map[string]any{"delegation": map[string]any{"zone": d["zone"], "record": map[string]any{"type": "CNAME", "name": "_acme-challenge." + d["zone"].(string), "value": d["label"].(string) + ".acme.unrent.page"}, "state": d["state"], "error": d["error"], "in_use": false}}
	}
	f.handle("createAcmeDelegation", func(f *fakeAPI, r req) (int, any) {
		zone := r.Body["zone"].(string)
		if d, ok := f.coll("acmeDelegations")[zone]; ok {
			return 200, dlg(d)
		}
		d := map[string]any{"zone": zone, "label": strings.Repeat("a", 31) + fmt.Sprint(len(f.coll("acmeDelegations"))), "state": "pending", "error": "Add a CNAME record"}
		f.coll("acmeDelegations")[zone] = d
		return 201, dlg(d)
	})
	f.handle("getAcmeDelegation", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("acmeDelegations")[r.P["acmezone"]]
		if !ok {
			return notFound()
		}
		return 200, dlg(d)
	})
	f.handle("deleteAcmeDelegation", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("acmeDelegations")[r.P["acmezone"]]; !ok {
			return notFound()
		}
		delete(f.coll("acmeDelegations"), r.P["acmezone"])
		return 200, map[string]any{"removed": r.P["acmezone"]}
	})

	f.handle("syncDomainDns", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("svc_domains")[r.P["host"]]
		if !ok {
			return notFound()
		}
		var covering map[string]any
		for _, c := range f.coll("dnsConnections") {
			if z := c["zone"].(string); r.P["host"] == z || strings.HasSuffix(r.P["host"], "."+z) {
				covering = c
			}
		}
		if covering == nil {
			return 409, map[string]any{"error": "no_dns_connection"}
		}
		if want, ok := r.Body["dns_connection_id"].(string); ok && want != covering["id"] {
			return 409, map[string]any{"error": "dns_connection_mismatch", "detail": "covered by " + covering["id"].(string)}
		}
		if st.noAddress {
			return 409, map[string]any{"error": "no_server_address", "detail": "The service’s servers have not reported a public address yet."}
		}
		d["state"] = "verified"
		return 201, map[string]any{"host": r.P["host"], "zone": covering["zone"], "provider": covering["provider"], "dns_connection_id": covering["id"], "records": []string{"TXT _unrent-challenge." + r.P["host"]}, "domain": d}
	})
	return st
}

func TestDnsConnectionLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	dnsFake(f)
	bodies := orgRecordBodies(f)
	tok1, tok2 := "dop_v1_"+strings.Repeat("1", 60)+"aaaa", "dop_v1_"+strings.Repeat("2", 60)+"bbbb"
	cfg := func(tok, version, extra string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_dns_connection" "do" {
  dns_provider       = "digitalocean"
  zone_id            = "example.dev"
  credential_wo      = { token = %q }
  credential_version = %q
  %s
}
`, tok, version, extra)
	}
	const res = "unrent_dns_connection.do"
	held := func(tok string) resource.TestCheckFunc {
		return func(st *terraform.State) error {
			c, ok := f.get("dnsConnections", st.RootModule().Resources[res].Primary.ID)
			if !ok {
				t.Fatalf("no connection %s", st.RootModule().Resources[res].Primary.ID)
			}
			if c["_cred"].(map[string]any)["token"] != tok {
				t.Errorf("the API holds %v, want %s", c["_cred"], tok)
			}
			return nil
		}
	}
	// The token goes to the API only in the request that adds the connection (the control plane verifies it with the
	// provider and seals it there; no server needs it), and never into the state.
	noPlaintext := func(st *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if (strings.Contains(b, tok1) || strings.Contains(b, tok2)) && !strings.HasPrefix(b, "createDnsConnection ") {
				t.Errorf("a request other than createDnsConnection carried the token: %s", b)
			}
		}
		for _, r := range st.RootModule().Resources {
			for k, v := range r.Primary.Attributes {
				if strings.Contains(v, tok1) || strings.Contains(v, tok2) || strings.Contains(v, strings.Repeat("1", 60)) {
					t.Errorf("state %s.%s holds the token", r.Type, k)
				}
			}
		}
		return nil
	}
	ack := "acknowledge_project_scope = true"
	var firstID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("dnsConnections"); n != 0 {
				t.Errorf("destroy left %d connections", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// An account-wide token is refused until acknowledged, with what it reaches.
			{Config: cfg(tok1, "1", ""), ExpectError: regexp.MustCompile(`(?s)reaches more than this zone.*every domain in its DigitalOcean account.*acknowledge_project_scope = true`)},
			{
				Config: cfg(tok1, "1", ack),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^dnc_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr(res, "zone", "example.dev"),
					resource.TestCheckResourceAttr(res, "label", "DigitalOcean"),
					resource.TestCheckResourceAttr(res, "auth_method", "token"),
					resource.TestCheckResourceAttr(res, "last4", "aaaa"),
					resource.TestCheckResourceAttr(res, "project_wide", "true"),
					resource.TestCheckNoResourceAttr(res, "credential_wo"),
					resource.TestCheckNoResourceAttr(res, "credential_wo.token"),
					func(st *terraform.State) error { firstID = st.RootModule().Resources[res].Primary.ID; return nil },
					held(tok1), noPlaintext,
				),
			},
			{Config: cfg(tok1, "1", ack), PlanOnly: true},
			// A new credential is a new connection (the console has no update): replaced, the new token held.
			{
				Config:           cfg(tok2, "2", ack),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionDestroyBeforeCreate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "last4", "bbbb"),
					func(st *terraform.State) error {
						if id := st.RootModule().Resources[res].Primary.ID; id == firstID {
							t.Errorf("the id stayed %s", id)
						}
						return nil
					},
					held(tok2), noPlaintext,
				),
			},
			// Removed in the console: planned again, and added again.
			{
				PreConfig: func() {
					f.mu.Lock()
					for k := range f.coll("dnsConnections") {
						delete(f.coll("dnsConnections"), k)
					}
					f.mu.Unlock()
				},
				Config: cfg(tok2, "2", ack), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg(tok2, "2", ack), Check: resource.ComposeTestCheckFunc(held(tok2), noPlaintext)},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"credential_version", "acknowledge_project_scope"}},
			{ResourceName: res, ImportState: true, ImportStateId: "do-1", ExpectError: regexp.MustCompile(`expected dnc_`)},
		},
	})
}

// After an import the state has no credential_version: setting it records it and replaces nothing.
func TestDnsConnectionImportThenVersion(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	dnsFake(f)
	f.set("dnsConnections", "dnc_00000000000000000042", map[string]any{"id": "dnc_00000000000000000042", "provider": "digitalocean", "label": "DigitalOcean", "auth_method": "token", "zone": "example.dev", "zone_id": "example.dev", "account_id": nil, "last4": "zzzz", "project": map[string]any{"other_zones": 0, "servers": 0}, "_cred": map[string]any{"token": "dop_v1_console"}})
	cfg := f.providerConfig() + `
import {
  to = unrent_dns_connection.do
  id = "dnc_00000000000000000042"
}
resource "unrent_dns_connection" "do" {
  dns_provider              = "digitalocean"
  zone_id                   = "example.dev"
  credential_wo             = { token = "dop_v1_new_never_sent_without_a_replacement" }
  credential_version        = "1"
  acknowledge_project_scope = true
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config:           cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_dns_connection.do", plancheck.ResourceActionUpdate)}},
				Check:            resource.TestCheckResourceAttr("unrent_dns_connection.do", "last4", "zzzz"),
			},
			{Config: cfg, PlanOnly: true},
		},
	})
	if n := svcCalls(f, "createDnsConnection"); n != 0 {
		t.Errorf("createDnsConnection calls: %d", n)
	}
}

func TestDnsConnectionKeyless(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	dnsFake(f)
	cfg := func(extra string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_dns_connection" "gc" {
  dns_provider  = "gcloud"
  zone_id       = "example-com"
  credential_wo = { project_id = "acme-dns-1", project_number = "123456789012" }
  %s
}
`, extra)
	}
	// The fake's first pending id (its sequence starts at 1).
	const pending = "dnc_00000000000000000001"
	withID := cfg(fmt.Sprintf("federated_connection_id = %q", pending))
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			// The first apply prints the setup and the id to set; nothing is stored.
			{Config: cfg(""), ExpectError: regexp.MustCompile(`(?s)One-time setup needed.*gcloud iam workload-identity-pools create unrent.*federated_connection_id = "` + pending + `"`)},
			{
				PreConfig: func() {
					if f.count("dnsConnections") != 0 {
						t.Error("a connection was stored before its setup ran")
					}
				},
				Config: withID,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_dns_connection.gc", "id", pending),
					resource.TestCheckResourceAttr("unrent_dns_connection.gc", "zone", "example.com"),
					resource.TestCheckResourceAttr("unrent_dns_connection.gc", "auth_method", "federated"),
					resource.TestCheckResourceAttr("unrent_dns_connection.gc", "last4", ""),
					resource.TestCheckResourceAttr("unrent_dns_connection.gc", "project_wide", "false"),
				),
			},
			{Config: withID, PlanOnly: true},
		},
	})
}

func TestDnsConnectionRefusedAtPlanTime(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	dnsFake(f)
	cfg := func(provider, cred string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_dns_connection" "x" {
  dns_provider  = %q
  zone_id       = "example.dev"
  credential_wo = %s
}
`, provider, cred)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg("digitalocean", `{ zone_id = "x" }`), ExpectError: regexp.MustCompile(`attribute of its own`)},
			{Config: cfg("digitalocean", `{ Token = "x" }`), ExpectError: regexp.MustCompile(`Invalid credential field`)},
			{Config: cfg("Cloud Flare", `{ token = "x" }`), ExpectError: regexp.MustCompile(`a provider id such as cloudflare`)},
		},
	})
	if f.count("dnsConnections") != 0 {
		t.Error("a connection was created")
	}
}

func TestAcmeDelegationLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	dnsFake(f)
	cfg := func(zone string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_acme_delegation" "d" {
  zone = %q
}
`, zone)
	}
	const res = "unrent_acme_delegation.d"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("acmeDelegations"); n != 0 {
				t.Errorf("destroy left %d delegations", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: cfg("*.example.org"), ExpectError: regexp.MustCompile(`(?s)without \*\.\s+or a\s+final dot`)},
			{
				Config: cfg("example.org"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "example.org"),
					resource.TestCheckResourceAttr(res, "record_type", "CNAME"),
					resource.TestCheckResourceAttr(res, "record_name", "_acme-challenge.example.org"),
					resource.TestMatchResourceAttr(res, "record_value", regexp.MustCompile(`^a{31}0\.acme\.unrent\.page$`)),
					resource.TestCheckResourceAttr(res, "state", "pending"),
				),
			},
			{Config: cfg("example.org"), PlanOnly: true},
			// Unrent sees the CNAME: the state follows, and nothing is planned.
			{
				PreConfig: func() {
					f.mu.Lock()
					f.coll("acmeDelegations")["example.org"]["state"] = "verified"
					f.coll("acmeDelegations")["example.org"]["error"] = nil
					f.mu.Unlock()
				},
				Config: cfg("example.org"), PlanOnly: true,
			},
			{Config: cfg("example.org"), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "state", "verified"), resource.TestCheckNoResourceAttr(res, "error"))},
			// Removed in the console: planned again.
			{
				PreConfig: func() {
					f.mu.Lock()
					delete(f.coll("acmeDelegations"), "example.org")
					f.mu.Unlock()
				},
				Config: cfg("example.org"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg("example.org")},
			{ResourceName: res, ImportState: true, ImportStateVerify: true},
			{ResourceName: res, ImportState: true, ImportStateId: "Example.org", ExpectError: regexp.MustCompile(`expected a zone`)},
			// Another zone replaces it.
			{
				Config:           cfg("example.net"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionDestroyBeforeCreate)}},
				Check:            resource.TestCheckResourceAttr(res, "record_name", "_acme-challenge.example.net"),
			},
		},
	})
}

func TestDomainDNSConnection(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeDomains(f)
	st := dnsFake(f)
	f.set("dnsConnections", "dnc_000000000000000000a1", map[string]any{"id": "dnc_000000000000000000a1", "provider": "digitalocean", "zone": "example.com", "zone_id": "example.com"})
	f.set("dnsConnections", "dnc_000000000000000000b2", map[string]any{"id": "dnc_000000000000000000b2", "provider": "digitalocean", "zone": "other.dev", "zone_id": "other.dev"})
	cfg := func(service, conn string) string {
		line := ""
		if conn != "" {
			line = fmt.Sprintf("dns_connection_id = %q", conn)
		}
		return f.providerConfig() + fmt.Sprintf(`resource "unrent_domain" "app" {
  host        = "app.example.com"
  environment = "production"
  service     = %q
  www         = true
  %s
}
`, service, line)
	}
	const res = "unrent_domain.app"
	syncs := func(want int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if n := svcCalls(f, "syncDomainDns"); n != want {
				t.Errorf("syncDomainDns calls: %d, want %d", n, want)
			}
			return nil
		}
	}
	st.noAddress = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			// The servers have no address yet: the domain is added, the records are not (a warning), planned again.
			{
				Config: cfg("web", "dnc_000000000000000000a1"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "dns_records_synced", "false"),
					resource.TestCheckResourceAttr(res, "state", "pending"),
					syncs(1),
				),
				ExpectNonEmptyPlan: true,
			},
			{
				PreConfig:        func() { st.noAddress = false },
				Config:           cfg("web", "dnc_000000000000000000a1"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "dns_records_synced", "true"),
					resource.TestCheckResourceAttr(res, "state", "verified"),
					syncs(3), // the apex and www
					func(*terraform.State) error {
						if n := svcCalls(f, "updateDomain"); n != 0 {
							t.Errorf("updateDomain calls: %d (records only, no move)", n)
						}
						return nil
					},
				),
			},
			{Config: cfg("web", "dnc_000000000000000000a1"), PlanOnly: true},
			// Moved to another service: moved in place and its records created again.
			{
				Config: cfg("api", "dnc_000000000000000000a1"),
				Check:  resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "service", "api"), resource.TestCheckResourceAttr(res, "dns_records_synced", "true"), syncs(5)),
			},
			// A connection that does not cover the domain: refused by the API, a warning, nothing claimed.
			{
				Config:             cfg("api", "dnc_000000000000000000b2"),
				Check:              resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "dns_records_synced", "false"), syncs(6)),
				ExpectNonEmptyPlan: true,
			},
			// No connection: the records stay as they are, nothing is called.
			{
				Config: cfg("api", ""),
				Check:  resource.ComposeTestCheckFunc(resource.TestCheckNoResourceAttr(res, "dns_records_synced"), resource.TestCheckNoResourceAttr(res, "dns_connection_id"), syncs(6)),
			},
			{Config: cfg("api", ""), PlanOnly: true},
			{ResourceName: res, ImportState: true, ImportStateVerify: true},
		},
	})
}
