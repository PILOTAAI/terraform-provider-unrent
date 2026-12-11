package provider

// P22 E (docs/terraform-v2.md §3.E): unrent_cloud_connection, unrent_cloud_connection_verification and unrent_server
// through OpenTofu against the fake API. No cloud is called: the fake plays the control plane (which checks keys and
// creates servers at the cloud) with a price list, a server that joins after one poll, and a deletion that waits until a
// person approves it in the console (cloudFakeApprove), which no API call can do.

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const (
	cloudTestKey1 = "hz-tf-key-one-0123456789abcdefghijklmnopqrstuv"
	cloudTestKey2 = "hz-tf-key-two-ZYXWVUTSRQPONMLKJIHGFEDCBA98765"
)

// cloudFake: connections keep their key inside (as the Org DO keeps it, encrypted) and answer its last four characters;
// a server is booting, then connected with an agent; deleteCloudServer answers 202 deletion_pending until
// cloudFakeApprove plays the approver's passkey in the console.
func cloudFake(f *fakeAPI) {
	connView := func(c map[string]any) map[string]any {
		v := map[string]any{"id": c["id"], "provider": c["provider"], "name": c["name"], "credential": c["credential"], "last4": c["last4"], "status": c["status"], "error": nil, "account": c["account"], "setup": nil, "created_at": 1, "checked_at": nil}
		if c["credential"] == "federated" {
			issuer := "https://api.unrent.test/oidc/" + fakeOrg
			sub := fmt.Sprintf("org:%s:conn:%s", fakeOrg, c["id"])
			arn := "arn:aws:iam::123456789012:oidc-provider/api.unrent.test/oidc/" + fakeOrg
			v["setup"] = map[string]any{"issuer": issuer, "subject": sub, "audience": "sts.amazonaws.com", "template_url": issuer + "/setup/x", "terraform": map[string]any{
				"oidc_provider_url": issuer, "oidc_client_ids": []string{"sts.amazonaws.com"}, "oidc_provider_arn": arn, "role_name": "unrent-ec2-" + c["id"].(string)[4:12],
				"role_arn": "arn:aws:iam::123456789012:role/unrent-ec2", "assume_role_policy": fmt.Sprintf(`{"Statement":[{"Principal":{"Federated":%q},"Condition":{"StringEquals":{"sub":%q}}}]}`, arn, sub),
				"role_policy_name": "unrent-ec2", "role_policy": `{"Version":"2012-10-17"}`, "tags": map[string]string{"managed-by": "unrent", "unrent-org": fakeOrg},
			}}
		}
		return map[string]any{"connection": v}
	}
	f.handle("createCloudConnection", func(f *fakeAPI, r req) (int, any) {
		f.seq++
		c := map[string]any{"id": fmt.Sprintf("pcn_%020x", f.seq), "provider": r.Body["provider"], "name": r.Body["name"], "credential": r.Body["credential"], "account": map[string]any{}}
		if r.Body["credential"] == "federated" {
			c["status"], c["last4"] = "pending", ""
			c["account"] = map[string]any{"account_id": r.Body["account_id"], "regions": r.Body["regions"]}
		} else {
			k, _ := r.Body["token"].(string)
			if len(k) < 32 {
				return 400, map[string]any{"error": "token_format"}
			}
			c["status"], c["last4"], c["_key"] = "ok", k[len(k)-4:], k
		}
		f.coll("cloudConnections")[c["id"].(string)] = c
		return 201, connView(c)
	})
	f.handle("getCloudConnection", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("cloudConnections")[r.P["cloudconnection"]]
		if !ok {
			return notFound()
		}
		return 200, connView(c)
	})
	f.handle("updateCloudConnection", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("cloudConnections")[r.P["cloudconnection"]]
		if !ok {
			return notFound()
		}
		if _, ok := r.Body["token"]; ok {
			return 400, map[string]any{"error": "token is not allowed"}
		}
		c["name"] = r.Body["name"]
		return 200, connView(c)
	})
	f.handle("deleteCloudConnection", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("cloudConnections")[r.P["cloudconnection"]]; !ok {
			return notFound()
		}
		delete(f.coll("cloudConnections"), r.P["cloudconnection"])
		return 200, map[string]any{"removed": r.P["cloudconnection"]}
	})
	f.handle("verifyCloudConnection", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("cloudConnections")[r.P["cloudconnection"]]
		if !ok {
			return notFound()
		}
		if f.coll("cloudTrust")[c["id"].(string)] == nil {
			return 400, map[string]any{"error": "token_rejected", "message": "AWS refused Unrent's credentials (AccessDenied)"}
		}
		c["status"] = "ok"
		return 200, connView(c)
	})
	f.handle("getCloudConnectionOptions", func(f *fakeAPI, r req) (int, any) {
		connection, ok := f.coll("cloudConnections")[r.P["cloudconnection"]]
		if !ok {
			return notFound()
		}
		if connection["provider"] == "azure" {
			if r.Q.Get("server_type") != "Standard_D2s_v6" {
				return 400, map[string]any{"error": "the plan must request the selected Azure size"}
			}
			return 200, map[string]any{
				"locations":    []any{map[string]any{"name": "westeurope"}},
				"server_types": []any{map[string]any{"name": "Standard_D2s_v6", "locations": []string{"westeurope"}, "azure_nvme_zones": []string{"2"}}},
				"images":       []any{map[string]any{"name": "ubuntu-24.04"}},
			}
		}
		return 200, map[string]any{
			"currency":     "EUR",
			"locations":    []any{map[string]any{"name": "fsn1"}, map[string]any{"name": "nbg1"}},
			"server_types": []any{map[string]any{"name": "cx23", "locations": []string{"fsn1", "nbg1"}, "prices": map[string]string{"fsn1": "4.51", "nbg1": "4.51"}}, map[string]any{"name": "ccx13", "locations": []string{"nbg1"}, "prices": map[string]string{"nbg1": "14.86"}}},
			"images":       []any{map[string]any{"name": "ubuntu-24.04"}},
		}
	})
	serverView := func(s map[string]any) map[string]any {
		out := map[string]any{"server": map[string]any{}}
		for k, v := range s {
			if !strings.HasPrefix(k, "_") {
				out["server"].(map[string]any)[k] = v
			}
		}
		return out
	}
	f.handle("createCloudServer", func(f *fakeAPI, r req) (int, any) {
		connection, ok := f.coll("cloudConnections")[r.Body["connection_id"].(string)]
		if !ok {
			return notFound()
		}
		f.seq++
		s := map[string]any{"id": fmt.Sprintf("psv_%020x", f.seq), "provider": connection["provider"], "connection_id": r.Body["connection_id"], "name": r.Body["name"], "location": r.Body["location"],
			"server_type": r.Body["server_type"], "image": r.Body["image"], "status": "booting", "error": nil, "provider_id": "4711", "ipv4": "203.0.113.7", "ipv6": "2001:db8::/64", "agent_id": nil,
			"inbound": map[string]any{"web": r.Body["web"], "ssh": r.Body["ssh"]}, "deletion": nil, "created_at": 1}
		if zone := r.Body["azure_nvme_zone"]; zone != nil {
			s["azure_nvme_zone"] = zone
		}
		if r.Body["name"] == "fail-1" {
			s["status"], s["provider_id"], s["error"] = "failed", nil, "Your Hetzner project reached its server limit."
		}
		f.coll("cloudServers")[s["id"].(string)] = s
		return 201, serverView(s)
	})
	f.handle("getCloudServer", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("cloudServers")[r.P["cloudserver"]]
		if !ok || s["status"] == "deleted" {
			return notFound()
		}
		switch s["status"] {
		case "booting":
			s["status"], s["agent_id"] = "connected", "agt_0123456789abcdef"
		case "deleting":
			s["status"] = "deleted"
			return notFound()
		}
		return 200, serverView(s)
	})
	f.handle("deleteCloudServer", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("cloudServers")[r.P["cloudserver"]]
		if !ok || s["status"] == "deleted" {
			return notFound()
		}
		if s["status"] == "failed" && s["provider_id"] == nil {
			s["status"] = "deleted"
			return 200, serverView(s)
		}
		if s["deletion"] == nil {
			s["deletion"] = map[string]any{"requested_by": "usr_test", "expires_at": 1, "approvals": []string{}, "required": 1}
			s["_digest"] = fmt.Sprintf("digest-%d", f.seq)
		}
		return 202, map[string]any{"status": "deletion_pending", "server_id": s["id"], "kind": "provider.server.delete", "class": "destructive", "request": map[string]any{"server": s["id"]},
			"digest": s["_digest"], "approve_url": "https://app.unrent.test/" + fakeOrg + "/servers", "expires_at": time.Now().Add(10 * time.Minute).UnixMilli(), "approvals": map[string]any{"required": 1, "given": 0}}
	})
}

