package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type volumeSnapshotAction struct {
	actionBase
	suffix, description string
	op                  client.Operation
}

func newVolumeBackupAction() action.Action {
	return &volumeSnapshotAction{suffix: "_volume_backup", op: client.OpRequestVolumeBackup,
		description: "Create an app volume snapshot on its configured target. Waits for any required passkey and the job result. OpenTofu: unrent volumes backup <env>/<volume>."}
}

func newVolumeDrillAction() action.Action {
	return &volumeSnapshotAction{suffix: "_volume_drill", op: client.OpRequestVolumeRestoreDrill,
		description: "Drill a restore of the latest existing app volume snapshot. Waits for any required passkey and job completion. Inspect volume restore evidence for the verification result. OpenTofu: unrent volumes drill <env>/<volume>."}
}

func (a *volumeSnapshotAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + a.suffix
}

func (a *volumeSnapshotAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: a.description,
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
			"volume": schema.StringAttribute{Required: true, Validators: []validator.String{
				stringvalidator.LengthBetween(1, 41), stringvalidator.RegexMatches(volumeRe, "use lower-case letters, digits and single dashes"),
			}},
		},
	}
}

func (a *volumeSnapshotAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config struct {
		Environment types.String `tfsdk:"environment"`
		Volume      types.String `tfsdk:"volume"`
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env, volume := config.Environment.ValueString(), config.Volume.ValueString()
	actionInvoke(ctx, a.c, a.op, client.Params{"env": env, "vol": volume}, map[string]any{}, a.op.ID+" "+env+"/"+volume, resp)
}
