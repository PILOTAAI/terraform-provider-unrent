package provider

import (
	"context"
	"fmt"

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

type postgresHARouterRepairResource struct{ base }

type postgresHARouterRepairModel struct {
	ID          types.String `tfsdk:"id"`
	Environment types.String `tfsdk:"environment"`
	Database    types.String `tfsdk:"database"`
	Revision    types.String `tfsdk:"revision"`
}

func newPostgresHARouterRepairResource() resource.Resource { return &postgresHARouterRepairResource{} }

func (r *postgresHARouterRepairResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_postgres_ha_router_repair"
}

func (r *postgresHARouterRepairResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Request a PostgreSQL HA router repair and wait for separate member approvals and results. If a running router leads the cluster, approve and perform a separate switchover in Unrent, then rerun apply. Removing this request leaves the cluster and routers in place.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "`<environment>/<database>`."},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}, MarkdownDescription: "Environment of the existing HA cluster."},
			"database":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{haClusterValidator()}, MarkdownDescription: "Name of the existing HA cluster in this environment."},
			"revision":    schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.LengthBetween(1, 128)}, MarkdownDescription: "Change this value to request another repair. Use a maintenance ticket or release identifier. The import marker is `imported`."},
		},
	}
}

func (r *postgresHARouterRepairResource) apply(ctx context.Context, m *postgresHARouterRepairModel) error {
	env, database := m.Environment.ValueString(), m.Database.ValueString()
	params := client.Params{"env": env, "db": database}
	h, err := getHaCluster(ctx, r.c, env, database)
	if err != nil {
		return err
	}
	m.ID = types.StringValue(env + "/" + database)
	lastJob := ""
	if h.Routers == nil || (h.Routers.Stage != "running" && h.Routers.Stage != "leader") {
		var out struct {
			Stage string `json:"stage"`
			JobID string `json:"job_id"`
		}
		approval, err := r.c.Do(ctx, client.OpRepairHaRouters, params, map[string]any{"confirm": database}, &out)
		if err != nil {
			return err
		}
		if approval != nil {
			lastJob = approval.JobID
		} else if out.Stage == "done" {
			return nil
		} else if out.Stage == "leader" {
			return fmt.Errorf("approve a separate switchover in Unrent, then rerun apply")
		} else {
			lastJob = out.JobID
		}
		if lastJob == "" {
			return fmt.Errorf("router repair returned no job to verify")
		}
		if err := r.c.WaitJobs(ctx, []string{lastJob}); err != nil {
			return err
		}
	}
	for poll := 0; ; poll++ {
		h, err := getHaCluster(ctx, r.c, env, database)
		if err != nil {
			return err
		}
		if h.Routers == nil {
			return fmt.Errorf("the cluster no longer reports the repair")
		}
		switch h.Routers.Stage {
		case "done":
			return nil
		case "leader":
			return fmt.Errorf("approve a separate switchover in Unrent, then rerun apply")
		case "running":
			if id := h.Routers.JobID; id != nil && *id != "" && *id != lastJob {
				if err := r.c.WaitApproval(ctx, *id); err != nil {
					return err
				}
				if err := r.c.WaitJobs(ctx, []string{*id}); err != nil {
					return err
				}
				lastJob = *id
			}
		default:
			return fmt.Errorf("the cluster reports repair stage %q", h.Routers.Stage)
		}
		if err := r.c.Tick(ctx, poll); err != nil {
			return err
		}
	}
}

func (r *postgresHARouterRepairResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m postgresHARouterRepairModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Repairing PostgreSQL HA routers failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *postgresHARouterRepairResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m postgresHARouterRepairModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Repairing PostgreSQL HA routers failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *postgresHARouterRepairResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m postgresHARouterRepairModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := getHaCluster(ctx, r.c, m.Environment.ValueString(), m.Database.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the PostgreSQL HA cluster failed", err)
	}
}

func (r *postgresHARouterRepairResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *postgresHARouterRepairResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<database>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("database"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("revision"), "imported")...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