// cloudFakeApproveWhenAsked approves, in the background, the first deletion that is asked for (a person watching the
// console while the provider waits).
func cloudFakeApproveWhenAsked(t *testing.T, f *fakeAPI) {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(200 * time.Millisecond):
			}
			f.mu.Lock()
			asked := false
			for _, s := range f.coll("cloudServers") {
				asked = asked || s["deletion"] != nil
			}
			f.mu.Unlock()
			if asked {
				cloudFakeApprove(f)
				return
			}
		}
	}()
}

// cloudFakeApprove plays an approver's passkey in the console: every pending deletion starts.
func cloudFakeApprove(f *fakeAPI) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.coll("cloudServers") {
		if s["deletion"] != nil {
			s["deletion"], s["status"] = nil, "deleting"
		}
	}
}

func TestCloudConnectionLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	cloudFake(f)
	bodies := orgRecordBodies(f)
	cfg := func(name, key, version string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_cloud_connection" "hz" {
  cloud           = "hetzner"
  name            = %q
  api_key_wo      = %q
  api_key_version = %q
}
`, name, key, version)
	}
	const res = "unrent_cloud_connection.hz"
	noKey := func(st *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if (strings.Contains(b, cloudTestKey1) || strings.Contains(b, cloudTestKey2)) && !strings.HasPrefix(b, "createCloudConnection ") {
				t.Errorf("a request other than the create carried the key: %s", b)
			}
		}
		for _, r := range st.RootModule().Resources {
			for k, v := range r.Primary.Attributes {
				if strings.Contains(v, cloudTestKey1[:20]) || strings.Contains(v, cloudTestKey2[:20]) {
					t.Errorf("state %s.%s holds the key", r.Type, k)
				}
			}
		}
		return nil
	}
	var firstID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("cloudConnections"); n != 0 {
				t.Errorf("destroy left %d connections", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg("Production", cloudTestKey1, "1"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^pcn_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr(res, "credential", "token"),
					resource.TestCheckResourceAttr(res, "api_key_last4", cloudTestKey1[len(cloudTestKey1)-4:]),
					resource.TestCheckResourceAttr(res, "status", "ok"),
					resource.TestCheckNoResourceAttr(res, "api_key_wo"),
					resource.TestCheckNoResourceAttr(res, "aws.role_name"),
					func(st *terraform.State) error {
						firstID = st.RootModule().Resources[res].Primary.ID
						if c, _ := f.get("cloudConnections", firstID); c["_key"] != cloudTestKey1 {
							t.Errorf("the API holds %v", c["_key"])
						}
						return nil
					},
					noKey,
				),
			},
			{Config: cfg("Production", cloudTestKey1, "1"), PlanOnly: true},
			// A rename is in place: the same id, no key sent.
			{
				Config:           cfg("Prod EU", cloudTestKey1, "1"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "name", "Prod EU"), func(st *terraform.State) error {
					if id := st.RootModule().Resources[res].Primary.ID; id != firstID {
						t.Errorf("the id changed: %s, was %s", id, firstID)
					}
					return nil
				}, noKey),
			},
			// Renamed in the console: the plan puts it back.
			{
				PreConfig: func() { f.mu.Lock(); f.coll("cloudConnections")[firstID]["name"] = "clicked"; f.mu.Unlock() },
				Config:    cfg("Prod EU", cloudTestKey1, "1"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg("Prod EU", cloudTestKey1, "1"), Check: resource.TestCheckResourceAttr(res, "name", "Prod EU")},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"api_key_version"}},
			{ResourceName: res, ImportState: true, ImportStateId: "hetzner-1", ExpectError: regexp.MustCompile(`expected pcn_`)},
			// A new key is a new connection.
			{
				Config:           cfg("Prod EU", cloudTestKey2, "2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionDestroyBeforeCreate)}},
				Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "api_key_last4", cloudTestKey2[len(cloudTestKey2)-4:]), func(st *terraform.State) error {
					if st.RootModule().Resources[res].Primary.ID == firstID {
						t.Error("a new key kept the old connection")
					}
					return nil
				}, noKey),
			},
			// Removed in the console: planned again.
			{
				PreConfig: func() {
					f.mu.Lock()
					for id := range f.coll("cloudConnections") {
						delete(f.coll("cloudConnections"), id)
					}
					f.mu.Unlock()
				},
				Config: cfg("Prod EU", cloudTestKey2, "2"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestCloudConnectionRefusedAtPlanTime(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	cloudFake(f)
	cfg := func(body string) string {
		return f.providerConfig() + "resource \"unrent_cloud_connection\" \"x\" {\n" + body + "\n}\n"
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg(`cloud = "hetzner"` + "\n" + `name = "x"` + "\n" + `api_key_wo = "short"`), ExpectError: regexp.MustCompile(`Not a hetzner API key`)},
			{Config: cfg(`cloud = "hetzner"` + "\n" + `name = "x"`), ExpectError: regexp.MustCompile(`set api_key_wo`)},
			{Config: cfg(`cloud = "scaleway"` + "\n" + `name = "x"` + "\n" + `api_key_wo = "0123abcd-0123-4567-89ab-0123456789ab"`), ExpectError: regexp.MustCompile(`set project_id`)},
			{Config: cfg(`cloud = "aws"` + "\n" + `name = "x"` + "\n" + `regions = ["eu-central-1"]` + "\n" + `account_id = "123456789012"` + "\n" + `api_key_wo = "` + cloudTestKey1 + `"`), ExpectError: regexp.MustCompile(`stores no key`)},
			{Config: cfg(`cloud = "hetzner"` + "\n" + `name = "x"` + "\n" + `credential = "federated"`), ExpectError: regexp.MustCompile(`Credential not offered`)},
			{Config: cfg(`cloud = "aws"` + "\n" + `name = "x"` + "\n" + `regions = ["eu-central-1"]`), ExpectError: regexp.MustCompile(`set account_id`)},
		},
	})
	if f.count("cloudConnections") != 0 {
		t.Error("a connection was created")
	}
}

func TestCloudConnectionFederatedAWS(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	cloudFake(f)
	base := f.providerConfig() + `
