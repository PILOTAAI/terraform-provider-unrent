package provider

// P22 gaps: seal-enroll (docs/terraform-v2.md §8), through OpenTofu against the fake API.
//
// unrent_sealed_value: the ciphertext opens with the recipient's identity; the plan is empty after apply (a refresh
// never seals again); the plaintext is in no state attribute and in no request (the resource makes no API call at
// all); a value_version bump seals again; import by the ciphertext records the configuration instead of sealing.
//
// unrent_enrollment_token (managed): created once; the token, installer line and user_data are sensitive values in
// the state; the plan stays empty (and a server whose user_data uses it is not replaced) after the token is used or
// expires; `rotate` replaces it and ends the old one; destroying it ends it; import is refused.

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

func sealEnrollOpen(t *testing.T, ident *age.X25519Identity, ciphertext string) string {
	t.Helper()
	r, err := age.Decrypt(armor.NewReader(strings.NewReader(ciphertext)), ident)
	if err != nil {
		t.Fatalf("the recipient's identity does not open the ciphertext: %v", err)
	}
	b, _ := io.ReadAll(r)
	return string(b)
}

func TestSealedValueLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ident, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	const first, second = "plaintext-one-6f1c2a9e", "plaintext-two-93bd04c7"
	cfg := func(value, version string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_sealed_value" "s" {
  recipient     = %q
  value_wo      = %q
  value_version = %q
}
`, ident.Recipient().String(), value, version)
	}
	ctFile := filepath.Join(t.TempDir(), "value.age")
	imported := func(version string) string {
		return fmt.Sprintf(`
import {
  to = unrent_sealed_value.imp
  id = file(%q)
}

resource "unrent_sealed_value" "imp" {
  recipient     = %q
  value_wo      = "ignored-after-import" # not sealed on import; sealed with the next value_version
  value_version = %q
}
`, ctFile, ident.Recipient().String(), version)
	}
	var cts []string
	opensTo := func(want string) resource.TestCheckFunc {
		return func(st *terraform.State) error {
			res := st.RootModule().Resources["unrent_sealed_value.s"]
			if res == nil {
				return fmt.Errorf("no unrent_sealed_value.s")
			}
			for k, v := range res.Primary.Attributes {
				if strings.Contains(v, first) || strings.Contains(v, second) {
					t.Errorf("state attribute %s holds the plaintext", k)
				}
			}
			ct := res.Primary.Attributes["ciphertext"]
			if !strings.HasPrefix(ct, armor.Header) {
				t.Errorf("ciphertext %q is not ASCII-armored age", ct)
			}
			if got := sealEnrollOpen(t, ident, ct); got != want {
				t.Errorf("opened %q, want %q", got, want)
			}
			if !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(res.Primary.Attributes["id"]) {
				t.Errorf("id %q", res.Primary.Attributes["id"])
			}
			if len(cts) == 0 || cts[len(cts)-1] != ct {
				cts = append(cts, ct)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: cfg(first, "1"), Check: opensTo(first)},
			// A refresh never seals again: the plan is empty, the ciphertext the same.
			{Config: cfg(first, "1"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}, Check: opensTo(first)},
			// A new value alone seals nothing (Terraform cannot see a write-only change)…
			{Config: cfg(second, "1"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}, Check: opensTo(first)},
			// …a value_version bump seals the new value.
			{
				Config:           cfg(second, "2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_sealed_value.s", plancheck.ResourceActionReplace)}},
				Check:            opensTo(second),
			},
			// Import by the ciphertext (an import block reading the file): the plan records recipient and value_version in
			// place, sealing nothing.
			{
				PreConfig: func() {
					if err := os.WriteFile(ctFile, []byte(cts[len(cts)-1]), 0o600); err != nil {
						t.Fatal(err)
					}
				},
				Config: cfg(second, "2") + imported("2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("unrent_sealed_value.imp", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("unrent_sealed_value.s", plancheck.ResourceActionNoop),
				}},
				Check: func(st *terraform.State) error {
					a := st.RootModule().Resources["unrent_sealed_value.imp"].Primary.Attributes
					if a["ciphertext"] != cts[len(cts)-1] || a["recipient"] != ident.Recipient().String() || a["value_version"] != "2" {
						t.Errorf("imported %v: the ciphertext kept, the configuration recorded", a)
					}
					if got := sealEnrollOpen(t, ident, a["ciphertext"]); got != second {
						t.Errorf("imported ciphertext opens to %q", got)
					}
					return nil
				},
			},
			{Config: cfg(second, "2") + imported("2"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			// After the import, a new value_version seals again.
			{
				Config:           cfg(second, "2") + imported("3"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_sealed_value.imp", plancheck.ResourceActionReplace)}},
				Check: func(st *terraform.State) error {
					a := st.RootModule().Resources["unrent_sealed_value.imp"].Primary.Attributes
					if a["ciphertext"] == cts[len(cts)-1] {
						t.Errorf("value_version 3 did not seal again")
					}
					if got := sealEnrollOpen(t, ident, a["ciphertext"]); got != "ignored-after-import" {
						t.Errorf("resealed ciphertext opens to %q", got)
					}
					return opensTo(second)(st)
				},
			},
			// Anything but an age file sealed to an X25519 recipient is refused.
			{
				Config: cfg(second, "2") + imported("3") + fmt.Sprintf(`
