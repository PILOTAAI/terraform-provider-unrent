package provider

// P22 F (docs/terraform-v2.md §3.F, "Docs"): who owns each field of a resource (Terraform, an unrent.toml, or Unrent
// itself), and what needs a person's approval, generated from the schemas into every resource page and into one
// overview guide, so it cannot drift from the code (TestRegistryDocsAreCurrent). The getting-started and GitHub
// Actions guides are written by hand (adopt_guides/*.md) and published next to them as registry guides.

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

//go:embed adopt_guides/*.md
var adoptGuidesFS embed.FS

// adoptFileOwned: the attributes an unrent.toml in the service's repository can set (docs/config-file.md §3; checked at
// plan time by config_file.go). Exactly the resources with an override_file attribute (TestAdoptOwnershipIsComplete).
var adoptFileOwned = map[string][]string{
	"unrent_service":           {"port", "memory_mb", "health_check_path", "replicas", "builder", "isolation", "watch_paths", "repository"},
	"unrent_service_variables": {"variables", "references", "secrets_wo"},
	"unrent_variables":         {"variables", "references", "secrets_wo"},
	// docs/config-file.md §8: an environment's [environments.<env>.service_rules] and a service's outbound servers.
	"unrent_service_egress": {"ipv4", "ipv6", "on_missing"},
	"unrent_service_rules":  {"mode", "intra_service"}, // and its rule blocks: the file sets the whole policy
}

// adoptApprovalExtra: approvals that come from where a resource is used rather than from the resource itself.
var adoptApprovalExtra = map[string]string{
	"unrent_service":           "A deployment or a config apply in an environment with an approval floor (`unrent_environment.approvals`) waits for that many approver passkeys.",
	"unrent_service_variables": "With `apply`, the new config version is applied under the environment's approval floor (`unrent_environment.approvals`).",
	"unrent_database_link":     "With `apply`, the new config version is applied under the environment's approval floor (`unrent_environment.approvals`).",
	"unrent_variables":         "Each service the layer reaches gets a new config version, applied under its environment's approval floor.",
}

var adoptApprovalRe = regexp.MustCompile(`(?i)passkey|approver|approval|policy job`)