resource "unrent_cloud_connection" "aws" {
  cloud      = "aws"
  name       = "AWS production"
  account_id = "123456789012"
  regions    = ["eu-central-1"]
}
`
	verify := base + `
resource "unrent_cloud_connection_verification" "aws" {
  connection_id = unrent_cloud_connection.aws.id
}
`
	const res = "unrent_cloud_connection.aws"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: base,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "credential", "federated"),
					resource.TestCheckResourceAttr(res, "status", "pending"),
					resource.TestCheckResourceAttr(res, "api_key_last4", ""),
					resource.TestCheckResourceAttr(res, "oidc_issuer", "https://api.unrent.test/oidc/"+fakeOrg),
					resource.TestMatchResourceAttr(res, "oidc_subject", regexp.MustCompile(`^org:`+fakeOrg+`:conn:pcn_`)),
					resource.TestMatchResourceAttr(res, "aws.role_name", regexp.MustCompile(`^unrent-ec2-`)),
					resource.TestCheckResourceAttr(res, "aws.oidc_client_ids.0", "sts.amazonaws.com"),
					resource.TestMatchResourceAttr(res, "aws.assume_role_policy", regexp.MustCompile(`"sub":"org:`+fakeOrg+`:conn:pcn_`)),
					resource.TestCheckResourceAttr(res, "aws.tags.managed-by", "unrent"),
					resource.TestCheckNoResourceAttr(res, "gcp.role_id"),
				),
			},
			{Config: base, PlanOnly: true},
			// The trust does not exist yet: the check fails with the cloud's sentence, nothing changes.
			{Config: verify, ExpectError: regexp.MustCompile(`token_rejected`)},
			// The customer's aws provider created it: verified.
			{
				PreConfig: func() {
					f.mu.Lock()
					for id := range f.coll("cloudConnections") {
						f.coll("cloudTrust")[id] = map[string]any{"ok": true}
					}
					f.mu.Unlock()
				},
				Config: verify,
				Check:  resource.TestCheckResourceAttr("unrent_cloud_connection_verification.aws", "status", "ok"),
			},
			{Config: verify, PlanOnly: true},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"status"}},
		},
	})
}

func TestCloudServerLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	cloudFake(f)
	bodies := orgRecordBodies(f)
	cfg := func(typ, extra string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_cloud_connection" "hz" {
  cloud      = "hetzner"
  name       = "Production"
  api_key_wo = %q
}

resource "unrent_server" "web" {
  connection_id = unrent_cloud_connection.hz.id
  name          = "web-1"
  location      = "fsn1"
  server_type   = %q
  image         = "ubuntu-24.04"
  %s
}
`, cloudTestKey1, typ, extra)
	}
	const res = "unrent_server.web"
	var firstID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			for id, s := range f.coll("cloudServers") {
				if s["status"] != "deleted" {
					t.Errorf("destroy left server %s %v", id, s["status"])
				}
			}
			// The provider only asked: the approval was the console's (cloudFakeApprove), never an API call.
			for _, c := range f.calls {
				if strings.Contains(strings.ToLower(c), "approve") {
					t.Errorf("the provider called %s", c)
				}
			}
			for _, b := range *bodies {
				if strings.Contains(b, cloudTestKey1) && !strings.HasPrefix(b, "createCloudConnection ") {
					t.Errorf("the key went elsewhere: %s", b)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			// A server through a connection created in the same run: priced at create.
			{
				Config: cfg("cx23", ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^psv_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr(res, "status", "connected"),
					resource.TestCheckResourceAttr(res, "agent_id", "agt_0123456789abcdef"),
					resource.TestCheckResourceAttr(res, "cloud", "hetzner"),
					resource.TestCheckResourceAttr(res, "monthly_price", "4.51"),
					resource.TestCheckResourceAttr(res, "currency", "EUR"),
					resource.TestCheckResourceAttr(res, "ssh", "off"),
					resource.TestCheckResourceAttr(res, "web", "public"),
					func(st *terraform.State) error {
						firstID = st.RootModule().Resources[res].Primary.ID
						s, _ := f.get("cloudServers", firstID)
						if s["server_type"] != "cx23" || s["location"] != "fsn1" {
							t.Errorf("the API created %v", s)
						}
						return nil
					},
				),
			},
			{Config: cfg("cx23", ""), PlanOnly: true},
			// A resize is the console's passkey-approved action: refused at plan time.
			{Config: cfg("ccx13", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`Resize in the console`)},
			// The exposure is set at creation.
			{Config: cfg("cx23", `web = "closed"`), PlanOnly: true, ExpectError: regexp.MustCompile(`Set when the server is created`)},
			// Resized in the console: the plan says to set the new type.
			{
				PreConfig: func() { f.mu.Lock(); f.coll("cloudServers")[firstID]["server_type"] = "ccx13"; f.mu.Unlock() },
				Config:    cfg("cx23", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`The server is ccx13`),
			},
			{Config: cfg("ccx13", ""), Check: resource.TestCheckResourceAttr(res, "server_type", "ccx13")},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"monthly_price", "currency", "status"}},
			{ResourceName: res, ImportState: true, ImportStateId: "web-1", ExpectError: regexp.MustCompile(`expected psv_`)},
			// Then the harness destroys it: the deletion waits until an approver's passkey in the console approves it.
			{Config: cfg("ccx13", ""), PlanOnly: true, PreConfig: func() { cloudFakeApproveWhenAsked(t, f) }},
		},
	})
}

func TestCloudServerPlanShowsThePrice(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	cloudFake(f)
	options := f.handlers["getCloudConnectionOptions"]
	f.handle("getCloudConnectionOptions", func(f *fakeAPI, r req) (int, any) {
		if r.Q.Has("server_type") {
			return 400, map[string]any{"error": "unknown query parameter server_type"}
		}
		return options(f, r)
	})
	f.set("cloudConnections", "pcn_00000000000000000001", map[string]any{"id": "pcn_00000000000000000001", "provider": "hetzner", "name": "p", "credential": "token", "last4": "abcd", "status": "ok", "account": map[string]any{}})
	cfg := func(loc, typ string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_server" "db" {
  connection_id = "pcn_00000000000000000001"
  name          = "db-1"
  location      = %q
  server_type   = %q
  image         = "ubuntu-24.04"
}
`, loc, typ)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg("fsn1", "ccx13"), PlanOnly: true, ExpectError: regexp.MustCompile(`ccx13 is not available in fsn1`)},
			{Config: cfg("hel1", "cx23"), PlanOnly: true, ExpectError: regexp.MustCompile(`no location "hel1"`)},
			{
				Config: cfg("nbg1", "ccx13"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectKnownValue("unrent_server.db", tfjsonpath.New("monthly_price"), knownvalue.StringExact("14.86")),
					plancheck.ExpectKnownValue("unrent_server.db", tfjsonpath.New("currency"), knownvalue.StringExact("EUR")),
				}},
				Check: resource.TestCheckResourceAttr("unrent_server.db", "monthly_price", "14.86"),
			},
			// Not approved within approval_timeout: destroy fails with the page and the digest, and nothing is deleted.
			{Config: cfg("nbg1", "ccx13"), Destroy: true, ExpectError: regexp.MustCompile(`(?s)needs\s+1\s+approver\s+passkey.*app\.unrent\.test/` + fakeOrg + `/servers.*digest`)},
			{
				Config: cfg("nbg1", "ccx13"), PlanOnly: true,
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					for _, s := range f.coll("cloudServers") {
						if s["status"] != "connected" || s["deletion"] == nil {
							t.Errorf("an unapproved destroy changed the server: %v", s)
						}
					}
				},
			},
			// Approved in the console now: the next destroy (the harness's) only waits for the deletion.
			{Config: cfg("nbg1", "ccx13"), PlanOnly: true, PreConfig: func() { cloudFakeApprove(f) }, ExpectNonEmptyPlan: true},
		},
	})
}

