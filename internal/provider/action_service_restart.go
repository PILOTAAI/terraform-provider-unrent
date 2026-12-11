package provider

// P22 F: action "unrent_service_restart" (action_common.go). CLI: unrent restart <env>/<service>.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type serviceRestartAction struct{ actionBase }

type serviceRestartModel struct {
	Environment types.String `tfsdk:"environment"`
	Service     types.String `tfsdk:"service"`
}

func newServiceRestartAction() action.Action { return &serviceRestartAction{} }

func (a *serviceRestartAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_restart"
}

func (a *serviceRestartAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Restarts a service (a new deployment of its live release) and waits for it (Terraform 1.14 or later). A restart held for approval waits for the passkey (`approval_timeout`); the provider never approves it. OpenTofu and scripts: `unrent restart <env>/<service>`.",
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
			"service":     schema.StringAttribute{Required: true, Validators: []validator.String{nameValidator()}},
		},
	}
}

func (a *serviceRestartAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var m serviceRestartModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	actionInvoke(ctx, a.c, client.OpRestart, client.Params{"env": m.Environment.ValueString(), "name": m.Service.ValueString()}, map[string]any{},
		"Restarting "+m.Environment.ValueString()+"/"+m.Service.ValueString(), resp)
}
