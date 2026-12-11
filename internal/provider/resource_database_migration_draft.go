package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var migrationDraftID = regexp.MustCompile(`^dbm_[0-9a-f]{20}$`)
var migrationDatabaseRef = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}/[a-z][a-z0-9_]{0,62}$`)
var migrationSite = regexp.MustCompile(`^site_[0-9a-f]{20}$`)
var migrationResidency = regexp.MustCompile(`^dbp_[0-9a-f]{20}$`)
var migrationProtection = regexp.MustCompile(`^dpp_[0-9a-f]{20}$`)

type databaseMigrationDraftResource struct{ base }

type databaseMigrationDraftModel struct {
	ID               types.String `tfsdk:"id"`
	Database         types.String `tfsdk:"database"`
	TargetDatabase   types.String `tfsdk:"target_database"`
	Engine           types.String `tfsdk:"engine"`
	SourceSite       types.String `tfsdk:"source_site"`
	TargetSite       types.String `tfsdk:"target_site"`
	ResidencyPolicy  types.String `tfsdk:"residency_policy"`
	ProtectionPolicy types.String `tfsdk:"protection_policy"`
	Phase            types.String `tfsdk:"phase"`
}

type migrationDraftBinding struct {
	Database         string `json:"database"`
	TargetDatabase   string `json:"target_database"`
	Engine           string `json:"engine"`
	SourceSite       string `json:"source_site"`
	TargetSite       string `json:"target_site"`
	ResidencyPolicy  string `json:"residency_policy"`
	ProtectionPolicy string `json:"protection_policy"`
}

type migrationDraftRecord struct {
	migrationDraftBinding
	ID         string `json:"id"`
	Org        string `json:"org"`
	Phase      string `json:"phase"`
	Generation int64  `json:"generation"`
}

func newDatabaseMigrationDraftResource() resource.Resource { return &databaseMigrationDraftResource{} }

func (r *databaseMigrationDraftResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_migration_draft"
}

func (r *databaseMigrationDraftResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	field := func(description string, check validator.String) schema.StringAttribute {
		return schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{check}, MarkdownDescription: description}
	}
	resp.Schema = schema.Schema{MarkdownDescription: "Record an immutable, credential-free database migration draft. An organisation administrator must apply the plan. Import by `dbm_…` ID. Apply records planning metadata, refresh reads the current phase, and removal retains the draft and all data.", Attributes: map[string]schema.Attribute{
		"id":                field("A unique migration ID beginning with `dbm_` followed by 20 lowercase hexadecimal characters.", stringvalidator.RegexMatches(migrationDraftID, "a migration ID")),
		"database":          field("Source database as `environment/name`.", stringvalidator.RegexMatches(migrationDatabaseRef, "a database reference")),
		"target_database":   field("Target database as `environment/name`.", stringvalidator.RegexMatches(migrationDatabaseRef, "a database reference")),
		"engine":            field("Engine for both databases.", stringvalidator.OneOf("postgres", "mysql", "mariadb", "valkey", "redis", "mongodb")),
		"source_site":       field("Verified source site ID.", stringvalidator.RegexMatches(migrationSite, "a site ID")),
		"target_site":       field("Verified target site ID.", stringvalidator.RegexMatches(migrationSite, "a site ID")),
		"residency_policy":  field("Existing policy covering both environments.", stringvalidator.RegexMatches(migrationResidency, "a residency policy ID")),
		"protection_policy": field("Existing protection policy for the source.", stringvalidator.RegexMatches(migrationProtection, "a protection policy ID")),
		"phase":             schema.StringAttribute{Computed: true, MarkdownDescription: "Current phase reported by the control plane."},
	}}
}

func (r *databaseMigrationDraftResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var before, after databaseMigrationDraftModel
	resp.Diagnostics.Append(req.State.Get(ctx, &before)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &after)...)
	if resp.Diagnostics.HasError() || !before.ID.Equal(after.ID) {
		return
	}
	for _, field := range []types.String{after.Database, after.TargetDatabase, after.Engine, after.SourceSite, after.TargetSite, after.ResidencyPolicy, after.ProtectionPolicy} {
		if field.IsUnknown() {
			return
		}
	}
	if before.binding() != after.binding() {
		resp.Diagnostics.AddError("Migration drafts are immutable", "Use a new migration ID for a different draft.")
	}
}

func (m databaseMigrationDraftModel) binding() migrationDraftBinding {
	return migrationDraftBinding{m.Database.ValueString(), m.TargetDatabase.ValueString(), m.Engine.ValueString(),
		m.SourceSite.ValueString(), m.TargetSite.ValueString(), m.ResidencyPolicy.ValueString(), m.ProtectionPolicy.ValueString()}
}

func (r *databaseMigrationDraftResource) lookup(ctx context.Context, id string) (migrationDraftRecord, error) {
	var out migrationDraftRecord
	err := r.c.Get(ctx, client.OpGetDatabaseMigrationIntent, client.Params{"dbmigration": id}, nil, &out)
	if err == nil && (out.ID != id || out.Org != r.c.Org || out.Generation < 1 || out.Phase == "" || out.Engine == "" ||
		!migrationDatabaseRef.MatchString(out.Database) || !migrationDatabaseRef.MatchString(out.TargetDatabase) ||
		!migrationSite.MatchString(out.SourceSite) || !migrationSite.MatchString(out.TargetSite) || out.SourceSite == out.TargetSite ||
		!migrationResidency.MatchString(out.ResidencyPolicy) || !migrationProtection.MatchString(out.ProtectionPolicy)) {
		err = fmt.Errorf("the API did not return the exact scoped migration record")
	}
	return out, err
}

func (r *databaseMigrationDraftResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m databaseMigrationDraftModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	binding := m.binding()
	if binding.SourceSite == binding.TargetSite {
		resp.Diagnostics.AddError("Invalid migration sites", "Choose two different sites.")
		return
	}
	input := struct {
		migrationDraftBinding
		Generation       int            `json:"generation"`
		PhaseGeneration  int            `json:"phase_generation"`
		WriterGeneration int            `json:"writer_generation"`
		Phase            string         `json:"phase"`
		Checkpoint       map[string]any `json:"checkpoint"`
		Rollback         map[string]any `json:"rollback"`
		EvidenceRefs     []string       `json:"evidence_refs"`
	}{binding, 1, 1, 1, "draft", map[string]any{"copy_percent": 0, "lag_bytes": 0, "lag_seconds": 0, "validation": "pending"},
		map[string]any{"mode": "pre_cutover", "source_retained": true}, []string{}}
	var out migrationDraftRecord
	id := m.ID.ValueString()
	approval, err := r.c.Do(ctx, client.OpPutDatabaseMigrationIntent, client.Params{"dbmigration": id}, input, &out)
	if err != nil {
		fail(&resp.Diagnostics, "Creating the migration draft failed", err)
		return
	}
	if approval != nil || out.ID != id || out.Org != r.c.Org || out.Generation != 1 || out.Phase != "draft" || out.migrationDraftBinding != binding {
		resp.Diagnostics.AddError("Unexpected migration draft response", "Read this migration ID through the administrator API before retrying.")
		return
	}
	m.Phase = types.StringValue(out.Phase)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseMigrationDraftResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m databaseMigrationDraftModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.lookup(ctx, m.ID.ValueString())
	if client.IsNotFound(err) {
		// The record (or its database) is gone: forget it, so plan and destroy keep working.
		resp.Diagnostics.AddWarning("Migration draft no longer exists", "Unrent has no migration record "+m.ID.ValueString()+"; it was removed from state.")
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the migration draft failed", err)
		return
	}
	if out.migrationDraftBinding != m.binding() {
		resp.Diagnostics.AddError("Migration draft binding changed", "Check the original migration ID and both databases before managing this record again.")
		return
	}
	m.Phase = types.StringValue(out.Phase)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseMigrationDraftResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Migration drafts are immutable", "Use a new migration ID for a different draft.")
}

func (r *databaseMigrationDraftResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("Migration draft retained", "Removing the resource from state keeps the migration record and both databases.")
}

func (r *databaseMigrationDraftResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !migrationDraftID.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid migration ID", "Import by the exact `dbm_…` ID.")
		return
	}
	out, err := r.lookup(ctx, req.ID)
	if err != nil {
		fail(&resp.Diagnostics, "Importing the migration draft failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, databaseMigrationDraftModel{
		ID: types.StringValue(out.ID), Database: types.StringValue(out.Database), TargetDatabase: types.StringValue(out.TargetDatabase),
		Engine: types.StringValue(out.Engine), SourceSite: types.StringValue(out.SourceSite), TargetSite: types.StringValue(out.TargetSite),
		ResidencyPolicy: types.StringValue(out.ResidencyPolicy), ProtectionPolicy: types.StringValue(out.ProtectionPolicy), Phase: types.StringValue(out.Phase),
	})...)
}
