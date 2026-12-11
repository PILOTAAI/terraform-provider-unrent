package provider

// P22 D: ci-policy (docs/terraform-v2.md §3.D): unrent_ci_link, unrent_policy and unrent_byok_signer through OpenTofu
// against the fake API. The fake keeps the API's rules that matter here: a CI link gets `manage` only once a person
// confirms it with their passkey in the console (P22 gaps: ci-manage; here: ciManageFakeState.confirm);
// the two-person rule and every BYOK switch are policy jobs held for approval (202 approval_required), which the
// provider waits for; a key must be proved by the signer before it is activated; a retired key cannot come back.

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func ciPolicyStrings(v any) []string {
	out := []string{}
	if xs, ok := v.([]any); ok {
		for _, x := range xs {
			out = append(out, x.(string))
		}
	}
	sort.Strings(out)
	return out
}

// ciManageFakeState says what the admin in the console does with a held manage grant when the provider first looks
// at it: "confirm" (their passkey; the change is made), "" (nothing). P22 gaps: ci-manage.
type ciManageFakeState struct {
	confirm string
}

// ciLinkFake: CI links as src/api-v1/ci.ts keeps them; granting manage is held as a request (202 passkey_required)
// that only the person in the console confirms (getCiManageRequest makes the change when st.confirm says so). P22
// gaps: ghes: github_host (default github.com) names the server and the link; a held new link's request names it too.
func ciLinkFake(f *fakeAPI) *ciManageFakeState {
	st := &ciManageFakeState{confirm: "confirm"}
	// P22 gaps: ci-manage
	hold := func(f *fakeAPI, kind, target string, change map[string]any) (int, any) {
		for _, q := range f.coll("ciManageRequests") {
			if q["kind"] == kind && q["target"] == target && q["state"] == "pending" {
				return 202, map[string]any{"status": "passkey_required", "request": q}
			}
		}
		f.seq++
		id := fmt.Sprintf("cmr_%020x", f.seq)
		q := map[string]any{"id": id, "kind": kind, "target": target, "change": change, "state": "pending", "expires_at": 4102444800000, "approve_url": "https://app.unrent.dev/" + fakeOrg + "/settings/ci/" + id, "requested_by": map[string]any{"id": "usr_owner", "name": "Owner via terraform"}}
		f.coll("ciManageRequests")[id] = q
		return 202, map[string]any{"status": "passkey_required", "request": q}
	}
	scopes := func(v any) []string {
		s := []string{"read"}
		for _, x := range ciPolicyStrings(v) {
			if x != "read" {
				s = append(s, x)
			}
		}
		return s
	}
	out := func(l map[string]any) map[string]any {
		return map[string]any{"link": l}
	}
	// P22 gaps: ghes: the server a body names (github.com by default), or why the API refuses it.
	hostOf := func(body map[string]any) (host, provider, refused string) {
		host, _ = body["github_host"].(string)
		switch {
		case host == "" || host == "github.com":
			return "github.com", "github", ""
		case body["provider"] != "ghes":
			return "", "", "provider github is github.com: use provider ghes with github_host"
		default:
			return host, "ghes", ""
		}
	}
	create := func(f *fakeAPI, body map[string]any) map[string]any {
		host, provider, _ := hostOf(body)
		f.seq++
		sc := []string{"read", "deploy"}
		if _, ok := body["scopes"]; ok {
			sc = scopes(body["scopes"])
		}
		// Link policy (docs/api.md §4): the events default to the writer-started ones; any workflow; any runner.
		events := []string{"push", "workflow_dispatch", "release", "schedule", "merge_group", "repository_dispatch", "deployment"}
		if v, ok := body["events"]; ok {
			events = ciPolicyStrings(v)
		}
		hosted, _ := body["github_hosted_only"].(bool)
		l := map[string]any{"id": fmt.Sprintf("cil_%024d", f.seq), "provider": provider, "github_host": host, "repository_id": body["repository_id"], "repository": body["repository"], "environment": body["environment"],
			"refs": ciPolicyStrings(body["refs"]), "gh_environments": ciPolicyStrings(body["gh_environments"]), "scopes": sc, "created_by": "usr_owner", "created_at": 1, "last_used_at": nil,
			"events": events, "workflows": ciPolicyStrings(body["workflows"]), "github_hosted_only": hosted}
		f.coll("ciLinks")[l["id"].(string)] = l
		return l
	}
	change := func(l map[string]any, body map[string]any) {
		if s, ok := body["scopes"]; ok {
			l["scopes"] = scopes(s)
		}
		if v, ok := body["refs"]; ok {
			l["refs"] = ciPolicyStrings(v)
		}
		if v, ok := body["gh_environments"]; ok {
			l["gh_environments"] = ciPolicyStrings(v)
		}
		if v, ok := body["repository"]; ok {
			l["repository"] = v
		}
		if v, ok := body["events"]; ok {
			l["events"] = ciPolicyStrings(v)
		}
		if v, ok := body["workflows"]; ok {
			l["workflows"] = ciPolicyStrings(v)
		}
		if v, ok := body["github_hosted_only"].(bool); ok {
			l["github_hosted_only"] = v
		}
	}
	f.handle("createCiLink", func(f *fakeAPI, r req) (int, any) {
		host, provider, refused := hostOf(r.Body)
		if refused != "" {
			return 400, map[string]any{"error": refused}
		}
		for _, l := range f.coll("ciLinks") {
			if l["repository_id"] == r.Body["repository_id"] && l["environment"] == r.Body["environment"] && l["github_host"] == host {
				return 409, map[string]any{"error": "this repository is already linked to this environment"}
			}
		}
		if slices.Contains(ciPolicyStrings(r.Body["scopes"]), "manage") {
			// As src/ci-manage/hold.ts: the request names the server (<host>/<id> on GHES) and keeps the host in the change.
			key := fmt.Sprintf("%v", r.Body["repository_id"])
			if provider == "ghes" {
				key = host + "/" + key
			}
			change := map[string]any{}
			for k, v := range r.Body {
				change[k] = v
			}
			change["github_host"] = host
			return hold(f, "ci_link.create", fmt.Sprintf("%s@%v", key, r.Body["environment"]), change)
		}
		return 201, out(create(f, r.Body))
	})
	f.handle("getCiLink", func(f *fakeAPI, r req) (int, any) {
		l, ok := f.coll("ciLinks")[r.P["cilink"]]
		if !ok {
			return notFound()
		}
		return 200, out(l)
	})
	f.handle("updateCiLink", func(f *fakeAPI, r req) (int, any) {
		l, ok := f.coll("ciLinks")[r.P["cilink"]]
		if !ok {
			return notFound()
		}
		if v, ok := r.Body["github_host"]; ok && v != l["github_host"] {
			return 400, map[string]any{"error": "github_host names the link"}
		}
		if s, ok := r.Body["scopes"]; ok && slices.Contains(ciPolicyStrings(s), "manage") && !slices.Contains(l["scopes"].([]string), "manage") {
			return hold(f, "ci_link.update", r.P["cilink"], r.Body)
		}
		change(l, r.Body)
		return 200, out(l)
	})
	f.handle("getCiManageRequest", func(f *fakeAPI, r req) (int, any) {
		q, ok := f.coll("ciManageRequests")[r.P["cimanagerequest"]]
		if !ok {
			return notFound()
		}
		if q["state"] == "pending" && st.confirm == "confirm" {
			body := q["change"].(map[string]any)
			var l map[string]any
			if q["kind"] == "ci_link.create" {
				l = create(f, body)
			} else {
				l = f.coll("ciLinks")[q["target"].(string)]
				change(l, body)
			}
			q["state"] = "done"
			q["result"] = out(l)
		}
		return 200, map[string]any{"request": q}
	})
	f.handle("deleteCiLink", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("ciLinks")[r.P["cilink"]]; !ok {
			return notFound()
		}
		delete(f.coll("ciLinks"), r.P["cilink"])
		return 200, map[string]any{"deleted": r.P["cilink"]}
	})
	return st
}

func TestCiLinkLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ciLinkFake(f)
	cfg := func(repo, env, refs, extra string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_ci_link" "app" {
  repository_id = "74"
  repository    = %q
  environment   = %q
  refs          = [%s]
  %s
}
`, repo, env, refs, extra)
	}
	const res = "unrent_ci_link.app"
	var firstID string
	sameID := func(st *terraform.State) error {
		if id := st.RootModule().Resources[res].Primary.ID; id != firstID {
			t.Errorf("the id changed: %s, was %s", id, firstID)
		}
		return nil
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("ciLinks"); n != 0 {
				t.Errorf("destroy left %d links", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg("octo-org/octo-repo", "staging", `"refs/heads/main"`, ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^cil_[0-9a-z]{24}$`)),
					resource.TestCheckResourceAttr(res, "scopes.#", "2"),
					resource.TestCheckTypeSetElemAttr(res, "scopes.*", "deploy"),
					resource.TestCheckNoResourceAttr(res, "github_environments"),
					resource.TestCheckResourceAttr(res, "created_by", "usr_owner"),
					func(st *terraform.State) error { firstID = st.RootModule().Resources[res].Primary.ID; return nil },
				),
			},
			{Config: cfg("octo-org/octo-repo", "staging", `"refs/heads/main"`, ""), PlanOnly: true},
			// Refs, GitHub environments, scopes and the display name: in place, the same id.
			{
				Config:           cfg("octo-org/renamed", "staging", `"refs/heads/main", "refs/tags/v*"`, `github_environments = ["prod"]`+"\n"+`scopes = ["read", "deploy", "operate"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "repository", "octo-org/renamed"),
					resource.TestCheckResourceAttr(res, "refs.#", "2"),
					resource.TestCheckTypeSetElemAttr(res, "github_environments.*", "prod"),
					resource.TestCheckTypeSetElemAttr(res, "scopes.*", "operate"),
					sameID,
				),
			},
			// Changed in the console (a ref added): the plan puts it back.
			{
				PreConfig: func() {
					f.mu.Lock()
					f.coll("ciLinks")[firstID]["refs"] = []string{"refs/heads/dev", "refs/heads/main", "refs/tags/v*"}
					f.mu.Unlock()
				},
				Config: cfg("octo-org/renamed", "staging", `"refs/heads/main", "refs/tags/v*"`, `github_environments = ["prod"]`+"\n"+`scopes = ["read", "deploy", "operate"]`), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg("octo-org/renamed", "staging", `"refs/heads/main", "refs/tags/v*"`, `github_environments = ["prod"]`+"\n"+`scopes = ["read", "deploy", "operate"]`), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "refs.#", "2"), sameID)},
			// Link policy: narrower events, named workflows, GitHub-hosted runners only; in place.
			{
				Config: cfg("octo-org/renamed", "staging", `"refs/heads/main", "refs/tags/v*"`, `github_environments = ["prod"]`+"\n"+`scopes = ["read", "deploy", "operate"]`+"\n"+
					`events = ["push", "workflow_dispatch"]`+"\n"+`workflows = [".github/workflows/deploy.yml"]`+"\n"+`github_hosted_only = true`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "events.#", "2"),
					resource.TestCheckTypeSetElemAttr(res, "workflows.*", ".github/workflows/deploy.yml"),
					resource.TestCheckResourceAttr(res, "github_hosted_only", "true"),
					sameID,
				),
			},
			{Config: cfg("octo-org/renamed", "staging", `"refs/heads/main", "refs/tags/v*"`, `github_environments = ["prod"]`+"\n"+`scopes = ["read", "deploy", "operate"]`+"\n"+`events = ["push"]`+"\n"+`workflows = ["deploy.yml"]`), PlanOnly: true, ExpectError: regexp.MustCompile(`workflows`)},
			{Config: cfg("octo-org/renamed", "staging", `"refs/heads/main", "refs/tags/v*"`, `github_environments = ["prod"]`+"\n"+`scopes = ["read", "deploy", "operate"]`+"\n"+`events = ["pull_request_target"]`), PlanOnly: true, ExpectError: regexp.MustCompile(`events`)},
			{ResourceName: res, ImportState: true, ImportStateVerify: true},
			{ResourceName: res, ImportState: true, ImportStateId: "link-1", ExpectError: regexp.MustCompile(`expected cil_`)},
			// P22 gaps: ci-manage: adding manage is held for an admin's passkey; the provider waits, the person in the
			// console confirms (the fake, on the first poll), and only then is the link changed, in place.
			{
				Config: cfg("octo-org/renamed", "staging", `"refs/heads/main", "refs/tags/v*"`, `github_environments = ["prod"]`+"\n"+`scopes = ["read", "manage"]`),
				Check: resource.ComposeTestCheckFunc(resource.TestCheckTypeSetElemAttr(res, "scopes.*", "manage"), resource.TestCheckResourceAttr(res, "scopes.#", "2"), sameID,
					func(*terraform.State) error {
						if n := f.count("ciManageRequests"); n != 1 {
							t.Errorf("%d manage requests, want 1", n)
						}
						return nil
					}),
			},
			// Dropping it is at once: no request.
			{
				Config: cfg("octo-org/renamed", "staging", `"refs/heads/main", "refs/tags/v*"`, `github_environments = ["prod"]`+"\n"+`scopes = ["read", "deploy", "operate"]`),
				Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "scopes.#", "3"), sameID,
					func(*terraform.State) error {
						if n := f.count("ciManageRequests"); n != 1 {
							t.Errorf("%d manage requests, want 1", n)
						}
						return nil
					}),
			},
			// Without read: refused at plan time.
			{Config: cfg("octo-org/renamed", "staging", `"refs/heads/main"`, `scopes = ["deploy"]`), PlanOnly: true, ExpectError: regexp.MustCompile(`scopes must include read`)},
			// Another environment names another link: replaced, and the plan says so.
			{
				Config:           cfg("octo-org/renamed", "production", `"refs/heads/main"`, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionDestroyBeforeCreate)}},
				Check:            resource.TestCheckResourceAttr(res, "environment", "production"),
			},
			// Removed in the console: planned again.
			{
				PreConfig: func() {
					f.mu.Lock()
					for k := range f.coll("ciLinks") {
						delete(f.coll("ciLinks"), k)
					}
					f.mu.Unlock()
				},
				Config: cfg("octo-org/renamed", "production", `"refs/heads/main"`, ""), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg("octo-org/renamed", "production", `"refs/heads/main"`, "")},
		},
	})
}

// P22 gaps: ghes: a GitHub Enterprise Server link: github_host defaults to github.com, names the link (a change
// replaces it), imports back, and a host with a scheme is refused at plan time.
func TestCiLinkGhesLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ciLinkFake(f)
	cfg := func(host string) string {
		line := ""
		if host != "" {
			line = fmt.Sprintf("github_host = %q", host)
		}
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_ci_link" "app" {
  %s
  repository_id = "74"
  repository    = "octo-org/octo-repo"
  environment   = "production"
  refs          = ["refs/heads/main"]
}
`, line)
	}
	const res = "unrent_ci_link.app"
	sent := func(host, provider string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, l := range f.coll("ciLinks") {
				if l["github_host"] != host || l["provider"] != provider {
					t.Errorf("the link is %v/%v, want %s/%s", l["github_host"], l["provider"], host, provider)
				}
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg(""), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "github_host", "github.com"), sent("github.com", "github"))},
			{Config: cfg("github.com"), PlanOnly: true},
			{
				Config:           cfg("ghe.example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionDestroyBeforeCreate)}},
				Check:            resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "github_host", "ghe.example.com"), sent("ghe.example.com", "ghes")),
			},
			{Config: cfg("ghe.example.com"), PlanOnly: true},
			{ResourceName: res, ImportState: true, ImportStateVerify: true},
			{Config: cfg("https://ghe.example.com"), PlanOnly: true, ExpectError: regexp.MustCompile(`lower-case host name`)},
			{Config: cfg("GHE.example.com"), PlanOnly: true, ExpectError: regexp.MustCompile(`lower-case host name`)},
			{Config: cfg("ghe.example.com"), PlanOnly: true},
		},
	})
}

