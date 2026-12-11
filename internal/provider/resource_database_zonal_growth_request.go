package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	zonalGrowthDisk = regexp.MustCompile(`^[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
	zonalGrowthKey  = regexp.MustCompile(`^[A-Za-z0-9_.:-]{8,100}$`)
	ebsGrowthDisk   = regexp.MustCompile(`^vol-([0-9a-f]{8}|[0-9a-f]{17})$`)
	hetGrowthDisk   = regexp.MustCompile(`^[1-9][0-9]{0,15}$`)
)

type databaseZonalGrowthRequestResource struct{ base }

type databaseZonalGrowthRequestModel struct {
	ID             types.String `tfsdk:"id"`
	State          types.String `tfsdk:"state"`
	ApproveURL     types.String `tfsdk:"approve_url"`
	Environment    types.String `tfsdk:"environment"`
	Database       types.String `tfsdk:"database"`
	ProviderKind   types.String `tfsdk:"provider_kind"`
	AgentID        types.String `tfsdk:"agent_id"`
	VolumeID       types.String `tfsdk:"volume_id"`
	SizeGiB        types.Int64  `tfsdk:"size_gib"`
	SizeGB         types.Int64  `tfsdk:"size_gb"`
	IdempotencyKey types.String `tfsdk:"idempotency_key"`
}

type zonalGrowthAnswer struct {
	Change, State string
	ApproveURL    string `json:"approve_url"`
	Review        *struct {
		ID, Action, Env, Database, Agent string
		Disk                             struct {
			Provider, Volume string
			SizeGiB          *int64 `json:"size_gib"`
			SizeGB           *int64 `json:"size_gb"`
		}
	}
}

func (a zonalGrowthAnswer) matches(m databaseZonalGrowthRequestModel, p volumeGrowthProtocol) bool {
	return a.Review != nil && a.Review.ID == a.Change && a.Review.Action == p.action &&
		a.Review.Env == m.Environment.ValueString() && a.Review.Database == m.Database.ValueString() &&
		a.Review.Agent == m.AgentID.ValueString() && a.Review.Disk.Provider == p.diskProvider &&
		a.Review.Disk.Volume == m.VolumeID.ValueString() && types.Int64PointerValue(a.Review.Disk.SizeGiB).Equal(m.SizeGiB) &&
		types.Int64PointerValue(a.Review.Disk.SizeGB).Equal(m.SizeGB)
}

func knownVolumeGrowthState(state string) bool {
	return slices.Contains([]string{"pending_approval", "applying", "modifying", "applied", "failed", "changed", "unverified", "expired"}, state)
}

type volumeGrowthProtocol struct {
	request, status                     client.Operation
	action, diskProvider, capacityField string
	volume                              *regexp.Regexp
	min, max                            int64
}

var volumeGrowthProtocols = map[string]volumeGrowthProtocol{
	"azure":   {client.OpRequestDatabaseAzureVolumeGrowth, client.OpGetDatabaseAzureVolumeGrowth, "database.azure.volume.grow", "azure", "size_gib", zonalGrowthDisk, 10, 4096},
	"gcp":     {client.OpRequestDatabaseGcpVolumeGrowth, client.OpGetDatabaseGcpVolumeGrowth, "database.gcp.volume.grow", "gcp", "size_gib", zonalGrowthDisk, 10, 4096},
	"aws":     {client.OpRequestDatabaseEbsGrowth, client.OpGetDatabaseEbsGrowth, "database.ebs.grow", "", "size_gib", ebsGrowthDisk, 16, 16384},
	"hetzner": {client.OpRequestDatabaseHetznerVolumeGrowth, client.OpGetDatabaseHetznerVolumeGrowth, "database.hetzner.volume.grow", "", "size_gb", hetGrowthDisk, 10, 10000},
}

func (p volumeGrowthProtocol) capacity(m databaseZonalGrowthRequestModel) (required, absent types.Int64) {
	if p.capacityField == "size_gb" {
		return m.SizeGB, m.SizeGiB
	}
	return m.SizeGiB, m.SizeGB
}

func validateVolumeGrowthRequest(m databaseZonalGrowthRequestModel, p volumeGrowthProtocol, ds *diag.Diagnostics, plan bool) {
	if !(plan && m.VolumeID.IsUnknown()) && !p.volume.MatchString(m.VolumeID.ValueString()) {
		ds.AddAttributeError(path.Root("volume_id"), "Invalid native volume identity", "Select an existing data disk identifier for this provider.")
	}
	required, absent := p.capacity(m)
	if plan && (required.IsUnknown() || absent.IsUnknown()) {
		return
	}
	if !absent.IsNull() || required.IsNull() || required.IsUnknown() || required.ValueInt64() < p.min || required.ValueInt64() > p.max {
		ds.AddAttributeError(path.Root(p.capacityField), "Invalid native volume capacity", fmt.Sprintf("Set only %s, between %d and %d for this provider.", p.capacityField, p.min, p.max))
	}
}

func newDatabaseZonalGrowthRequestResource() resource.Resource {
	return &databaseZonalGrowthRequestResource{}
}

func (r *databaseZonalGrowthRequestResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_zonal_growth_request"
}

func (r *databaseZonalGrowthRequestResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{MarkdownDescription: "Stage one irreversible resize review for a dedicated AWS, Azure, Google Cloud or Hetzner database data disk. A person approves it in Unrent. Refresh reads the saved result and removal only forgets the request.", Attributes: map[string]schema.Attribute{
		"id":              schema.StringAttribute{Computed: true, MarkdownDescription: "UUID of the reviewed change."},
		"state":           schema.StringAttribute{Computed: true, MarkdownDescription: "Provider change state. Applied means Unrent verified the requested provider capacity."},
		"approve_url":     schema.StringAttribute{Computed: true, MarkdownDescription: "Console page for human review and passkey approval."},
		"environment":     schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Environment containing the database.", Validators: []validator.String{envValidator()}},
		"database":        schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Database name.", Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"provider_kind":   schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "`aws`, `azure`, `gcp` or `hetzner`.", Validators: []validator.String{stringvalidator.OneOf("aws", "azure", "gcp", "hetzner")}},
		"agent_id":        schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Enrolled member holding the disk.", Validators: []validator.String{agentValidator()}},
		"volume_id":       schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Existing provider data disk name or ID."},
		"size_gib":        schema.Int64Attribute{Optional: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}, MarkdownDescription: "Requested GiB for AWS, Azure and Google Cloud.", Validators: []validator.Int64{int64validator.Between(10, 16384)}},
		"size_gb":         schema.Int64Attribute{Optional: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}, MarkdownDescription: "Requested GB for Hetzner Cloud Volumes.", Validators: []validator.Int64{int64validator.Between(10, 10000)}},
		"idempotency_key": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Stable non-secret key for retries of this exact review.", Validators: []validator.String{stringvalidator.RegexMatches(zonalGrowthKey, "a stable request key of 8 to 100 characters")}},
	}}
}

func (r *databaseZonalGrowthRequestResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m databaseZonalGrowthRequestModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if p, ok := volumeGrowthProtocols[m.ProviderKind.ValueString()]; ok {
		validateVolumeGrowthRequest(m, p, &resp.Diagnostics, true)
	}
}

func (r *databaseZonalGrowthRequestResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m databaseZonalGrowthRequestModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, known := volumeGrowthProtocols[m.ProviderKind.ValueString()]
	if !known {
		resp.Diagnostics.AddError("Invalid native volume growth provider", "Select aws, azure, gcp or hetzner before staging a review.")
		return
	}
	validateVolumeGrowthRequest(m, p, &resp.Diagnostics, false)
	if resp.Diagnostics.HasError() {
		return
	}
	size, _ := p.capacity(m)
	params := client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}
	body := map[string]any{"agent_id": m.AgentID.ValueString(), "volume_id": m.VolumeID.ValueString(),
		p.capacityField: size.ValueInt64(), "idempotency_key": m.IdempotencyKey.ValueString()}
	var answer zonalGrowthAnswer
	if _, err := r.c.Do(ctx, p.request, params, body, &answer); err != nil {
		fail(&resp.Diagnostics, "Staging native volume growth failed", err)
		return
	}
	if !databaseRouteChangeRE.MatchString(answer.Change) || !knownVolumeGrowthState(answer.State) || !answer.matches(m, p) || answer.ApproveURL == "" {
		resp.Diagnostics.AddError("Invalid native volume growth review", "Unrent must identify a saved review of the exact requested member, disk and capacity.")
		return
	}
	m.ID, m.State, m.ApproveURL = types.StringValue(answer.Change), types.StringValue(answer.State), types.StringValue(answer.ApproveURL)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if answer.State != "applied" {
		resp.Diagnostics.AddWarning("Provider volume growth is not yet verified", "Review the change in Unrent: "+answer.ApproveURL+". Wait for applied before growing the guest volume.")
	}
}

func (r *databaseZonalGrowthRequestResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m databaseZonalGrowthRequestModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, known := volumeGrowthProtocols[m.ProviderKind.ValueString()]
	if !known || !databaseRouteChangeRE.MatchString(m.ID.ValueString()) {
		resp.Diagnostics.AddError("Invalid native volume growth identity", "The resource must identify a supported provider's review by its UUID.")
		return
	}
	params := client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString(), "dbroutechange": m.ID.ValueString()}
	var answer zonalGrowthAnswer
	if err := r.c.Get(ctx, p.status, params, nil, &answer); client.IsNotFound(err) {
		// Deliberately kept in state: removed, the next apply would create the resource again and stage a fresh
		// provider disk growth (a paid, one-way change) for a review someone deleted. A person decides instead.
		resp.Diagnostics.AddError("Native volume growth review not found",
			"Unrent has no review "+m.ID.ValueString()+". It stays in state so that no new disk growth is staged by accident. If it was removed on purpose, run `tofu state rm` (or `terraform state rm`) for this resource.")
		return
	} else if err != nil {
		// Keep the old state on a missing review. Otherwise a refresh could stage a fresh write.
		fail(&resp.Diagnostics, "Reading the native volume growth request failed", err)
		return
	}
	// An import has the request identity. Only the authorised review read can fill its original inputs.
	if m.AgentID.IsNull() {
		review := answer.Review
		if review == nil || !agentRe.MatchString(review.Agent) || answer.ApproveURL == "" {
			resp.Diagnostics.AddError("Invalid native volume growth review", "Import requires an administrator's read access to the original review.")
			return
		}
		m.AgentID, m.VolumeID = types.StringValue(review.Agent), types.StringValue(review.Disk.Volume)
		m.SizeGiB, m.SizeGB = types.Int64PointerValue(review.Disk.SizeGiB), types.Int64PointerValue(review.Disk.SizeGB)
		validateVolumeGrowthRequest(m, p, &resp.Diagnostics, false)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	if answer.Change != m.ID.ValueString() || !knownVolumeGrowthState(answer.State) || (answer.Review != nil && !answer.matches(m, p)) {
		resp.Diagnostics.AddError("Invalid native volume growth review", "The response must describe this saved change.")
		return
	}
	m.State = types.StringValue(answer.State)
	if answer.ApproveURL != "" {
		m.ApproveURL = types.StringValue(answer.ApproveURL)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseZonalGrowthRequestResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Growth reviews are immutable", "Stage a new review with a new idempotency key for different inputs.")
}

func (r *databaseZonalGrowthRequestResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The provider disk and its review are kept", "Removing this resource only forgets the saved review in this state. An unapproved review expires in Unrent.")
}

func (r *databaseZonalGrowthRequestResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := splitID(req.ID, 5, "<provider_kind>/<environment>/<database>/<id>/<idempotency_key>", &resp.Diagnostics)
	if parts == nil {
		return
	}
	if _, known := volumeGrowthProtocols[parts[0]]; !known || !envRe.MatchString(parts[1]) || !databaseControlDatabaseRE.MatchString(parts[2]) ||
		!databaseRouteChangeRE.MatchString(parts[3]) || !zonalGrowthKey.MatchString(parts[4]) {
		resp.Diagnostics.AddError("Invalid native volume growth identity", "Use the original provider, database, change UUID and request key.")
		return
	}
	for i, attr := range []string{"provider_kind", "environment", "database", "id", "idempotency_key"} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attr), parts[i])...)
	}
}
