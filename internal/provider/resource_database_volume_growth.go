package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type databaseVolumeGrowthResource struct{ base }

type databaseVolumeGrowthModel struct {
	ID          types.String `tfsdk:"id"`
	Environment types.String `tfsdk:"environment"`
	Database    types.String `tfsdk:"database"`
	DiskGB      types.Int64  `tfsdk:"disk_gb"`
}

func newDatabaseVolumeGrowthResource() resource.Resource { return &databaseVolumeGrowthResource{} }

func (r *databaseVolumeGrowthResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_volume_growth"
}

func (r *databaseVolumeGrowthResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{MarkdownDescription: "Manage the size of a database's existing encrypted volume. Growth waits for a passkey and restarts the database during maintenance. Removing this resource keeps the database, volume and backups.", Attributes: map[string]schema.Attribute{
		"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "`<environment>/<database>`."},
		"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
		"database":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"disk_gb":     schema.Int64Attribute{Required: true, MarkdownDescription: "Desired encrypted capacity in GiB. Increase this value during a maintenance window.", Validators: []validator.Int64{int64validator.Between(1, 16384)}},
	}}
}

func (r *databaseVolumeGrowthResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var before, after databaseVolumeGrowthModel
	resp.Diagnostics.Append(req.State.Get(ctx, &before)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &after)...)
	if resp.Diagnostics.HasError() || !before.Environment.Equal(after.Environment) || !before.Database.Equal(after.Database) {
		return
	}
	if !after.DiskGB.IsUnknown() && after.DiskGB.ValueInt64() < before.DiskGB.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("disk_gb"), "Cannot shrink an encrypted database volume", fmt.Sprintf("The reported size is %d GiB. Keep that size or choose a larger one.", before.DiskGB.ValueInt64()))
	}
}

func (r *databaseVolumeGrowthResource) observedSize(ctx context.Context, params client.Params) (int64, error) {
	var out struct {
		Encrypted *bool  `json:"encrypted"`
		DiskGB    *int64 `json:"disk_gb"`
	}
	if err := r.c.Get(ctx, client.OpGetDatabaseVolume, params, nil, &out); err != nil {
		return 0, err
	}
	if out.Encrypted == nil || !*out.Encrypted || out.DiskGB == nil || *out.DiskGB < 1 || *out.DiskGB > 16384 {
		return 0, fmt.Errorf("the database server must report an encrypted volume with a valid capacity")
	}
	return *out.DiskGB, nil
}

func (r *databaseVolumeGrowthResource) apply(ctx context.Context, m *databaseVolumeGrowthModel) error {
	env, db := m.Environment.ValueString(), m.Database.ValueString()
	params := client.Params{"env": env, "db": db}
	want := m.DiskGB.ValueInt64()
	current, err := r.observedSize(ctx, params)
	if err != nil {
		return err
	}
	if want < current {
		return fmt.Errorf("cannot shrink the volume from %d to %d GiB", current, want)
	}
	if want > current {
		var out jobAnswer
		approval, err := r.c.Do(ctx, client.OpGrowDatabaseVolume, params, map[string]any{"disk_gb": want}, &out)
		if err != nil {
			return err
		}
		ids := []string{out.JobID}
		if approval != nil {
			ids = approval.JobIDs()
		}
		if len(ids) != 1 || ids[0] == "" {
			return fmt.Errorf("the growth response must identify exactly one job")
		}
		if err := r.c.WaitJobs(ctx, ids); err != nil {
			return err
		}
		current, err = r.observedSize(ctx, params)
		if err != nil {
			return err
		}
		if current != want {
			return fmt.Errorf("the database reports %d GiB after growth; expected %d GiB", current, want)
		}
	}
	m.ID = types.StringValue(env + "/" + db)
	return nil
}

func (r *databaseVolumeGrowthResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m databaseVolumeGrowthModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Growing the database volume failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseVolumeGrowthResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m databaseVolumeGrowthModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Growing the database volume failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseVolumeGrowthResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m databaseVolumeGrowthModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	size, err := r.observedSize(ctx, client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()})
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the database volume failed", err)
		return
	}
	m.DiskGB = types.Int64Value(size)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseVolumeGrowthResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The encrypted volume is kept", "Removing management of its size keeps the database, volume and backups.")
}

func (r *databaseVolumeGrowthResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<database>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("database"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
