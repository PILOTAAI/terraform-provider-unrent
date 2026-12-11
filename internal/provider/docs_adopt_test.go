package provider

// P22 F (docs/terraform-v2.md §3.F, "Docs"): every resource page says who owns each field and what needs approval,
// generated from the schemas; the fields an unrent.toml can set are listed for exactly the resources that can be
// overridden; and the guides are published.

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func adoptSchemas(t *testing.T) map[string]*tfprotov6.Schema {
	t.Helper()
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return resp.ResourceSchemas
}

func TestAdoptOwnershipIsComplete(t *testing.T) {
	schemas := adoptSchemas(t)
	var withOverride []string
	for n, s := range schemas {
		attrs := map[string]bool{}
		for _, a := range s.Block.Attributes {
			attrs[a.Name] = true
		}
		if attrs["override_file"] {
			withOverride = append(withOverride, n)
		}
		for _, f := range adoptFileOwned[n] {
			if !attrs[f] {
				t.Errorf("adoptFileOwned[%s] names %s, which the resource does not have", n, f)
			}
		}
	}
	var listed []string
	for n := range adoptFileOwned {
		listed = append(listed, n)
	}
	sort.Strings(withOverride)
	sort.Strings(listed)
	if strings.Join(withOverride, ",") != strings.Join(listed, ",") {
		t.Errorf("resources with override_file %v, but adoptFileOwned lists %v: say which fields an unrent.toml can set", withOverride, listed)
	}
	for n := range adoptApprovalExtra {
		if _, ok := schemas[n]; !ok {
			t.Errorf("adoptApprovalExtra names %s, which is not a resource", n)
		}
	}
}

func TestAdoptEveryResourcePageSaysWhoOwnsWhatAndWhatNeedsApproval(t *testing.T) {
	ex, err := Examples("../..")
	if err != nil {
		t.Fatal(err)
	}
	docs, err := RegistryDocs(ex)
	if err != nil {
		t.Fatal(err)
	}
	schemas := adoptSchemas(t)
	for n, s := range schemas {
		page := docs["docs/resources/"+strings.TrimPrefix(n, "unrent_")+".md"]
		if !strings.Contains(page, "## Who owns each field") || !strings.Contains(page, "### What needs approval") {
			t.Errorf("%s: no ownership or approval section", n)
			continue
		}
		for _, a := range s.Block.Attributes {
			if !strings.Contains(page, "| `"+a.Name+"` | ") {
				t.Errorf("%s: %s has no owner row", n, a.Name)
			}
		}
		// A resource whose description says it waits for a passkey must list it under approvals.
		if adoptApprovalRe.MatchString(s.Block.Description) && strings.Contains(page, "Nothing this resource does is documented as waiting") {
			t.Errorf("%s: its description mentions an approval, but the page says none", n)
		}
	}
	svc := docs["docs/resources/service.md"]
	for _, want := range []string{"| `port` | Terraform, unless the service's `unrent.toml` sets it", "| `repository_access_token_wo` | Terraform (write-only", "| `state` | Unrent (read-only", "Destroying it is a destructive job"} {
		if !strings.Contains(svc, want) {
			t.Errorf("service.md lacks %q", want)
		}
	}
	if strings.Contains(docs["docs/resources/domain.md"], "unrent.toml`.**") {
		t.Error("domain.md: an unrent.toml does not own a domain's fields")
	}
	for _, g := range []string{"docs/guides/getting-started.md", "docs/guides/github-actions.md", "docs/guides/ownership.md"} {
		if !strings.HasPrefix(docs[g], "---\npage_title: ") || !strings.Contains(docs[g], "subcategory: \"Guides\"") {
			t.Errorf("%s is missing or has no registry front matter", g)
		}
	}
	if !strings.Contains(docs["docs/guides/github-actions.md"], "id-token: write") || strings.Contains(docs["docs/guides/github-actions.md"], "UNRENT_TOKEN") {
		t.Error("the GitHub Actions guide must use OIDC and no stored token")
	}
	if !strings.Contains(docs["docs/guides/ownership.md"], "[`unrent_service`](../resources/service.md) | `port`") {
		t.Error("ownership.md does not list the service's file-owned fields")
	}
}

// The GitHub Actions guide shows a real unrent_ci_link (every argument is in its schema, none is computed-only) and
// claims no more than the API does: granting the manage scope waits for an org admin's own passkey in the console
// (P22 gaps: ci-manage), the provider waits and never confirms, and a pull_request run cannot exchange a token.
func TestGitHubActionsGuideMatchesTheCILink(t *testing.T) {
	b, err := adoptGuidesFS.ReadFile("adopt_guides/github-actions.md")
	if err != nil {
		t.Fatal(err)
	}
	guide := string(b)
	settable := map[string]bool{}
	for _, a := range adoptSchemas(t)["unrent_ci_link"].Block.Attributes {
		if a.Required || a.Optional {
			settable[a.Name] = true
		}
	}
	blocks := regexp.MustCompile("(?s)resource \"unrent_ci_link\" \"\\w+\" \\{\n(.*?)\n\\}").FindAllStringSubmatch(guide, -1)
	if len(blocks) == 0 {
		t.Fatal("the guide has no unrent_ci_link resource")
	}
	for _, blk := range blocks {
		args := map[string]bool{}
		for _, m := range regexp.MustCompile(`(?m)^\s*(\w+)\s*=`).FindAllStringSubmatch(blk[1], -1) {
			if !settable[m[1]] {
				t.Errorf("unrent_ci_link has no argument %q", m[1])
			}
			args[m[1]] = true
		}
		for _, req := range []string{"repository_id", "repository", "environment", "refs"} {
			if !args[req] {
				t.Errorf("an unrent_ci_link in the guide lacks %s", req)
			}
		}
	}
	for _, want := range []string{"`202 passkey_required`", "**their own** passkey", "it never confirms", "Dropping `manage` is at once", "refs/pull/<n>/merge", "no\npull request can plan or apply"} {
		if !strings.Contains(guide, want) {
			t.Errorf("the guide does not say %q", want)
		}
	}
	// P22 gaps: ghes: the guide shows a GitHub Enterprise Server link and says how its keys are fetched.
	ghes := false
	for _, blk := range blocks {
		ghes = ghes || regexp.MustCompile(`(?m)^\s*github_host\s*=\s*"ghe\.`).MatchString(blk[1])
	}
	if !ghes {
		t.Error("the guide shows no unrent_ci_link with github_host (GitHub Enterprise Server)")
	}
	for _, want := range []string{"https://ghe.example.com/_services/token", "only when the host resolves to public addresses", "Repository ids are per\nserver", "`manage` on a GHES link waits for an admin's passkey"} {
		if !strings.Contains(guide, want) {
			t.Errorf("the guide does not say %q", want)
		}
	}
	// Both gaps are closed: neither the old manage wording (P22 gaps: ci-manage) nor the old GHES one (P22 gaps: ghes).
	for _, claim := range []string{"without a passkey step", "is not done yet", "never creates a link with\n`manage`", "can never be added back", "Terraform needs `read`, `deploy` and `manage`", "with the `unrent_ci_link` resource from a configuration\nyou run with a personal token (its page says what waits for a passkey)", "GitHub Enterprise Server are not offered yet", "GitHub Enterprise Server links are not offered yet"} {
		if strings.Contains(guide, claim) {
			t.Errorf("the guide still claims %q", claim)
		}
	}
}