// P22 gaps: ci-manage: a new link with manage is held; unconfirmed, the apply fails with the page to confirm it on and
// nothing is linked; asked again it waits for the same request, and once a person confirms it the link is made. The
// provider never calls anything that confirms.
func TestCiLinkManageHeldForPasskey(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	st := ciLinkFake(f)
	st.confirm = ""
	cfg := f.providerConfig() + `
resource "unrent_ci_link" "ops" {
  repository_id = "75"
  repository    = "octo-org/ops"
  environment   = "production"
  refs          = ["refs/heads/main"]
  scopes        = ["read", "manage"]
}
`
	const res = "unrent_ci_link.ops"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg, ExpectError: regexp.MustCompile(`(?s)Passkey required.*settings/ci/cmr_`)},
			{
				PreConfig: func() {
					if n := f.count("ciLinks"); n != 0 {
						t.Errorf("an unconfirmed manage grant linked %d repositories", n)
					}
					st.confirm = "confirm"
				},
				Config: cfg,
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^cil_[0-9a-z]{24}$`)),
					resource.TestCheckTypeSetElemAttr(res, "scopes.*", "manage"),
					func(*terraform.State) error {
						if n := f.count("ciManageRequests"); n != 1 {
							t.Errorf("%d manage requests, want the same one waited for again", n)
						}
						return nil
					},
				),
			},
			{Config: cfg, PlanOnly: true},
		},
	})
	for _, c := range orgCalls(f) {
		if l := strings.ToLower(c); strings.Contains(l, "approve") || strings.Contains(l, "confirm") {
			t.Errorf("the provider called %s", c)
		}
	}
}

// P22 gaps: ghes + ci-manage: a GitHub Enterprise Server link asking for manage is held like any other. The request
// names the server (target <host>/<id>@<environment>, github_host in the change the passkey signs), nothing is linked
// until a person confirms it, and the link is then made on that server with manage. A github.com link of the same
// repository id gets a request of its own, never the GHES one.
func TestCiLinkGhesManageHeldThenConfirmed(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	st := ciLinkFake(f)
	st.confirm = ""
	cfg := func(host string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_ci_link" "ops" {
  github_host   = %q
  repository_id = "75"
  repository    = "octo-org/ops"
  environment   = "production"
  refs          = ["refs/heads/main"]
  scopes        = ["read", "deploy", "manage"]
}
`, host)
	}
	const res = "unrent_ci_link.ops"
	linked := func(host, provider string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, l := range f.coll("ciLinks") {
				if l["github_host"] == host && l["provider"] == provider && slices.Contains(l["scopes"].([]string), "manage") {
					return nil
				}
			}
			t.Errorf("no %s link (%s) with manage", host, provider)
			return nil
		}
	}
	requests := func() map[string]map[string]any {
		f.mu.Lock()
		defer f.mu.Unlock()
		out := map[string]map[string]any{}
		for _, q := range f.coll("ciManageRequests") {
			out[q["target"].(string)] = q
		}
		return out
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg("ghe.example.com"), ExpectError: regexp.MustCompile(`(?s)Passkey required.*settings/ci/cmr_`)},
			{
				PreConfig: func() {
					if n := f.count("ciLinks"); n != 0 {
						t.Errorf("an unconfirmed manage grant on GHES linked %d repositories", n)
					}
					q, ok := requests()["ghe.example.com/75@production"]
					if !ok {
						t.Fatalf("no request names the GHES repository: %v", requests())
					}
					if c := q["change"].(map[string]any); c["github_host"] != "ghe.example.com" {
						t.Errorf("the held change does not bind the server: %v", c)
					}
					st.confirm = "confirm"
				},
				Config: cfg("ghe.example.com"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "github_host", "ghe.example.com"),
					linked("ghe.example.com", "ghes"),
					resource.TestCheckTypeSetElemAttr(res, "scopes.*", "manage"),
					func(*terraform.State) error {
						if n := f.count("ciManageRequests"); n != 1 {
							t.Errorf("%d manage requests, want the same one waited for again", n)
						}
						if q := requests()["ghe.example.com/75@production"]; q["state"] != "done" {
							t.Errorf("the GHES request is %v, want done", q["state"])
						}
						return nil
					},
				),
			},
			{Config: cfg("ghe.example.com"), PlanOnly: true},
			{
				// The same repository id on github.com is another repository: a new link, held on a request of its own.
				PreConfig:   func() { st.confirm = "" },
				Config:      cfg("github.com"),
				ExpectError: regexp.MustCompile(`(?s)Passkey required.*settings/ci/cmr_`),
			},
			{
				PreConfig: func() {
					qs := requests()
					if len(qs) != 2 || qs["75@production"] == nil || qs["75@production"]["state"] != "pending" {
						t.Errorf("want a pending github.com request beside the done GHES one, got %v", qs)
					}
					st.confirm = "confirm"
				},
				Config: cfg("github.com"),
				Check:  resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "github_host", "github.com"), linked("github.com", "github")),
			},
		},
	})
	for _, c := range orgCalls(f) {
		if l := strings.ToLower(c); strings.Contains(l, "approve") || strings.Contains(l, "confirm") {
			t.Errorf("the provider called %s", c)
		}
	}
}

