package provider

import (
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// P22 B: private registry hosts and credentials. The fake's two servers each open the password with their own key;
// what the API keeps is ciphertext only, and neither the requests nor the state carry the password in clear.

const (
	regAgent1 = "agt_reg00000000000000001"
	regAgent2 = "agt_reg00000000000000002"
)

func regFake(f *fakeAPI, ids map[string]*age.X25519Identity) {
	f.handle("listRegistries", func(f *fakeAPI, r req) (int, any) {
		hosts := []any{map[string]any{"host": "ghcr.io", "builtin": true}}
		var names []string
		for h := range f.coll("reg_hosts") {
			names = append(names, h)
		}
		sort.Strings(names)
		for _, h := range names {
			hosts = append(hosts, map[string]any{"host": h, "builtin": false})
		}
		creds := []any{}
		for _, c := range f.coll("reg_creds") {
			creds = append(creds, regView(c))
		}
		servers := []any{}
		for _, a := range []string{regAgent1, regAgent2} {
			servers = append(servers, map[string]any{"id": a, "name": a, "recipient": ids[a].Recipient().String(), "recipient_attestation": attested(a, ids[a].Recipient().String())})
		}
		return 200, map[string]any{"hosts": hosts, "credentials": creds, "servers": servers}
	})
	f.handle("addRegistryHost", func(f *fakeAPI, r req) (int, any) {
		h := r.Body["host"].(string)
		if _, ok := f.coll("reg_hosts")[h]; ok || h == "ghcr.io" {
			return 409, map[string]any{"error": "this registry is already allowed"}
		}
		f.coll("reg_hosts")[h] = map[string]any{}
		return 200, map[string]any{"hosts": []any{}, "credentials": []any{}, "servers": []any{}}
	})
	f.handle("removeRegistryHost", func(f *fakeAPI, r req) (int, any) {
		h := r.P["registry"]
		if _, ok := f.coll("reg_hosts")[h]; !ok {
			return notFound()
		}
		for _, c := range f.coll("reg_creds") {
			if c["registry"] == h {
				return 409, map[string]any{"error": "delete the credentials for this registry first"}
			}
		}
		delete(f.coll("reg_hosts"), h)
		return 200, map[string]any{"hosts": []any{}, "credentials": []any{}, "servers": []any{}}
	})
	open := func(sealed map[string]any) (map[string]string, string) {
		out := map[string]string{}
		for a, ct := range sealed {
			id, ok := ids[a]
			if !ok {
				return nil, "sealed: " + a + " is not a server of this organisation"
			}
			rd, err := age.Decrypt(armor.NewReader(strings.NewReader(ct.(string))), id)
			if err != nil {
				return nil, "sealed: passwords must be sealed (age, armored): " + err.Error()
			}
			b, _ := io.ReadAll(rd)
			out[a] = string(b)
		}
		return out, ""
	}
	f.handle("createRegistryCredential", func(f *fakeAPI, r req) (int, any) {
		reg := r.Body["registry"].(string)
		if _, ok := f.coll("reg_hosts")[reg]; !ok && reg != "ghcr.io" {
			return 400, map[string]any{"error": reg + " is not an allowed registry"}
		}
		pw, e := open(r.Body["sealed"].(map[string]any))
		if e != "" {
			return 400, map[string]any{"error": e}
		}
		id := fmt.Sprintf("rcr_%020x", f.seq+1)
		f.seq++
		c := map[string]any{"id": id, "registry": reg, "username": r.Body["username"], "opened": pw}
		f.coll("reg_creds")[id] = c
		return 201, regView(c)
	})
	f.handle("getRegistryCredential", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("reg_creds")[r.P["credential"]]
		if !ok {
			return notFound()
		}
		return 200, regView(c)
	})
	f.handle("replaceRegistryCredential", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("reg_creds")[r.P["credential"]]
		if !ok {
			return notFound()
		}
		pw, e := open(r.Body["sealed"].(map[string]any))
		if e != "" {
			return 400, map[string]any{"error": e}
		}
		merge(c, r.Body, "username")
		c["opened"] = pw
		return 200, regView(c)
	})
	f.handle("deleteRegistryCredential", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("reg_creds")[r.P["credential"]]; !ok {
			return notFound()
		}
		delete(f.coll("reg_creds"), r.P["credential"])
		return 200, map[string]any{"deleted": r.P["credential"]}
	})
}

// regView is a credential as the API answers it: never the password.
func regView(c map[string]any) map[string]any {
	var servers []string
	for a := range c["opened"].(map[string]string) {
		servers = append(servers, a)
	}
	sort.Strings(servers)
	return map[string]any{"id": c["id"], "registry": c["registry"], "username": c["username"], "servers": servers, "used_by": []string{}, "created_by": "usr_fake", "updated_at": 1}
}

func TestRegistryHostAndCredentialLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ids := map[string]*age.X25519Identity{}
	for _, a := range []string{regAgent1, regAgent2} {
		id, err := age.GenerateX25519Identity()
		if err != nil {
			t.Fatal(err)
		}
		ids[a] = id
	}
	regFake(f, ids)
	bodies := orgRecordBodies(f)
	const pw1, pw2 = "registry-password-one-0001", "registry-password-two-0002"
	cfg := func(user, pw, version, servers string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_registry_host" "acme" {
  host = "registry.example.com:5000"
}
resource "unrent_registry_credential" "acme" {
  registry            = unrent_registry_host.acme.host
  username            = %q
  password_wo         = %q
  credentials_version = %q
  %s
}
`, user, pw, version, servers)
	}
	const res = "unrent_registry_credential.acme"
	opened := func(want map[string]string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			id := s.RootModule().Resources[res].Primary.ID
			c, ok := f.get("reg_creds", id)
			if !ok {
				t.Fatalf("no credential %s", id)
			}
			got := c["opened"].(map[string]string)
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("servers opened %v, want %v", got, want)
			}
			return nil
		}
	}
	noPlaintext := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if strings.Contains(b, pw1) || strings.Contains(b, pw2) {
				t.Errorf("a request carried the password in clear: %s", b)
			}
		}
		for _, r := range s.RootModule().Resources {
			for k, v := range r.Primary.Attributes {
				if strings.Contains(v, pw1) || strings.Contains(v, pw2) {
					t.Errorf("state %s.%s holds the password", r.Type, k)
				}
			}
		}
		return nil
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if f.count("reg_creds") != 0 || f.count("reg_hosts") != 0 {
				t.Errorf("destroy left %d credentials, %d hosts", f.count("reg_creds"), f.count("reg_hosts"))
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Sealed to every server of the organisation.
			{
				Config: cfg("deploy", pw1, "1", ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^rcr_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr(res, "registry", "registry.example.com:5000"),
					resource.TestCheckResourceAttr(res, "server_ids.#", "2"),
					resource.TestCheckNoResourceAttr(res, "password_wo"),
					resource.TestCheckResourceAttr("unrent_registry_host.acme", "id", "registry.example.com:5000"),
					opened(map[string]string{regAgent1: pw1, regAgent2: pw1}),
					noPlaintext,
				),
			},
			{Config: cfg("deploy", pw1, "1", ""), PlanOnly: true},
			// A new password (credentials_version) and a new username: in place, the same id, sealed again.
			{
				Config:           cfg("ci", pw2, "2", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check:            resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "username", "ci"), opened(map[string]string{regAgent1: pw2, regAgent2: pw2}), noPlaintext),
			},
			// Only one server may open it.
			{
				Config: cfg("ci", pw2, "2", fmt.Sprintf("server_ids = [%q]", regAgent2)),
				Check:  resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "server_ids.#", "1"), opened(map[string]string{regAgent2: pw2}), noPlaintext),
			},
			// Removed in the console: planned again.
			{
				PreConfig: func() {
					f.mu.Lock()
					for k := range f.coll("reg_creds") {
						delete(f.coll("reg_creds"), k)
					}
					f.mu.Unlock()
				},
				Config:             cfg("ci", pw2, "2", fmt.Sprintf("server_ids = [%q]", regAgent2)),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{Config: cfg("ci", pw2, "2", fmt.Sprintf("server_ids = [%q]", regAgent2)), Check: noPlaintext},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"credentials_version"}},
			{ResourceName: "unrent_registry_host.acme", ImportState: true, ImportStateId: "registry.example.com:5000", ImportStateVerify: true},
			{ResourceName: res, ImportState: true, ImportStateId: "cred-1", ExpectError: regexp.MustCompile(`expected rcr_`)},
		},
	})
}

func TestRegistryCredentialUnknownServer(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ids := map[string]*age.X25519Identity{}
	for _, a := range []string{regAgent1, regAgent2} {
		id, _ := age.GenerateX25519Identity()
		ids[a] = id
	}
	regFake(f, ids)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `
resource "unrent_registry_credential" "gh" {
  registry    = "ghcr.io"
  username    = "bot"
  password_wo = "ghp_fake"
  server_ids  = ["agt_elsewhere000000000001"]
}
`,
			ExpectError: regexp.MustCompile(`agt_elsewhere000000000001 is not a server of this organisation`),
		}},
	})
	if f.count("reg_creds") != 0 {
		t.Error("a credential was created")
	}
}
