package provider

// P22 F: action "unrent_service_rollback" (action_common.go). CLI: unrent rollback <env>/<service> [--digest …].

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type serviceRollbackAction struct{ actionBase }

type serviceRollbackModel struct {
	Environment types.String `tfsdk:"environment"`
	Service     types.String `tfsdk:"service"`
	Digest      types.String `tfsdk:"digest"`
}

var serviceRollbackDigestRe = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func newServiceRollbackAction() action.Action { return &serviceRollbackAction{} }

func (a *serviceRollbackAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_rollback"
}

func (a *serviceRollbackAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Rolls a service back to its previous release, or to one by digest (no rebuild), and waits for the deployment (Terraform 1.14 or later). Held for approval where the environment requires it; the provider waits for the passkey and never approves. If `unrent_service.image` is managed by Terraform, change it too, or the next apply deploys it again. OpenTofu and scripts: `unrent rollback <env>/<service>`.",
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
			"service":     schema.StringAttribute{Required: true, Validators: []validator.String{nameValidator()}},
			"digest": schema.StringAttribute{Optional: true, MarkdownDescription: "The release to roll back to (`sha256:…`, see the `unrent_releases` data source); default the previous one.",
				Validators: []validator.String{stringvalidator.RegexMatches(serviceRollbackDigestRe, "an image digest (sha256:…)")}},
		},
	}
}

func (a *serviceRollbackAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var m serviceRollbackModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{}
	if d := str(m.Digest); d != "" {
		body["digest"] = d
	}
	actionInvoke(ctx, a.c, client.OpRollback, client.Params{"env": m.Environment.ValueString(), "name": m.Service.ValueString()}, body,
		"Rolling back "+m.Environment.ValueString()+"/"+m.Service.ValueString(), resp)
}