// twoPersonPolicyFake: the rule as the control plane keeps it; each change that a server's policy differs from is a
// policy.approvals.set job held for approval, after which the server is in step.
func twoPersonPolicyFake(f *fakeAPI, servers []string) {
	orgFakeJobs(f)
	f.set("twoPerson", "org", map[string]any{"on": false})
	inStep := map[string]bool{}
	for _, s := range servers {
		inStep[s] = true
	}
	view := func(f *fakeAPI) map[string]any {
		srv := []map[string]any{}
		for _, s := range servers {
			srv = append(srv, map[string]any{"agent_id": s, "name": nil, "connected": true, "in_step": inStep[s], "pending": []any{}})
		}
		return map[string]any{"two_person": f.coll("twoPerson")["org"]["on"], "servers": srv}
	}
	f.handle("getTwoPersonPolicy", func(f *fakeAPI, r req) (int, any) { return 200, view(f) })
	f.handle("setTwoPersonPolicy", func(f *fakeAPI, r req) (int, any) {
		if f.coll("twoPerson")["org"]["on"] == r.Body["two_person"] {
			return 200, view(f)
		}
		f.coll("twoPerson")["org"]["on"] = r.Body["two_person"]
		for _, s := range servers {
			inStep[s] = false
		}
		return orgStartJob(f, "policy.approvals.set", "policy/two-person", true, func() {
			for _, s := range servers {
				inStep[s] = true
			}
		})
	})
}

func TestTwoPersonPolicyLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	twoPersonPolicyFake(f, []string{"agt_0123456789abcdef"})
	cfg := func(on bool) string {
		return f.providerConfig() + fmt.Sprintf("resource \"unrent_policy\" \"org\" {\n  two_person = %t\n}\n", on)
	}
	const res = "unrent_policy.org"
	jobs := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.coll("orgJobs"))
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			// Destroying leaves the rule as it was set (a security control is not turned off by a destroy).
			if f.coll("twoPerson")["org"]["on"] != false {
				t.Errorf("the rule is %v after the last step turned it off", f.coll("twoPerson")["org"]["on"])
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(true),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "two_person", "true"),
					resource.TestCheckResourceAttr(res, "id", fakeOrg+"/policy"),
					resource.TestCheckResourceAttr(res, "servers_behind.#", "0"),
					// The held policy job was waited for, not approved by the provider (the fake approves it on its second poll).
					func(*terraform.State) error {
						if jobs() != 1 {
							t.Errorf("want one policy.approvals.set, got %d", jobs())
						}
						return nil
					},
				),
			},
			{Config: cfg(true), PlanOnly: true},
			// Turned off in the console: the plan puts it back.
			{
				PreConfig: func() { f.mu.Lock(); f.coll("twoPerson")["org"]["on"] = false; f.mu.Unlock() },
				Config:    cfg(true), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: cfg(true), Check: resource.TestCheckResourceAttr(res, "two_person", "true")},
			{ResourceName: res, ImportState: true, ImportStateId: "policy", ImportStateVerify: true},
			{
				Config:           cfg(false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check:            resource.TestCheckResourceAttr(res, "two_person", "false"),
			},
		},
	})
}

