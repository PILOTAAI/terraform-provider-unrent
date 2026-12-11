package provider

// Customer OpenVEX documents are immutable signed evidence scoped to one service incarnation. Destroy forgets only
// the Terraform declaration; issuer registration and revocation remain in the console's passkey flow.

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type customerVexSubmissionResource struct{ base }
type customerVexSubmissionModel struct {
	ID           types.String `tfsdk:"id"`
	Environment  types.String `tfsdk:"environment"`
	Service      types.String `tfsdk:"service"`
	EnvelopeJSON types.String `tfsdk:"envelope_json"`
	DocumentID   types.String `tfsdk:"document_id"`
	Digest       types.String `tfsdk:"digest"`
}
type customerVexSubmissionAck struct {
	DocumentID string `json:"document_id"`
	Digest     string `json:"digest"`
	Stored     bool   `json:"stored"`
}
type customerVexDocumentList struct {
	Documents []struct {
		DocumentID string `json:"document_id"`
		Digest     string `json:"digest"`
	} `json:"documents"`
}

var customerVexDigestRe = regexpMust(`^[a-f0-9]{64}$`)

func newCustomerVexSubmissionResource() resource.Resource { return &customerVexSubmissionResource{} }
func (r *customerVexSubmissionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_customer_vex_submission"
}
func (r *customerVexSubmissionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{MarkdownDescription: "Submit an issuer-signed customer OpenVEX envelope for the exact service incarnation. An administrator must register the scoped issuer key through the passkey-protected console flow first. The API verifies issuer, key, signature and scope. The signed payload is marked sensitive and stored in Terraform state. Destroy only forgets local state; the accepted document is immutable.", Attributes: map[string]schema.Attribute{
		"id":            schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"environment":   schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
		"service":       schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{nameValidator()}},
		"envelope_json": schema.StringAttribute{Required: true, Sensitive: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.LengthBetween(2, 262144)}},
		"document_id":   schema.StringAttribute{Computed: true},
		"digest":        schema.StringAttribute{Computed: true},
	}}
}
func (m *customerVexSubmissionModel) envelope() (json.RawMessage, error) {
	raw := []byte(m.EnvelopeJSON.ValueString())
	if !json.Valid(raw) {
		return nil, fmt.Errorf("envelope_json must be valid JSON")
	}
	var header struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &header); err != nil || header.Type != "unrent.customer-openvex/v1" {
		return nil, fmt.Errorf("envelope_json must contain a version 1 customer OpenVEX envelope")
	}
	return json.RawMessage(raw), nil
}
func (m *customerVexSubmissionModel) set(ack customerVexSubmissionAck) error {
	if ack.DocumentID == "" || len(ack.DocumentID) > 120 || !customerVexDigestRe.MatchString(ack.Digest) {
		return fmt.Errorf("the API returned an invalid customer OpenVEX receipt")
	}
	m.DocumentID, m.Digest, m.ID = types.StringValue(ack.DocumentID), types.StringValue(ack.Digest), types.StringValue(ack.Digest)
	return nil
}
func (r *customerVexSubmissionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m customerVexSubmissionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	envelope, err := m.envelope()
	if err != nil {
		resp.Diagnostics.AddError("Invalid customer OpenVEX envelope", err.Error())
		return
	}
	var ack customerVexSubmissionAck
	params := client.Params{"env": m.Environment.ValueString(), "name": m.Service.ValueString()}
	if _, err := r.c.Do(ctx, client.OpSubmitCustomerVexDocument, params, map[string]any{"envelope": envelope}, &ack); err != nil {
		fail(&resp.Diagnostics, "Submitting the customer OpenVEX document failed", err)
		return
	}
	if err := m.set(ack); err != nil {
		fail(&resp.Diagnostics, "Invalid customer OpenVEX response", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (r *customerVexSubmissionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m customerVexSubmissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := m.envelope(); err != nil {
		fail(&resp.Diagnostics, "Invalid stored customer OpenVEX envelope", err)
		return
	}
	var documents customerVexDocumentList
	err := r.c.Get(ctx, client.OpListCustomerVexDocuments, client.Params{"env": m.Environment.ValueString(), "name": m.Service.ValueString()}, nil, &documents)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading accepted customer OpenVEX documents failed", err)
		return
	}
	found := false
	for _, doc := range documents.Documents {
		if doc.DocumentID == m.DocumentID.ValueString() && doc.Digest == m.Digest.ValueString() {
			found = true
			break
		}
	}
	if !found {
		resp.Diagnostics.AddError("Customer OpenVEX document is missing", "The exact immutable document receipt is not present for this service incarnation.")
		return
	}
	if m.ID.ValueString() != m.Digest.ValueString() || !customerVexDigestRe.MatchString(m.Digest.ValueString()) {
		resp.Diagnostics.AddError("Invalid customer OpenVEX state", "The stored document digest is missing or inconsistent.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (*customerVexSubmissionResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Customer OpenVEX documents are immutable", "Changing a statement requires a new issuer-signed envelope.")
}
func (*customerVexSubmissionResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}
