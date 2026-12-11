package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_member and unrent_invitation through OpenTofu against the fake API. The
// fake keeps the API's rule: nothing about a member changes on a token's word; a change is a request that a person
// confirms with their passkey in the console (here: membersConfirm, as that person), and only then is it applied.

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

const (
	membersDev    = "usr_dev00000000000000001"
	membersOwner  = "usr_own00000000000000001"
	membersNoKey  = "usr_nok00000000000000001"
	membersInvite = "new@example.com"
	membersDevKey = "AAAAAAAAAAAAAAAAAAAAAA"
)

// membersConfirm says what the person in the console does with a request when the provider first looks at it:
// "confirm" (their passkey; the change is applied), "refuse" (the console's change refuses it then), "" (nothing).
type membersFakeState struct {
	confirm string
}

func membersFake(f *fakeAPI) *membersFakeState {
	st := &membersFakeState{confirm: "confirm"}
	mem := f.coll("members")
	mem[membersDev] = map[string]any{"id": membersDev, "name": "Dev", "email": "dev@example.com", "role": "developer", "approver": false, "has_passkey": true}
	mem[membersOwner] = map[string]any{"id": membersOwner, "name": "Owner", "email": "owner@example.com", "role": "owner", "approver": true, "has_passkey": true}
	mem[membersNoKey] = map[string]any{"id": membersNoKey, "name": "No Key", "email": "nokey@example.com", "role": "viewer", "approver": false, "has_passkey": false}
	request := func(f *fakeAPI, kind, target string, change map[string]any) (int, any) {
		for _, r := range f.coll("memberRequests") {
			if r["kind"] == kind && r["target"] == target && r["state"] == "pending" {
				return 202, map[string]any{"status": "passkey_required", "request": r}
			}
		}
		f.seq++
		id := fmt.Sprintf("mrq_%020x", f.seq)
		r := map[string]any{"id": id, "kind": kind, "target": target, "change": change, "state": "pending", "expires_at": time.Now().Add(time.Hour).UnixMilli(), "approve_url": "https://app.unrent.dev/" + fakeOrg + "/members/requests/" + id, "requested_by": map[string]any{"id": membersOwner, "name": "Owner via terraform"}}
		f.coll("memberRequests")[id] = r
		return 202, map[string]any{"status": "passkey_required", "request": r}
	}
	// docs/members.md §3–§6: restriction, grants and passkeys. Narrowing applies at once; widening is a request.
	f.coll("passkeys")[membersDevKey] = map[string]any{"id": membersDevKey, "user": membersDev, "alg": "ES256", "backed_up": true, "created_at": int64(1700000000000), "last_used_at": nil, "sso_org": nil, "held": false, "revoked": nil}
	access := func(f *fakeAPI, user string) map[string]any {
		grants := []any{}
		ids := []string{}
		for id, g := range f.coll("grants") {
			if g["user"] == user {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		for _, id := range ids {
			g := map[string]any{}
			for k, v := range f.coll("grants")[id] {
				if k != "user" {
					g[k] = v
				}
			}
			grants = append(grants, g)
		}
		return map[string]any{"user": user, "restricted": f.coll("members")[user]["restricted"] == true, "restricted_at": nil, "restricted_by": nil, "grants": grants}
	}
	f.handle("getMemberAccess", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("members")[r.P["user"]]; !ok {
			return notFound()
		}
		return 200, map[string]any{"access": access(f, r.P["user"])}
	})
	f.handle("setMemberRestriction", func(f *fakeAPI, r req) (int, any) {
		m, ok := f.coll("members")[r.P["user"]]
		if !ok {
			return notFound()
		}
		if r.Body["restricted"] == true {
			if m["role"] != "developer" && m["role"] != "viewer" || m["approver"] == true {
				return 409, map[string]any{"error": "only a developer or viewer who is not an approver can be restricted"}
			}
			m["restricted"] = true
			return 200, map[string]any{"access": access(f, r.P["user"])}
		}
		if m["restricted"] != true {
			return 200, map[string]any{"access": access(f, r.P["user"])}
		}
		return request(f, "member.unrestrict", r.P["user"], map[string]any{})
	})
	f.handle("createMemberGrant", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("members")[r.P["user"]]; !ok {
			return notFound()
		}
		if r.Body["role"] == "viewer" && r.Body["secrets"] != nil && r.Body["secrets"] != "none" {
			return 400, map[string]any{"error": "a viewer grant has no secrets"}
		}
		change := map[string]any{}
		merge(change, r.Body, "scope_kind", "scope", "role", "secrets", "expires_at", "reason")
		return request(f, "grant.create", fmt.Sprintf("%s/%s/%s", r.P["user"], r.Body["scope_kind"], r.Body["scope"]), change)
	})
	f.handle("deleteMemberGrant", func(f *fakeAPI, r req) (int, any) {
		g, ok := f.coll("grants")[r.P["grant"]]
		if !ok || g["user"] != r.P["user"] {
			return notFound()
		}
		delete(f.coll("grants"), r.P["grant"])
		return 200, map[string]any{"revoked": r.P["grant"]}
	})
	f.handle("listMemberPasskeys", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("members")[r.P["user"]]; !ok {
			return notFound()
		}
		keys := []any{}
		for _, k := range f.coll("passkeys") {
			if k["user"] == r.P["user"] {
				keys = append(keys, k)
			}
		}
		return 200, map[string]any{"passkeys": keys}
	})
	for op, kind := range map[string]string{"revokeMemberPasskey": "passkey.revoke", "restoreMemberPasskey": "passkey.restore"} {
		f.handle(op, func(f *fakeAPI, r req) (int, any) {
			k, ok := f.coll("passkeys")[r.P["credential"]]
			if !ok || k["user"] != r.P["user"] {
				return notFound()
			}
			change := map[string]any{}
			merge(change, r.Body, "reason")
			return request(f, kind, r.P["user"]+"/"+r.P["credential"], change)
		})
	}
	f.handle("getMember", func(f *fakeAPI, r req) (int, any) {
		m, ok := f.coll("members")[r.P["user"]]
		if !ok {
			return notFound()
		}
		return 200, map[string]any{"member": m}
	})
	f.handle("updateMember", func(f *fakeAPI, r req) (int, any) {
		m, ok := f.coll("members")[r.P["user"]]
		if !ok {
			return notFound()
		}
		if r.Body["approver"] == true && m["has_passkey"] != true {
			return 409, map[string]any{"error": "an approver needs a registered passkey"}
		}
		// docs/members.md §2: status is a request of its own; a suspended member's role cannot change.
		if status, ok := r.Body["status"]; ok {
			if _, role := r.Body["role"]; role || r.Body["approver"] != nil {
				return 400, map[string]any{"error": "status is changed on its own: send role or approver in another request"}
			}
			cur := m["status"]
			if cur == nil {
				cur = "active"
			}
			if status == cur {
				return 200, map[string]any{"member": m}
			}
			if status == "suspended" {
				change := map[string]any{}
				merge(change, r.Body, "reason")
				return request(f, "member.suspend", r.P["user"], change)
			}
			return request(f, "member.reactivate", r.P["user"], map[string]any{})
		}
		if m["status"] == "suspended" {
			return 409, map[string]any{"error": "member_suspended"}
		}
		change := map[string]any{}
		merge(change, r.Body, "role", "approver")
		return request(f, "member.update", r.P["user"], change)
	})
	f.handle("removeMember", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("members")[r.P["user"]]; !ok {
			return notFound()
		}
		return request(f, "member.remove", r.P["user"], map[string]any{})
	})
	f.handle("createInvitation", func(f *fakeAPI, r req) (int, any) {
		for _, i := range f.coll("invitations") {
			if i["email"] == r.Body["email"] && i["state"] == "pending" {
				return 409, map[string]any{"error": "invite_exists"}
			}
		}
		return request(f, "invitation.create", r.Body["email"].(string), map[string]any{"role": r.Body["role"]})
	})
	f.handle("getInvitation", func(f *fakeAPI, r req) (int, any) {
		i, ok := f.coll("invitations")[r.P["invitation"]]
		if !ok {
			return notFound()
		}
		return 200, map[string]any{"invitation": i}
	})
	f.handle("revokeInvitation", func(f *fakeAPI, r req) (int, any) {
		i, ok := f.coll("invitations")[r.P["invitation"]]
		if !ok || i["state"] != "pending" {
			return notFound()
		}
		i["state"] = "revoked"
		return 200, map[string]any{"revoked": r.P["invitation"]}
	})
	f.handle("getMemberRequest", func(f *fakeAPI, r req) (int, any) {
		q, ok := f.coll("memberRequests")[r.P["request"]]
		if !ok {
			return notFound()
		}
		if q["state"] == "pending" {
			switch st.confirm {
			case "confirm":
				target := q["target"].(string)
				change := q["change"].(map[string]any)
				switch q["kind"] {
				case "member.update":
					merge(f.coll("members")[target], change, "role", "approver")
					q["result"] = map[string]any{"member": f.coll("members")[target]}
				case "member.suspend":
					f.coll("members")[target]["status"] = "suspended"
					f.coll("members")[target]["reason"] = change["reason"]
					q["result"] = map[string]any{"member": f.coll("members")[target]}
				case "member.reactivate":
					f.coll("members")[target]["status"] = "active"
					q["result"] = map[string]any{"member": f.coll("members")[target]}
				case "member.unrestrict":
					f.coll("members")[target]["restricted"] = false
					q["result"] = map[string]any{"access": map[string]any{"user": target, "restricted": false}}
				case "grant.create":
					parts := strings.SplitN(target, "/", 3)
					for id, g := range f.coll("grants") {
						if g["user"] == parts[0] && g["scope_kind"] == parts[1] && g["scope"] == parts[2] {
							delete(f.coll("grants"), id)
						}
					}
					f.seq++
					id := fmt.Sprintf("grt_%020x", f.seq)
					secrets := change["secrets"]
					if secrets == nil {
						secrets = map[bool]string{true: "none", false: "write"}[change["role"] == "viewer"]
					}
					var expires any
					if e, ok := change["expires_at"].(string); ok {
						t, _ := time.Parse(time.RFC3339, e)
						expires = t.UnixMilli()
					}
					g := map[string]any{"id": id, "user": parts[0], "scope_kind": parts[1], "scope": parts[2], "role": change["role"], "secrets": secrets, "expires_at": expires, "reason": change["reason"], "granted_by": membersOwner, "created_at": time.Now().UnixMilli(), "request": q["id"]}
					f.coll("grants")[id] = g
					q["result"] = map[string]any{"grant": g}
				case "passkey.revoke", "passkey.restore":
					cred := target[strings.Index(target, "/")+1:]
					k := f.coll("passkeys")[cred]
					if q["kind"] == "passkey.revoke" {
						k["revoked"] = map[string]any{"at": time.Now().UnixMilli(), "by": membersOwner, "reason": change["reason"]}
					} else {
						k["revoked"] = nil
					}
					q["result"] = map[string]any{"passkey": k}
				case "member.remove":
					delete(f.coll("members"), target)
					q["result"] = map[string]any{"removed": target}
				case "invitation.create":
					f.seq++
					id := fmt.Sprintf("inv_%020d", f.seq)
					f.coll("invitations")[id] = map[string]any{"id": id, "email": target, "role": change["role"], "state": "pending", "expires_at": time.Now().Add(7 * 24 * time.Hour).UnixMilli(), "invited_by": map[string]any{"id": membersOwner, "name": "Owner"}}
					q["result"] = map[string]any{"invite": map[string]any{"id": id}, "sent": true}
				}
				q["state"] = "done"
			case "refuse":
				q["state"] = "failed"
				q["error"] = "owner role required"
			}
		}
		return 200, map[string]any{"request": q}
	})
	return st
}

