package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// The control-plane contracts are versioned JSON documents. Keeping their full closed documents as JSON makes new
// additive contract versions usable from both Terraform and OpenTofu without silently dropping a compliance field.
// jsondecode() provides native HCL values. These data sources never return credentials or raw signed job payloads.
type databaseControlPlaneDataSource struct{ dsBase }

func newDatabaseControlPlaneDataSource() datasource.DataSource {
	return &databaseControlPlaneDataSource{}
}

type databaseControlPlaneDSModel struct {
	SitesJSON        types.String `tfsdk:"sites_json"`
	EvidenceJSON     types.String `tfsdk:"evidence_json"`
	CapabilitiesJSON types.String `tfsdk:"capabilities_json"`
	PoliciesJSON     types.String `tfsdk:"policies_json"`
	ConnectionsJSON  types.String `tfsdk:"connections_json"`
	TopologiesJSON   types.String `tfsdk:"topologies_json"`
	ProtectionJSON   types.String `tfsdk:"protection_json"`
	MigrationsJSON   types.String `tfsdk:"migrations_json"`
	AssuranceJSON    types.String `tfsdk:"assurance_json"`
}

func (d *databaseControlPlaneDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_control_plane"
}

func (d *databaseControlPlaneDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computed := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: description + " Decode with `jsondecode()`; no credentials or raw agent payloads are included."}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The complete evidence-backed database control-plane inventory. Every collection is cursor-paginated to completion and stored as a JSON array so contract fields are not discarded by the provider.",
		Attributes: map[string]schema.Attribute{
			"sites_json":        computed("Network sites across cloud, on-premises, colocation and edge."),
			"evidence_json":     computed("Evidence references, provenance, digests and lifecycle state."),
			"capabilities_json": computed("Observed database engine capabilities and their evidence."),
			"policies_json":     computed("Fail-closed data residency and transfer policies."),
			"connections_json":  computed("Credential-free inter-site connection intents."),
			"topologies_json":   computed("Generation-bound placement, HA and disaster-recovery topology intents."),
			"protection_json":   computed("Encrypted backup, retention, PITR and restore-drill policies."),
			"migrations_json":   computed("Restart-safe migration phases, checkpoints and rollback boundaries."),
			"assurance_json":    computed("Digest-only independent assurance results and finding counts."),
		},
	}
}

type databaseControlPage struct {
	Records []json.RawMessage `json:"records"`
	Next    *string           `json:"next"`
}

func (d *databaseControlPlaneDataSource) all(ctx context.Context, op client.Operation) (types.String, error) {
	records := []json.RawMessage{}
	seen := map[string]bool{}
	after := ""
	for page := 0; page < 32; page++ { // the largest server-side collection is 5,000 rows: 25 pages of 200
		query := url.Values{"limit": {"200"}}
		if after != "" {
			query.Set("after", after)
		}
		var out databaseControlPage
		if err := d.c.Get(ctx, op, nil, query, &out); err != nil {
			return types.StringNull(), err
		}
		records = append(records, out.Records...)
		if out.Next == nil || *out.Next == "" {
			encoded, err := json.Marshal(records)
			if err != nil {
				return types.StringNull(), err
			}
			return types.StringValue(string(encoded)), nil
		}
		if seen[*out.Next] {
			return types.StringNull(), fmt.Errorf("Unrent API returned a repeated database control-plane cursor")
		}
		seen[*out.Next] = true
		after = *out.Next
	}
	return types.StringNull(), fmt.Errorf("Unrent API exceeded the bounded database control-plane page count")
}

func (d *databaseControlPlaneDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseControlPlaneDSModel
	var err error
	for _, item := range []struct {
		name string
		op   client.Operation
		to   *types.String
	}{
		{"sites", client.OpListDatabaseSites, &m.SitesJSON},
		{"evidence", client.OpListDatabaseEvidence, &m.EvidenceJSON},
		{"capabilities", client.OpListDatabaseEngineCapabilities, &m.CapabilitiesJSON},
		{"policies", client.OpListDatabaseResidencyPolicies, &m.PoliciesJSON},
		{"connections", client.OpListDatabaseConnectionIntents, &m.ConnectionsJSON},
		{"topologies", client.OpListDatabaseTopologyIntents, &m.TopologiesJSON},
		{"protection", client.OpListDatabaseProtectionPolicies, &m.ProtectionJSON},
		{"migrations", client.OpListDatabaseMigrationIntents, &m.MigrationsJSON},
		{"assurance", client.OpListDatabaseAssuranceResults, &m.AssuranceJSON},
	} {
		*item.to, err = d.all(ctx, item.op)
		if err != nil {
			fail(&resp.Diagnostics, "Reading database control-plane "+item.name+" failed", err)
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

type databaseControlRecordDataSource struct{ dsBase }

func newDatabaseControlRecordDataSource() datasource.DataSource {
	return &databaseControlRecordDataSource{}
}

type databaseControlRecordDSModel struct {
	RecordKind   types.String `tfsdk:"record_kind"`
	ID           types.String `tfsdk:"id"`
	DocumentJSON types.String `tfsdk:"document_json"`
}

func (d *databaseControlRecordDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_control_record"
}

func (d *databaseControlRecordDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One tenant-scoped database control-plane record as its complete, closed JSON contract. An id in another organisation is not found.",
		Attributes: map[string]schema.Attribute{
			"record_kind":   schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("site", "evidence", "capability", "policy", "connection", "topology", "protection", "migration", "assurance")}},
			"id":            schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^(site|dbe|ecap|dbp|cni|dbt|dpp|dbm|dba)_[0-9a-f]{20}$`), "a database control-plane id")}},
			"document_json": schema.StringAttribute{Computed: true, MarkdownDescription: "The complete record. Decode with `jsondecode()`; it never contains a credential or a raw signed job payload."},
		},
	}
}

func (d *databaseControlRecordDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseControlRecordDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	type recordOp struct {
		op     client.Operation
		param  string
		prefix string
	}
	ops := map[string]recordOp{
		"site":       {client.OpGetDatabaseSite, "dbsite", "site_"},
		"evidence":   {client.OpGetDatabaseEvidence, "dbevidence", "dbe_"},
		"capability": {client.OpGetDatabaseEngineCapability, "dbcapability", "ecap_"},
		"policy":     {client.OpGetDatabaseResidencyPolicy, "dbresidencypolicy", "dbp_"},
		"connection": {client.OpGetDatabaseConnectionIntent, "dbconnection", "cni_"},
		"topology":   {client.OpGetDatabaseTopologyIntent, "dbtopology", "dbt_"},
		"protection": {client.OpGetDatabaseProtectionPolicy, "dbprotection", "dpp_"},
		"migration":  {client.OpGetDatabaseMigrationIntent, "dbmigration", "dbm_"},
		"assurance":  {client.OpGetDatabaseAssuranceResult, "dbassurance", "dba_"},
	}
	spec := ops[m.RecordKind.ValueString()]
	id := m.ID.ValueString()
	if spec.prefix == "" || len(id) < len(spec.prefix) || id[:len(spec.prefix)] != spec.prefix {
		resp.Diagnostics.AddAttributeError(path.Root("id"), "Record kind and id disagree", "The id prefix must match record_kind "+m.RecordKind.ValueString()+".")
		return
	}
	var out json.RawMessage
	if err := d.c.Get(ctx, spec.op, client.Params{spec.param: id}, nil, &out); err != nil {
		failNotFound(&resp.Diagnostics, "Reading database control-plane record failed", "No "+m.RecordKind.ValueString()+" "+id, err)
		return
	}
	m.DocumentJSON = types.StringValue(string(out))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