// adoptSentences splits a description into sentences (". " boundaries, markdown kept).
func adoptSentences(s string) []string {
	var out []string
	for _, p := range strings.SplitAfter(strings.ReplaceAll(s, "\n", " "), ". ") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// adoptApprovals is what needs a person's approval on this resource: every sentence of its description, or of an
// attribute's, that says so, plus adoptApprovalExtra.
func adoptApprovals(name string, blk *tfprotov6.SchemaBlock) []string {
	var out []string
	for _, s := range adoptSentences(blk.Description) {
		if adoptApprovalRe.MatchString(s) {
			out = append(out, s)
		}
	}
	attrs := append([]*tfprotov6.SchemaAttribute(nil), blk.Attributes...)
	sort.Slice(attrs, func(i, j int) bool { return attrs[i].Name < attrs[j].Name })
	for _, a := range attrs {
		for _, s := range adoptSentences(a.Description) {
			if adoptApprovalRe.MatchString(s) {
				out = append(out, fmt.Sprintf("`%s`: %s", a.Name, s))
			}
		}
	}
	for _, nb := range blk.BlockTypes {
		for _, s := range adoptSentences(nb.Block.Description) {
			if adoptApprovalRe.MatchString(s) {
				out = append(out, fmt.Sprintf("`%s`: %s", nb.TypeName, s))
			}
		}
	}
	if x, ok := adoptApprovalExtra[name]; ok {
		out = append(out, x)
	}
	return out
}

// adoptOwner names who owns one attribute.
func adoptOwner(name string, a *tfprotov6.SchemaAttribute) string {
	file := false
	for _, f := range adoptFileOwned[name] {
		if f == a.Name {
			file = true
		}
	}
	switch {
	case a.Name == "override_file":
		return "Terraform (sends the audited override of fields an `unrent.toml` sets)"
	case !a.Required && !a.Optional:
		return "Unrent (read-only: set by the platform, shown in the console)"
	case file:
		return "Terraform, unless the service's `unrent.toml` sets it (then the file, see below)"
	case a.WriteOnly:
		return "Terraform (write-only: sealed on your machine, never in the plan or the state)"
	case a.Optional && a.Computed:
		return "Terraform when set; left as it is (the console's or the default) when not"
	default:
		return "Terraform"
	}
}

// adoptOwnershipSection is the "Who owns each field" and "What needs approval" part of a resource page.
func adoptOwnershipSection(name string, blk *tfprotov6.SchemaBlock) string {
	var b strings.Builder
	b.WriteString("## Who owns each field\n\n| Field | Owner |\n|---|---|\n")
	attrs := append([]*tfprotov6.SchemaAttribute(nil), blk.Attributes...)
	sort.Slice(attrs, func(i, j int) bool { return attrs[i].Name < attrs[j].Name })
	for _, a := range attrs {
		fmt.Fprintf(&b, "| `%s` | %s |\n", a.Name, adoptOwner(name, a))
	}
	bt := append([]*tfprotov6.SchemaNestedBlock(nil), blk.BlockTypes...)
	sort.Slice(bt, func(i, j int) bool { return bt[i].TypeName < bt[j].TypeName })
	for _, nb := range bt {
		fmt.Fprintf(&b, "| `%s` (block) | Terraform |\n", nb.TypeName)
	}
	if len(adoptFileOwned[name]) > 0 {
		b.WriteString("\n**`unrent.toml`.** When the service's repository has an `unrent.toml` that sets one of these fields, the file wins: a change is refused at plan time, naming the file; `override_file = true` changes it anyway (audited, and shown as drift until the file applies again).\n")
	}
	if name == "unrent_database_volume_growth" {
		b.WriteString("\nGrowth outside Terraform appears on refresh. If the reported size is larger than the configured size, update `disk_gb` to the reported value or a larger one. The plan refuses to shrink the volume.\n\n")
	} else if name == "unrent_database_zonal_growth_request" {
		b.WriteString("\nA saved review is immutable. Use a new idempotency key for a new request. Keep the original key when retrying or importing a review. Removing the resource keeps the review and disk. An unsigned review expires on its own.\n\n")
	} else {
		b.WriteString("\nA change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.\n\n")
	}
	b.WriteString("### What needs approval\n\n")
	if name == "unrent_database_zonal_growth_request" {
		b.WriteString("Use an administrator's Unrent token with `read` and `operate` scopes. Apply saves the review and returns `approve_url`. Open that URL, review the exact disk, and sign with a passkey. Refresh to read progress. Wait for `applied` before expanding the guest volume. A scoped GitHub Actions token can read a saved state through the data source.\n\n")
		return b.String()
	}
	if ap := adoptApprovals(name, blk); len(ap) > 0 {
		for _, s := range ap {
			b.WriteString("- " + s + "\n")
		}
		b.WriteString("\nThe provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.\n\n")
	} else {
		b.WriteString("Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.\n\n")
	}
	return b.String()
}

// adoptGuideDocs: the hand-written guides plus the generated ownership overview, as docs/guides/*.md.
func adoptGuideDocs(resources map[string]*tfprotov6.Schema) (map[string]string, error) {
	out := map[string]string{}
	err := fs.WalkDir(adoptGuidesFS, "adopt_guides", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := adoptGuidesFS.ReadFile(p)
		if err != nil {
			return err
		}
		out["docs/guides/"+strings.TrimPrefix(p, "adopt_guides/")] = string(b)
		return nil
	})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(resources))
	for n := range resources {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("---\npage_title: \"Who owns what, and what needs approval\"\nsubcategory: \"Guides\"\ndescription: |-\n  For every resource: the fields an unrent.toml can set, and what waits for a person's passkey.\n---\n\n# Who owns what, and what needs approval\n\n")
	b.WriteString("Terraform owns every field it sets. Three things are not Terraform's: fields an `unrent.toml` in a service's repository sets (the file wins; the provider refuses a change to them at plan time unless `override_file = true`), read-only fields Unrent sets, and every passkey approval, which a person gives in the console. Each resource's page has the field-by-field table. Generated from the provider's schemas.\n\n")
	b.WriteString("| Resource | Fields an `unrent.toml` can set | Needs approval |\n|---|---|---|\n")
	for _, n := range names {
		file := "—"
		if f := adoptFileOwned[n]; len(f) > 0 {
			file = "`" + strings.Join(f, "`, `") + "`"
		}
		ap := "none documented"
		if len(adoptApprovals(n, resources[n].Block)) > 0 {
			ap = "yes (see the page)"
		}
		fmt.Fprintf(&b, "| [`%s`](../resources/%s.md) | %s | %s |\n", n, strings.TrimPrefix(n, "unrent_"), file, ap)
	}
	b.WriteString("\nWhat stays outside Terraform on purpose: sign-up, the organisation and the first passkey; the first API token or CI link; every passkey approval; billing; support access grants; OAuth app installs (GitHub App, GitLab, Bitbucket).\n")
	out["docs/guides/ownership.md"] = b.String()
	return out, nil
}
