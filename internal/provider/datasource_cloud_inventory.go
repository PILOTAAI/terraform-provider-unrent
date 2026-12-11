package provider

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type cloudInventoryDataSource struct{ dsBase }

func newCloudInventoryDataSource() datasource.DataSource { return &cloudInventoryDataSource{} }

type cloudInventoryModel struct {
	Kind        types.String `tfsdk:"kind"`
	After       types.String `tfsdk:"after"`
	Limit       types.Int64  `tfsdk:"limit"`
	RecordsJSON types.String `tfsdk:"records_json"`
	NextAfter   types.String `tfsdk:"next_after"`
}

// Terraform state keeps inventory metadata. Credential, setup and diagnostic fields remain outside state.
type cloudInventoryRecord struct {
	ID            string  `json:"id"`
	Provider      string  `json:"provider"`
	Name          string  `json:"name"`
	Status        string  `json:"status"`
	Credential    string  `json:"credential,omitempty"`
	ConnectionID  string  `json:"connection_id,omitempty"`
	Location      string  `json:"location,omitempty"`
	ServerType    string  `json:"server_type,omitempty"`
	AzureNVMeZone *string `json:"azure_nvme_zone,omitempty"`
	Image         string  `json:"image,omitempty"`
	AgentID       *string `json:"agent_id,omitempty"`
}

func (d *cloudInventoryDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cloud_inventory"
}

func (d *cloudInventoryDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Read one bounded page of the organisation's cloud connections or provisioned servers. Use the same organisation as the provider configuration.",
		Attributes: map[string]schema.Attribute{
			"kind": schema.StringAttribute{Required: true, MarkdownDescription: "The inventory to read: `connections` or `servers`.",
				Validators: []validator.String{stringvalidator.OneOf("connections", "servers")}},
			"after": schema.StringAttribute{Optional: true, MarkdownDescription: "The `next_after` cursor from a previous page of the same inventory.",
				Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^(pcn|psv)_[0-9a-f]{20}$`), "must be a cloud connection or provisioned server ID")}},
			"limit": schema.Int64Attribute{Optional: true, MarkdownDescription: "Maximum records, between 1 and 100. The API defaults to 50.",
				Validators: []validator.Int64{int64validator.Between(1, 100)}},
			"records_json": schema.StringAttribute{Computed: true, MarkdownDescription: "Inventory metadata in a JSON array. Setup details and provider errors are excluded. Use `jsondecode()` to read the page."},
			"next_after":   schema.StringAttribute{Computed: true, MarkdownDescription: "Cursor for the next page, or null when the inventory is exhausted."},
		},
	}
}

func (d *cloudInventoryDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model cloudInventoryModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	kind := model.Kind.ValueString()
	operation := client.OpListCloudConnections
	cursorPattern := cloudConnectionIDRe
	if kind == "servers" {
		operation = client.OpListCloudServers
		cursorPattern = cloudServerIDRe
	}
	query := make(url.Values)
	if !model.After.IsNull() {
		if !cursorPattern.MatchString(model.After.ValueString()) {
			resp.Diagnostics.AddAttributeError(path.Root("after"), "Wrong inventory cursor", "Pass a cursor from a previous page of the same inventory kind.")
			return
		}
		query.Set("after", model.After.ValueString())
	}
	if !model.Limit.IsNull() {
		query.Set("limit", strconv.FormatInt(model.Limit.ValueInt64(), 10))
	}
	var page map[string]json.RawMessage
	if err := d.c.Get(ctx, operation, nil, query, &page); err != nil {
		fail(&resp.Diagnostics, "Reading cloud inventory failed", err)
		return
	}
	var records []cloudInventoryRecord
	var next *string
	if json.Unmarshal(page[kind], &records) != nil || records == nil ||
		json.Unmarshal(page["next_after"], &next) != nil || (next != nil && !cursorPattern.MatchString(*next)) {
		resp.Diagnostics.AddError("Invalid cloud inventory response", "Unrent did not return a valid page of cloud inventory.")
		return
	}
	for _, entry := range records {
		if !cursorPattern.MatchString(entry.ID) || entry.Provider == "" || entry.Status == "" ||
			(kind == "servers" && !cloudConnectionIDRe.MatchString(entry.ConnectionID)) ||
			(entry.Credential != "" && !slices.Contains([]string{"token", "stored_key", "federated"}, entry.Credential)) {
			resp.Diagnostics.AddError("Invalid cloud inventory record", "The record must identify the requested inventory kind.")
			return
		}
	}
	encoded, err := json.Marshal(records)
	if err != nil {
		fail(&resp.Diagnostics, "Encoding cloud inventory metadata failed", err)
		return
	}
	model.RecordsJSON = types.StringValue(string(encoded))
	model.NextAfter = types.StringPointerValue(next)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