func membersCfg(f *fakeAPI, body string) string { return f.providerConfig() + body }

func TestMemberLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	membersFake(f)
	const res = "unrent_member.dev"
	cfg := func(attrs string) string {
		return membersCfg(f, fmt.Sprintf("resource \"unrent_member\" \"dev\" {\n  user_id = %q\n  %s\n}\n", membersDev, attrs))
	}
	role := func(want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if m, _ := f.get("members", membersDev); m["role"] != want {
				t.Errorf("the API holds role %v, want %s", m["role"], want)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("members", membersDev); ok {
				t.Error("destroy left the member in the organisation")
			}
			return nil
		},
		Steps: []resource.TestStep{
			// The role change is a request; confirmed with a passkey in the console, it is applied.
			{
				Config: cfg(`role = "admin"`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", membersDev),
					resource.TestCheckResourceAttr(res, "role", "admin"),
					resource.TestCheckResourceAttr(res, "approver", "false"),
					resource.TestCheckResourceAttr(res, "email", "dev@example.com"),
					resource.TestCheckResourceAttr(res, "has_passkey", "true"),
					role("admin"),
				),
			},
			{Config: cfg(`role = "admin"`), PlanOnly: true},
			// The approver flag, in place.
			{
				Config:           cfg("role = \"admin\"\n  approver = true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check:            resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "approver", "true"), role("admin")),
			},
			// Changed in the console: the plan puts it back (through another request).
			{
				PreConfig: func() { f.mu.Lock(); f.coll("members")[membersDev]["role"] = "viewer"; f.mu.Unlock() },
				Config:    cfg("role = \"admin\"\n  approver = true"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg("role = \"admin\"\n  approver = true"), Check: role("admin")},
			{ResourceName: res, ImportState: true, ImportStateId: membersDev, ImportStateVerify: true},
			{ResourceName: res, ImportState: true, ImportStateId: "dev", ExpectError: regexp.MustCompile(`expected usr_`)},
		},
	})
	// Every change went through a request: the provider never called anything that confirms.
	for _, c := range orgCalls(f) {
		if strings.Contains(strings.ToLower(c), "approve") || strings.Contains(strings.ToLower(c), "confirm") {
			t.Errorf("the provider called %s", c)
		}
	}
}

