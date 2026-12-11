package provider

// docs/members.md §3–§6 through OpenTofu against the fake API (membersFake): unrent_member.restricted, unrent_access_grant,
// unrent_passkey_revocation and the unrent_member_access data source. Restricting and revoking a grant apply at once;
// lifting a restriction, granting, and revoking or restoring a passkey wait for an admin's passkey (membersConfirm).

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestMemberRestriction(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	membersFake(f)
	const res = "unrent_member.dev"
	cfg := func(attrs string) string {
		return membersCfg(f, fmt.Sprintf("resource \"unrent_member\" \"dev\" {\n  user_id = %q\n  %s\n}\n", membersDev, attrs))
	}
	restricted := func(want bool) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if m, _ := f.get("members", membersDev); (m["restricted"] == true) != want {
				t.Errorf("the API holds restricted %v, want %v", m["restricted"], want)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg(`restricted = true`), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "restricted", "true"), restricted(true))},
			// An admin cannot be restricted: lifting the restriction comes first, then the role change.
			{Config: cfg("restricted = false\n  role = \"admin\""), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "restricted", "false"), resource.TestCheckResourceAttr(res, "role", "admin"), restricted(false))},
			// Back to developer, then restricted: the role change comes before the restriction.
			{Config: cfg("restricted = true\n  role = \"developer\""), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "restricted", "true"), restricted(true))},
		},
	})
}

func TestAccessGrantLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	membersFake(f)
	const res = "unrent_access_grant.staging"
	cfg := func(attrs string) string {
		return membersCfg(f, fmt.Sprintf(`resource "unrent_access_grant" "staging" {
  user_id    = %q
  scope_kind = "environment"
  scope      = "staging"
  %s
}
data "unrent_member_access" "dev" {
  user_id    = %q
  depends_on = [unrent_access_grant.staging]
}
`, membersDev, attrs, membersDev))
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if len(f.coll("grants")) != 0 {
				t.Errorf("destroy left grants: %v", f.coll("grants"))
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg("role = \"developer\"\n  expires_at = \"2099-01-02T03:04:05+01:00\"\n  reason = \"redesign\""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^grt_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr(res, "secrets", "write"),
					resource.TestCheckResourceAttr(res, "expires_at", "2099-01-02T03:04:05+01:00"),
					resource.TestCheckResourceAttr(res, "granted_by", membersOwner),
					resource.TestCheckResourceAttr("data.unrent_member_access.dev", "grants.#", "1"),
					resource.TestCheckResourceAttr("data.unrent_member_access.dev", "grants.0.expires_at", "2099-01-02T02:04:05Z"),
					resource.TestCheckResourceAttr("data.unrent_member_access.dev", "passkeys.0.id", membersDevKey),
				),
			},
			// The same instant spelled the same way: no change.
			{Config: cfg("role = \"developer\"\n  expires_at = \"2099-01-02T03:04:05+01:00\"\n  reason = \"redesign\""), PlanOnly: true},
			// A role change replaces it.
			{Config: cfg(`role = "viewer"`), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "role", "viewer"), resource.TestCheckResourceAttr(res, "secrets", "none"))},
			{ResourceName: res, ImportState: true, ImportStateIdFunc: func(s *terraform.State) (string, error) {
				return membersDev + "/" + s.RootModule().Resources[res].Primary.Attributes["id"], nil
			}, ImportStateVerify: true},
			{Config: cfg("role = \"viewer\"\n  secrets = \"reveal\""), ExpectError: regexp.MustCompile(`viewer grant has no secrets`)},
		},
	})
}

func TestAccessGrantRevokedElsewhereIsCreatedAgain(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	membersFake(f)
	cfg := membersCfg(f, fmt.Sprintf("resource \"unrent_access_grant\" \"p\" {\n  user_id = %q\n  scope_kind = \"project\"\n  scope = \"prj_default\"\n  role = \"viewer\"\n}\n", membersDev))
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() {
					for id := range f.coll("grants") {
						delete(f.coll("grants"), id)
					}
				},
				Config: cfg, PlanOnly: true, ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestPasskeyRevocationLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	membersFake(f)
	const res = "unrent_passkey_revocation.laptop"
	cfg := membersCfg(f, fmt.Sprintf("resource \"unrent_passkey_revocation\" \"laptop\" {\n  user_id = %q\n  credential_id = %q\n  reason = \"lost\"\n}\n", membersDev, membersDevKey))
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if k, _ := f.get("passkeys", membersDevKey); k["revoked"] != nil {
				t.Error("destroy did not restore the passkey")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", membersDev+"/"+membersDevKey),
					resource.TestCheckResourceAttr(res, "revoked_by", membersOwner),
					func(*terraform.State) error {
						if k, _ := f.get("passkeys", membersDevKey); k["revoked"] == nil {
							t.Error("the API does not hold the revocation")
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateId: membersDev + "/" + membersDevKey, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"reason"}},
			{ResourceName: res, ImportState: true, ImportStateId: "dev/key", ExpectError: regexp.MustCompile(`expected usr_`)},
		},
	})
}

func TestPasskeyRevocationWaitsForAPasskey(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	st := membersFake(f)
	st.confirm = ""
	cfg := membersCfg(f, fmt.Sprintf("resource \"unrent_passkey_revocation\" \"laptop\" {\n  user_id = %q\n  credential_id = %q\n}\n", membersDev, membersDevKey))
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg, ExpectError: regexp.MustCompile(`(?s)Passkey required.*members/requests/mrq_`)},
		},
	})
}