func TestCloudServerAzureNVMeZone(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	cloudFake(f)
	const connection = "pcn_00000000000000000001"
	f.set("cloudConnections", connection, map[string]any{"id": connection, "provider": "azure", "status": "ok"})
	cfg := func(zone string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_server" "db" {
  connection_id   = %q
  name            = "db-1"
  location        = "westeurope"
  server_type     = "Standard_D2s_v6"
  image           = "ubuntu-24.04"
  azure_nvme_zone = %q
}
`, connection, zone)
	}
	const res = "unrent_server.db"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg("1"), PlanOnly: true, ExpectError: regexp.MustCompile(`Azure NVMe zone unavailable`)},
			{Config: cfg("2"), Check: resource.TestCheckResourceAttr(res, "azure_nvme_zone", "2")},
			{Config: cfg("2"), PlanOnly: true},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"monthly_price", "currency", "status"}},
			{Config: cfg("2"), PlanOnly: true, PreConfig: func() { cloudFakeApproveWhenAsked(t, f) }},
		},
	})
}

func TestCloudServerFailedIsDismissed(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	cloudFake(f)
	f.set("cloudConnections", "pcn_00000000000000000001", map[string]any{"id": "pcn_00000000000000000001", "provider": "hetzner", "name": "p", "credential": "token", "last4": "abcd", "status": "ok", "account": map[string]any{}})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			for id, s := range f.coll("cloudServers") {
				if s["status"] != "deleted" || s["deletion"] != nil {
					t.Errorf("server %s: %v", id, s)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `
resource "unrent_server" "x" {
  connection_id = "pcn_00000000000000000001"
  name          = "fail-1"
  location      = "fsn1"
  server_type   = "cx23"
  image         = "ubuntu-24.04"
}
`,
			ExpectError: regexp.MustCompile(`server limit`),
		}},
	})
}