// docs/members.md §2: status suspends and reactivates through requests of their own, each confirmed with a passkey;
// a role change waits until after reactivating, and comes before suspending.
func TestMemberSuspension(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	membersFake(f)
	const res = "unrent_member.dev"
	cfg := func(attrs string) string {
		return membersCfg(f, fmt.Sprintf("resource \"unrent_member\" \"dev\" {\n  user_id = %q\n  %s\n}\n", membersDev, attrs))
	}
	held := func(status, role string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			m, _ := f.get("members", membersDev)
			if s, _ := m["status"].(string); s != status && !(status == "active" && s == "") {
				t.Errorf("the API holds status %v, want %s", m["status"], status)
			}
			if m["role"] != role {
				t.Errorf("the API holds role %v, want %s", m["role"], role)
			}
			return nil
		}
	}
	kinds := func() []string {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out []string
		for _, q := range f.coll("memberRequests") {
			out = append(out, q["id"].(string)+" "+q["kind"].(string))
		}
		return out
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg(`role = "developer"`), Check: resource.TestCheckResourceAttr(res, "status", "active")},
			// Suspending together with a role change: the role first (a suspended member's role cannot change).
			{
				Config: cfg("role = \"viewer\"\n  status = \"suspended\"\n  reason = \"left the team\""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "status", "suspended"),
					resource.TestCheckResourceAttr(res, "role", "viewer"),
					held("suspended", "viewer"),
					func(*terraform.State) error {
						if m, _ := f.get("members", membersDev); m["reason"] != "left the team" {
							t.Errorf("the reason sent was %v", m["reason"])
						}
						return nil
					},
				),
			},
			{Config: cfg("role = \"viewer\"\n  status = \"suspended\"\n  reason = \"left the team\""), PlanOnly: true},
			// Reactivated in the console: the plan suspends them again.
			{
				PreConfig: func() { f.mu.Lock(); f.coll("members")[membersDev]["status"] = "active"; f.mu.Unlock() },
				Config:    cfg("role = \"viewer\"\n  status = \"suspended\"\n  reason = \"left the team\""), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{PreConfig: func() { f.mu.Lock(); f.coll("members")[membersDev]["status"] = "suspended"; f.mu.Unlock() }, Config: cfg("role = \"viewer\"\n  status = \"suspended\"\n  reason = \"left the team\""), PlanOnly: true},
			// Reactivating together with a role change: reactivated first, then the role.
			{
				Config: cfg("role = \"admin\"\n  status = \"active\""),
				Check:  resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "status", "active"), held("active", "admin")),
			},
			{ResourceName: res, ImportState: true, ImportStateId: membersDev, ImportStateVerify: true},
		},
	})
	got := kinds()
	sort.Strings(got)
	// The harness then destroys the managed member. Removal must use its own approval request.
	want := []string{"member.update", "member.suspend", "member.reactivate", "member.update", "member.remove"}
	if len(got) != len(want) {
		t.Fatalf("requests %v, want kinds %v in order", got, want)
	}
	for i, k := range want {
		if !strings.HasSuffix(got[i], " "+k) {
			t.Errorf("request %d is %s, want %s (all: %v)", i, got[i], k, got)
		}
	}
}