import {
  to = unrent_sealed_value.bad
  id = "not-a-ciphertext"
}

resource "unrent_sealed_value" "bad" {
  recipient = %q
  value_wo  = "x"
}
`, ident.Recipient().String()),
				ExpectError: regexp.MustCompile(`Not an age ciphertext`),
			},
		},
	})
	if len(cts) != 2 || cts[0] == cts[1] {
		t.Errorf("ciphertexts %d: create and the version bump each seal once", len(cts))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c != "getMe" {
			t.Errorf("unrent_sealed_value made an API call: %s", c)
		}
	}
}

func TestSealedValueImportIDForms(t *testing.T) {
	ident, _ := age.GenerateX25519Identity()
	armored, err := client.Seal(ident.Recipient().String(), "v")
	if err != nil {
		t.Fatal(err)
	}
	bin, _ := io.ReadAll(armor.NewReader(strings.NewReader(armored)))
	for name, id := range map[string]string{
		"armored":        armored,
		"base64 armored": base64.StdEncoding.EncodeToString([]byte(armored)),
		"base64 binary":  base64.StdEncoding.EncodeToString(bin),
	} {
		got, err := sealedValueFromImportID(id)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if sealEnrollOpen(t, ident, got) != "v" {
			t.Errorf("%s: does not open", name)
		}
	}
	scrypt, _ := age.NewScryptRecipient("passphrase")
	scrypt.SetWorkFactor(10)
	var out strings.Builder
	w := armor.NewWriter(&out)
	ew, _ := age.Encrypt(w, scrypt)
	_, _ = io.WriteString(ew, "v")
	_ = ew.Close()
	_ = w.Close()
	for _, id := range []string{"", "not-a-ciphertext", "-----BEGIN AGE ENCRYPTED FILE-----\nAAAA\n-----END AGE ENCRYPTED FILE-----\n", out.String()} {
		if _, err := sealedValueFromImportID(id); err == nil {
			t.Errorf("%q was accepted", id)
		}
	}
}

// sealEnrollFake is the fake API's enrollment tokens: created, used, ended, by id.
type sealEnrollFake struct {
	tokens  map[string]map[string]any // id → status (EnrollmentTokenStatus) plus "token"
	order   []string
	ended   []string
	forget  bool // the API no longer knows any token (404)
	creates int
}

func sealEnrollFakeAPI(f *fakeAPI) *sealEnrollFake {
	s := &sealEnrollFake{tokens: map[string]map[string]any{}}
	view := func(o map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range o {
			if k != "token" {
				out[k] = v
			}
		}
		return out
	}
	f.handle("createServerSettingsEnrollmentToken", func(f *fakeAPI, r req) (int, any) {
		s.creates++
		id := fmt.Sprintf("enr_%024x", s.creates)
		tok := fmt.Sprintf("unr_enr_seal%018d", s.creates)
		var bound any
		if ip, ok := r.Body["ip"].(string); ok {
			bound = ip
		}
		exp := time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339)
		s.tokens[id] = map[string]any{"id": id, "token": tok, "state": "open", "used": false, "expired": false, "expires_at": exp, "used_at": nil, "bound_ip": bound, "agent_id": nil, "join": nil}
		s.order = append(s.order, id)
		return 201, map[string]any{"id": id, "token": tok, "install_command": "curl -fsSL https://get.unrent.dev/install.sh | sudo sh -s -- --token " + tok, "expires_at": exp,
			"bound_ip": bound, "single_use": true, "confirm": "after the agent connects, an admin confirms the server with their passkey at https://app.unrent.dev/" + fakeOrg + "/servers/joins/<agent_id>"}
	})
	f.handle("getEnrollmentTokenStatus", func(f *fakeAPI, r req) (int, any) {
		o, ok := s.tokens[r.P["enrtoken"]]
		if !ok || s.forget {
			return notFound()
		}
		return 200, view(o)
	})
	f.handle("deleteEnrollmentTokenStatus", func(f *fakeAPI, r req) (int, any) {
		o, ok := s.tokens[r.P["enrtoken"]]
		if !ok {
			return notFound()
		}
		s.ended = append(s.ended, r.P["enrtoken"])
		if o["state"] == "open" {
			o["state"], o["expired"] = "expired", true
		}
		return 200, view(o)
	})
	return s
}

func TestEnrollmentTokenResourceLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	s := sealEnrollFakeAPI(f)
	cfg := func(rotate string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_enrollment_token" "app" {
  ip     = "203.0.113.7"
  rotate = { server = %q }
}

# Stands in for hcloud_server: a change of its user_data would replace the server.
resource "terraform_data" "server" {
  triggers_replace = unrent_enrollment_token.app.user_data
}
`, rotate)
	}
	lastToken := func() map[string]any {
		f.mu.Lock()
		defer f.mu.Unlock()
		return s.tokens[s.order[len(s.order)-1]]
	}
	var serverIDs []string
	check := func(state string, used bool) resource.TestCheckFunc {
		return func(st *terraform.State) error {
			a := st.RootModule().Resources["unrent_enrollment_token.app"].Primary.Attributes
			tok := lastToken()
			if a["id"] != tok["id"] || a["token"] != tok["token"] || a["bound_ip"] != "203.0.113.7" {
				t.Errorf("state %v, token %v", a, tok)
			}
			want := "#!/bin/sh\n# Unrent: enroll this server (one-time token; an admin confirms it with a passkey)\nset -eu\ncurl -fsSL https://get.unrent.dev/install.sh | sudo sh -s -- --token " + tok["token"].(string) + "\n"
			if a["user_data"] != want {
				t.Errorf("user_data %q", a["user_data"])
			}
			if a["state"] != state || a["used"] != fmt.Sprint(used) {
				t.Errorf("state %q used %q, want %s %v", a["state"], a["used"], state, used)
			}
			sid := st.RootModule().Resources["terraform_data.server"].Primary.ID
			if len(serverIDs) == 0 || serverIDs[len(serverIDs)-1] != sid {
				serverIDs = append(serverIDs, sid)
			}
			return nil
		}
	}
	empty := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy: func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(s.ended) != 2 || s.ended[1] != s.order[1] {
				t.Errorf("ended %v of %v: rotating ends the old token, destroying the new one", s.ended, s.order)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: cfg("a"), Check: check("open", false)},
			{Config: cfg("a"), ConfigPlanChecks: empty, Check: check("open", false)},
			// A server enrolled with it: the state says so, the plan stays empty, the server is not replaced.
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					o := s.tokens[s.order[0]]
					o["state"], o["used"], o["used_at"], o["agent_id"], o["join"] = "used", true, "2026-11-21T00:05:00Z", "agt_byo00000000000001", "pending"
				},
				Config: cfg("a"), ConfigPlanChecks: empty,
				Check: resource.ComposeTestCheckFunc(check("used", true),
					resource.TestCheckResourceAttr("unrent_enrollment_token.app", "agent_id", "agt_byo00000000000001"),
					resource.TestCheckResourceAttr("unrent_enrollment_token.app", "join", "pending")),
			},
			// Expired and forgotten by the API: still no change.
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					o := s.tokens[s.order[0]]
					o["state"], o["used"], o["expired"], o["used_at"], o["agent_id"], o["join"] = "expired", false, true, nil, nil, nil
				},
				Config: cfg("a"), ConfigPlanChecks: empty, Check: check("expired", false),
			},
			{
				PreConfig: func() {
					f.mu.Lock()
					s.forget = true
					f.mu.Unlock()
					enrollmentTokenResourceNow = func() time.Time { return time.Now().Add(time.Hour) }
				},
				Config: cfg("a"), ConfigPlanChecks: empty, Check: check("expired", false),
			},
			// rotate replaces the token (and so the server); the old one is ended.
			{
				PreConfig: func() {
					f.mu.Lock()
					s.forget = false
					f.mu.Unlock()
					enrollmentTokenResourceNow = time.Now
				},
				Config: cfg("b"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("unrent_enrollment_token.app", plancheck.ResourceActionReplace),
					plancheck.ExpectResourceAction("terraform_data.server", plancheck.ResourceActionReplace),
				}},
				Check: func(st *terraform.State) error {
					f.mu.Lock()
					if len(s.order) != 2 || len(s.ended) != 1 || s.ended[0] != s.order[0] {
						t.Errorf("tokens %v ended %v", s.order, s.ended)
					}
					f.mu.Unlock()
					return check("open", false)(st)
				},
			},
			{
				ResourceName: "unrent_enrollment_token.app", ImportState: true, ImportStateId: "enr_000000000000000000000001",
				ExpectError: regexp.MustCompile(`cannot be imported`),
			},
		},
	})
	if len(serverIDs) != 2 {
		t.Errorf("server ids %v: replaced only by rotate", serverIDs)
	}
}

func TestEnrollmentTokenResourceKeepsItsSecretsSensitive(t *testing.T) {
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, a := range schemas.ResourceSchemas["unrent_enrollment_token"].Block.Attributes {
		got[a.Name] = a.Sensitive
	}
	for _, n := range []string{"token", "install_command", "user_data"} {
		if !got[n] {
			t.Errorf("unrent_enrollment_token.%s is not sensitive", n)
		}
	}
	for _, a := range schemas.ResourceSchemas["unrent_sealed_value"].Block.Attributes {
		if a.Name == "value_wo" && (!a.WriteOnly || !a.Sensitive) {
			t.Errorf("unrent_sealed_value.value_wo must be write-only and sensitive")
		}
	}
}
