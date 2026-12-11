package provider

// P22 F: export. Registry pages for the provider's functions (docs/functions/), list resources
// (docs/list-resources/) and actions (docs/actions/), in the layout the registries read, from the same schemas.
// Examples: examples/functions/<name>/function.tf, examples/list-resources/<type>/list-resource.tfquery.hcl and
// examples/actions/<type>/action.tf (Terraform 1.14+ syntax, so scripts/terraform-examples.sh does not give the
// actions to tofu).

import (
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func exportRegistryDocs(resp *tfprotov6.GetProviderSchemaResponse, examples map[string]string, out map[string]string) {
	example := func(b *strings.Builder, p string) {
		if ex, ok := examples[p]; ok {
			b.WriteString("## Example Usage\n\n```terraform\n" + strings.TrimSpace(ex) + "\n```\n\n")
		}
	}
	names := make([]string, 0, len(resp.Functions))
	for n := range resp.Functions {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fn := resp.Functions[n]
		var b strings.Builder
		fmt.Fprintf(&b, "---\npage_title: \"%s function - unrent\"\nsubcategory: \"\"\ndescription: |-\n  %s\n---\n\n# function: %s\n\n%s\n\n", n, fn.Summary, n, fn.Description)
		example(&b, "examples/functions/"+n+"/function.tf")
		var sig []string
		for _, p := range fn.Parameters {
			sig = append(sig, p.Name+" "+typeName(p.Type.String()))
		}
		fmt.Fprintf(&b, "## Signature\n\n```text\n%s(%s) %s\n```\n\n## Arguments\n\n", n, strings.Join(sig, ", "), typeName(fn.Return.Type.String()))
		for i, p := range fn.Parameters {
			fmt.Fprintf(&b, "%d. `%s` (%s) %s\n", i+1, p.Name, typeName(p.Type.String()), strings.TrimSpace(p.Description))
		}
		out["docs/functions/"+n+".md"] = b.String()
	}
	for kind, set := range map[string]map[string]*tfprotov6.Schema{"list-resources": resp.ListResourceSchemas, "actions": actionBlocks(resp.ActionSchemas)} {
		names := make([]string, 0, len(set))
		for n := range set {
			names = append(names, n)
		}
		sort.Strings(names)
		label, file := "List Resource", "list-resource.tfquery.hcl"
		if kind == "actions" {
			label, file = "Action", "action.tf"
		}
		for _, n := range names {
			var b strings.Builder
			fmt.Fprintf(&b, "---\npage_title: \"%s %s - unrent\"\nsubcategory: \"\"\ndescription: |-\n  %s\n---\n\n# %s (%s)\n\n%s\n\n", n, label, firstSentence(set[n].Block.Description), n, label, set[n].Block.Description)
			example(&b, fmt.Sprintf("examples/%s/%s/%s", kind, n, file))
			b.WriteString("## Schema\n\n")
			writeBlock(&b, set[n].Block, "")
			out[fmt.Sprintf("docs/%s/%s.md", kind, strings.TrimPrefix(n, "unrent_"))] = b.String()
		}
	}
}

func actionBlocks(in map[string]*tfprotov6.ActionSchema) map[string]*tfprotov6.Schema {
	out := map[string]*tfprotov6.Schema{}
	for n, s := range in {
		out[n] = s.Schema
	}
	return out
}