func TestMemberWaitsAndNeverConfirms(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	st := membersFake(f)
	st.confirm = ""
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			// Nobody confirms: the apply fails with the page to confirm it on, and nothing changed.
			{
				Config:      membersCfg(f, fmt.Sprintf("resource \"unrent_member\" \"dev\" {\n  user_id = %q\n  role = \"admin\"\n}\n", membersDev)),
				ExpectError: regexp.MustCompile(`(?s)Passkey required.*members/requests/mrq_`),
			},
			// Refused now, as the console would (an approver needs a passkey): nothing is asked.
			{
				Config:      membersCfg(f, fmt.Sprintf("resource \"unrent_member\" \"nokey\" {\n  user_id = %q\n  approver = true\n}\n", membersNoKey)),
				ExpectError: regexp.MustCompile(`an approver needs a registered passkey`),
			},
			// Not a member: invite them first.
			{
				Config:      membersCfg(f, "resource \"unrent_member\" \"ghost\" {\n  user_id = \"usr_ghost000000000000001\"\n  role = \"viewer\"\n}\n"),
				ExpectError: regexp.MustCompile(`not a member of the organisation`),
			},
		},
	})
	if m, _ := f.get("members", membersDev); m["role"] != "developer" {
		t.Errorf("an unconfirmed request changed the member: %v", m["role"])
	}
	// Confirmed but refused by the console's checks then: the reason is shown.
	g := newFakeAPI(t)
	membersFake(g).confirm = "refuse"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config:      membersCfg(g, fmt.Sprintf("resource \"unrent_member\" \"dev\" {\n  user_id = %q\n  role = \"owner\"\n}\n", membersDev)),
			ExpectError: regexp.MustCompile(`(?s)refused it when it was\s+confirmed:\s+owner\s+role required`),
		}},
	})
}

