package provider

// P22 C: secrets (docs/terraform-v2.md §3.C): variables of kind ref — references to a secret in one of the
// organisation's secret managers (unrent_secret_source) — in unrent_service_variables and unrent_variables. A
// reference is not secret: the API stores and shows it as is, and each server fetches the value at start.

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// secretRefRe is the shape of a reference; the API checks each provider's path rules, and that the source exists and
// serves every environment the value reaches (apps/control/src/secret-refs.ts parseRef, refProblem).
var secretRefRe = regexp.MustCompile(`^ref\+[a-z][a-z0-9]{1,15}(-[a-z0-9]{1,20})?://[^\s#]+(#\S+)?$`)

// secretRefsAttribute is the `references` attribute of unrent_service_variables and unrent_variables.
func secretRefsAttribute(names validator.Map) schema.MapAttribute {
	return schema.MapAttribute{
		Optional: true, ElementType: types.StringType,
		MarkdownDescription: "References to secrets in the organisation's secret managers (`unrent_secret_source`), by name: `ref+<source>://<path>[#<key>]` (a path may hold `{env}`, the service's environment). Not secret: stored and shown as is; each server fetches the value at start and it never reaches Unrent's control plane. The source must exist and serve every environment the variable reaches (refer to the source's `name` so it is created first and removed last).",
		Validators: []validator.Map{names, mapvalidator.ValueStringsAre(
			stringvalidator.LengthAtMost(1024),
			stringvalidator.RegexMatches(secretRefRe, "a reference such as ref+vault://secret/app#password"),
		)},
	}
}

type secretRefsConfig interface {
	GetAttribute(context.Context, path.Path, interface{}) diag.Diagnostics
}

// secretRefsOverlap reports a name set in more than one of variables, references and secrets_wo: a variable has one
// kind, so the API would keep whichever was written last.
func secretRefsOverlap(ctx context.Context, cfg secretRefsConfig, diags *diag.Diagnostics) {
	seen := map[string]string{}
	for _, a := range []string{"variables", "references", "secrets_wo"} {
		var v types.Map
		if cfg.GetAttribute(ctx, path.Root(a), &v).HasError() || !known(v) {
			continue
		}
		for k := range v.Elements() {
			if other, ok := seen[k]; ok {
				diags.AddAttributeError(path.Root(a), "A variable set twice", k+" is in both "+other+" and "+a+": a variable has one kind")
			}
			seen[k] = a
		}
	}
}

// secretRefsChanged are the references to send: new ones and changed values.
func secretRefsChanged(plan, before map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range plan {
		if old, ok := before[k]; !ok || old != v {
			out[k] = v
		}
	}
	return out
}