func TestTwoPersonPolicyNotApproved(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	twoPersonPolicyFake(f, []string{"agt_0123456789abcdef"})
	// Never approved: the provider gives up with the approval page; it never approves anything itself.
	f.handle("getJob", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"job_id": r.P["job"], "kind": "policy.approvals.set", "state": "pending_approval", "finished": false}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: f.providerConfig() + "resource \"unrent_policy\" \"org\" {\n  two_person = true\n}\n", ExpectError: regexp.MustCompile(`(?s)policy.approvals.set.*approve`)},
		},
	})
	for _, c := range f.calls {
		if strings.Contains(c, "approve") {
			t.Errorf("the provider called %s", c)
		}
	}
}

// byokFake: the byok Org DO module's view. trusted says whether the signer trusts the control plane's request key
// (the test's proof then succeeds); a switch or leaving is a policy job per server held for approval.
func byokFake(f *fakeAPI, trusted *bool) {
	orgFakeJobs(f)
	const agent = "agt_0123456789abcdef"
	st := map[string]any{"active": nil, "signer": nil, "server_key": nil}
	keys := map[string]map[string]any{}
	order := []string{}
	view := func() map[string]any {
		ks := []map[string]any{}
		for _, id := range order {
			ks = append(ks, keys[id])
		}
		srv := []map[string]any{{"agent_id": agent, "name": nil, "connected": true, "capable": true, "trusts": map[bool]string{true: "organisation", false: "unrent"}[st["server_key"] != nil], "key_id": st["server_key"], "in_step": st["server_key"] == st["active"], "pending": []any{}}}
		mode := "unrent"
		if st["active"] != nil {
			mode = "organisation"
		}
		return map[string]any{"enabled": true, "mode": mode, "active": st["active"], "signer": st["signer"], "keys": ks, "servers": srv}
	}
	f.handle("getByok", func(f *fakeAPI, r req) (int, any) { return 200, view() })
	f.handle("setByokSigner", func(f *fakeAPI, r req) (int, any) {
		st["signer"] = map[string]any{"url": r.Body["url"], "client_key": "CLIENTKEY" + strings.Repeat("c", 34), "client_fingerprint": "0011223344556677", "status": "untested", "last_ok_at": nil, "last_error": nil, "error_since": nil, "signed": 0, "refused": 0}
		return 200, view()
	})
	f.handle("addByokKey", func(f *fakeAPI, r req) (int, any) {
		id := r.Body["key_id"].(string)
		if k, ok := keys[id]; ok {
			if k["public_key"] != r.Body["public_key"] {
				return 409, map[string]any{"error": "key_id_taken"}
			}
			return 200, view()
		}
		keys[id] = map[string]any{"key_id": id, "public_key": r.Body["public_key"], "fingerprint": "fp-" + id, "status": "registered", "proved": false, "added_at": 1, "activated_at": nil, "retired_at": nil}
		order = append(order, id)
		return 200, view()
	})
	f.handle("testByokSigner", func(f *fakeAPI, r req) (int, any) {
		res := []map[string]any{}
		for _, id := range order {
			k := keys[id]
			if k["status"] != "registered" && k["status"] != "active" {
				continue
			}
			if *trusted {
				k["proved"] = true
				res = append(res, map[string]any{"key_id": id, "ok": true})
			} else {
				res = append(res, map[string]any{"key_id": id, "ok": false, "error": "signer_invalid", "detail": "not signed by a control-plane key this signer trusts"})
			}
		}
		if *trusted {
			st["signer"].(map[string]any)["status"] = "ok"
		}
		v := view()
		v["results"] = res
		return 200, v
	})
	f.handle("activateByokKey", func(f *fakeAPI, r req) (int, any) {
		id := r.P["byokkey"]
		k, ok := keys[id]
		if !ok || k["status"] == "retired" || k["status"] == "lost" {
			return notFound()
		}
		if k["proved"] != true {
			return 409, map[string]any{"error": "not_tested"}
		}
		if st["active"] != nil && st["active"] != id {
			keys[st["active"].(string)]["status"] = "retired"
		}
		k["status"] = "active"
		st["active"] = id
		if st["server_key"] == id {
			return 200, view()
		}
		return orgStartJob(f, "policy.jobkey.set", "byok/"+id, true, func() { st["server_key"] = id })
	})
	f.handle("leaveByok", func(f *fakeAPI, r req) (int, any) {
		if st["active"] == nil {
			return 409, map[string]any{"error": "not_byok"}
		}
		keys[st["active"].(string)]["status"] = "retired"
		st["active"] = nil
		return orgStartJob(f, "policy.jobkey.clear", "byok", true, func() { st["server_key"] = nil })
	})
}

func TestByokSignerLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	trusted := false
	byokFake(f, &trusted)
	bodies := orgRecordBodies(f)
	pub1, pub2 := strings.Repeat("A", 43), strings.Repeat("B", 43)
	cfg := func(key, pub string, active bool) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_byok_signer" "org" {
  url        = "https://signer.example.com"
  key_id     = %q
  public_key = %q
  active     = %t
}
`, key, pub, active)
	}
	const res = "unrent_byok_signer.org"
	// Only public halves travel: no request body or state value looks like a private key.
	noPrivate := func(st *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if strings.Contains(b, "PRIVATE KEY") || strings.Contains(b, "private") {
				t.Errorf("a request carried something private: %s", b)
			}
		}
		for _, r := range st.RootModule().Resources {
			for k, v := range r.Primary.Attributes {
				if strings.Contains(v, "PRIVATE KEY") || strings.Contains(k, "private") {
					t.Errorf("state %s.%s", r.Type, k)
				}
			}
		}
		return nil
	}
	jobs := func(kind string) int {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := 0
		for _, j := range f.coll("orgJobs") {
			if j["kind"] == kind {
				n++
			}
		}
		return n
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if jobs("policy.jobkey.clear") != 2 { // one left in the console (step 9), one by the destroy
				t.Errorf("destroying the active signer should leave BYOK (want 2 clear jobs in all), got %d", jobs("policy.jobkey.clear"))
			}
			return nil
		},
		Steps: []resource.TestStep{
			// The signer does not trust this control plane yet: the error names the key to put in control_plane_keys.
			{Config: cfg("acme-1", pub1, true), ExpectError: regexp.MustCompile(`(?s)did not prove it holds acme-1.*CLIENTKEY`)},
			// Registered only: client_key to configure the signer with.
			{
				Config: cfg("acme-1", pub1, false),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", fakeOrg+"/byok"),
					resource.TestCheckResourceAttr(res, "active", "false"),
					resource.TestCheckResourceAttr(res, "key_status", "registered"),
					resource.TestMatchResourceAttr(res, "client_key", regexp.MustCompile(`^CLIENTKEY`)),
					noPrivate,
				),
			},
			{Config: cfg("acme-1", pub1, false), PlanOnly: true},
			// The signer trusts it now: activate, held for approval, waited for.
			{
				PreConfig: func() { trusted = true },
				Config:    cfg("acme-1", pub1, true),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "active", "true"),
					resource.TestCheckResourceAttr(res, "key_status", "active"),
					resource.TestCheckResourceAttr(res, "signer_status", "ok"),
					resource.TestCheckResourceAttr(res, "servers_behind.#", "0"),
					func(*terraform.State) error {
						if jobs("policy.jobkey.set") != 1 {
							t.Errorf("want one policy.jobkey.set, got %d", jobs("policy.jobkey.set"))
						}
						return nil
					},
					noPrivate,
				),
			},
			{Config: cfg("acme-1", pub1, true), PlanOnly: true},
			{ResourceName: res, ImportState: true, ImportStateId: "byok", ImportStateVerify: true},
			{ResourceName: res, ImportState: true, ImportStateId: "acme-1", ExpectError: regexp.MustCompile(`expected byok`)},
			// Rotation: a new key, in place; the old one is retired.
			{
				Config:           cfg("acme-2", pub2, true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", fakeOrg+"/byok"),
					resource.TestCheckResourceAttr(res, "key_id", "acme-2"),
					resource.TestCheckResourceAttr(res, "key_status", "active"),
					func(*terraform.State) error {
						if jobs("policy.jobkey.set") != 2 {
							t.Errorf("want a second policy.jobkey.set for the rotation, got %d", jobs("policy.jobkey.set"))
						}
						return nil
					},
				),
			},
			// Left in the console: the plan switches back.
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					st, _ := f.handlers["leaveByok"](f, req{})
					if st != 202 {
						t.Errorf("leave: %d", st)
					}
				},
				Config: cfg("acme-2", pub2, true), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			// A retired key cannot come back: the error says to make a new one.
			{Config: cfg("acme-2", pub2, true), ExpectError: regexp.MustCompile(`(?s)retired or lost.*unrent-signer\s+keygen`)},
			// A private key in public_key is refused at plan time.
			{Config: cfg("acme-3", "-----BEGIN PRIVATE KEY-----", true), PlanOnly: true, ExpectError: regexp.MustCompile(`43-character base64url`)},
			{Config: cfg("acme-3", strings.Repeat("C", 43), true), Check: resource.TestCheckResourceAttr(res, "key_status", "active")},
		},
	})
}
