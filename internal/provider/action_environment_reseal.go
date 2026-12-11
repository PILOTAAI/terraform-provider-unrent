package provider

// P22 F: action "unrent_environment_reseal" (action_common.go). CLI: unrent reseal <env> [--from …] [--name …].

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type environmentResealAction struct{ actionBase }

type environmentResealModel struct {
	Environment types.String `tfsdk:"environment"`
	From        types.String `tfsdk:"from"`
	Names       types.List   `tfsdk:"names"`
}

var environmentResealNameRe = regexp.MustCompile(`^(?:[a-z][a-z0-9-]{1,40}|@env)/[A-Z_][A-Z0-9_]{0,127}$`)

func newEnvironmentResealAction() action.Action { return &environmentResealAction{} }

func (a *environmentResealAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment_reseal"
}

func (a *environmentResealAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Re-seals a cloned environment's secrets from its source environment's key to its own, on a server that holds both (Terraform 1.14 or later). The job is always held for approval (`policy.envkey.reseal`: one approver, two from a production-tier source); the provider prints the page, waits for the passkeys and never approves. No secret value passes through Terraform. OpenTofu and scripts: `unrent reseal <env>`.",
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}, MarkdownDescription: "The clone whose secrets are missing."},
			"from":        schema.StringAttribute{Optional: true, Validators: []validator.String{envValidator()}, MarkdownDescription: "The source environment (default: the one the clone was made from)."},
			"names": schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Only these secrets, as `<service>/<NAME>` or `@env/<NAME>` (default: every missing one).",
				Validators: []validator.List{listvalidator.SizeAtMost(100), listvalidator.ValueStringsAre(stringvalidator.RegexMatches(environmentResealNameRe, "<service>/<NAME> or @env/<NAME>"))}},
		},
	}
}

func (a *environmentResealAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var m environmentResealModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{}
	if f := str(m.From); f != "" {
		body["from"] = f
	}
	if !m.Names.IsNull() && !m.Names.IsUnknown() {
		var names []string
		resp.Diagnostics.Append(m.Names.ElementsAs(ctx, &names, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		body["names"] = names
	}
	actionInvoke(ctx, a.c, client.OpReseal, client.Params{"env": m.Environment.ValueString()}, body, "Re-sealing "+m.Environment.ValueString()+"'s secrets", resp)
}