// memberRequestWait, directly: done, failed, dismissed, the timeout and approval_timeout 0, with no real sleeping.
func TestMemberRequestWait(t *testing.T) {
	f := newFakeAPI(t)
	st := membersFake(f)
	c := &client.Client{API: f.srv.URL, Org: fakeOrg, Token: "t", HTTP: http.DefaultClient, ApprovalTimeout: time.Minute, Poll: time.Second}
	clock := time.Unix(0, 0)
	c.Now = func() time.Time { return clock }
	c.Sleep = func(context.Context, time.Duration) error { clock = clock.Add(time.Second); return nil }
	ask := func() *memberRequestAPI {
		var out memberRequestAcceptedAPI
		if _, err := c.Do(context.Background(), client.OpUpdateMember, client.Params{"user": membersDev}, map[string]any{"role": "viewer"}, &out); err != nil || out.Request == nil {
			t.Fatalf("updateMember: %v %+v", err, out)
		}
		return out.Request
	}
	res, err := memberRequestWait(context.Background(), c, ask())
	if err != nil || res["member"] == nil {
		t.Fatalf("confirmed: %v %v", res, err)
	}
	st.confirm = ""
	_, err = memberRequestWait(context.Background(), c, ask())
	if err == nil || !strings.Contains(err.Error(), "not confirmed within 1m0s") || !strings.Contains(err.Error(), "/members/requests/mrq_") {
		t.Fatalf("timeout: %v", err)
	}
	c.ApprovalTimeout = 0
	if _, err = memberRequestWait(context.Background(), c, ask()); err == nil || !strings.Contains(err.Error(), "does not wait") {
		t.Fatalf("approval_timeout 0: %v", err)
	}
	c.ApprovalTimeout = time.Minute
	r := ask()
	f.mu.Lock()
	f.coll("memberRequests")[r.ID]["state"] = "dismissed"
	f.mu.Unlock()
	if _, err = memberRequestWait(context.Background(), c, r); err == nil || !strings.Contains(err.Error(), "dismissed") {
		t.Fatalf("dismissed: %v", err)
	}
}

func TestInvitationLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	membersFake(f)
	const res = "unrent_invitation.new"
	cfg := func(role string) string {
		return membersCfg(f, fmt.Sprintf("resource \"unrent_invitation\" \"new\" {\n  email = %q\n  role  = %q\n}\n", membersInvite, role))
	}
	var first string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			for id, i := range f.coll("invitations") {
				if i["state"] == "pending" {
					t.Errorf("destroy left invitation %s pending", id)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg("developer"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^inv_[0-9a-z]{20}$`)),
					resource.TestCheckResourceAttr(res, "state", "pending"),
					resource.TestCheckResourceAttr(res, "invited_by", membersOwner),
					func(s *terraform.State) error { first = s.RootModule().Resources[res].Primary.ID; return nil },
				),
			},
			{Config: cfg("developer"), PlanOnly: true},
			{ResourceName: res, ImportState: true, ImportStateVerify: true},
			// Another role is a new invitation: the old link is revoked, the new one waits for a passkey again.
			{
				Config:           cfg("viewer"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionDestroyBeforeCreate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "role", "viewer"),
					func(*terraform.State) error {
						if i, _ := f.get("invitations", first); i["state"] != "revoked" {
							t.Errorf("the old invitation is %v", i["state"])
						}
						return nil
					},
				),
			},
			// Revoked in the console: planned again.
			{
				PreConfig: func() {
					f.mu.Lock()
					for _, i := range f.coll("invitations") {
						i["state"] = "revoked"
					}
					f.mu.Unlock()
				},
				Config: cfg("viewer"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg("viewer"), Check: resource.TestCheckResourceAttr(res, "state", "pending")},
			{ResourceName: res, ImportState: true, ImportStateId: "x", ExpectError: regexp.MustCompile(`expected inv_`)},
		},
	})
}

func TestInvitationAcceptedStaysAndIsNotRevoked(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	membersFake(f)
	cfg := membersCfg(f, fmt.Sprintf("resource \"unrent_invitation\" \"new\" {\n  email = %q\n  role  = \"admin\"\n}\n", membersInvite))
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg},
			// The person joined: the plan stays empty, and destroying it later revokes nothing.
			{
				PreConfig: func() {
					f.mu.Lock()
					for _, i := range f.coll("invitations") {
						i["state"] = "accepted"
					}
					f.mu.Unlock()
				},
				Config: cfg, Check: resource.TestCheckResourceAttr("unrent_invitation.new", "state", "accepted"),
			},
			{Config: cfg, PlanOnly: true},
		},
	})
	for _, c := range orgCalls(f) {
		if c == "revokeInvitation" {
			t.Error("an accepted invitation was revoked")
		}
	}
}
