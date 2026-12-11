package provider

// A bounded, audited decision for one immutable code finding. The API reopens expired acceptances; Terraform destroy
// forgets the declaration and never changes or re-accepts the server-side finding.

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type codeFindingDecisionResource struct{ base }
type codeFindingDecisionModel struct {
	ID            types.String `tfsdk:"id"`
	Environment   types.String `tfsdk:"environment"`
	Service       types.String `tfsdk:"service"`
	Fingerprint   types.String `tfsdk:"fingerprint"`
	Decision      types.String `tfsdk:"decision"`
	Reason        types.String `tfsdk:"reason"`
	ExpiresAt     types.String `tfsdk:"expires_at"`
	State         types.String `tfsdk:"state"`
	AcceptedUntil types.Int64  `tfsdk:"accepted_until"`
}
type codeFindingDecisionAck struct {
	Finding struct {
		Fingerprint   string `json:"fingerprint"`
		State         string `json:"state"`
		AcceptedUntil *int64 `json:"accepted_until"`
	} `json:"finding"`
}
type codeFindingDecisionList struct {
	Findings []struct {
		Fingerprint   string `json:"fingerprint"`
		State         string `json:"state"`
		AcceptedUntil *int64 `json:"accepted_until"`
	} `json:"findings"`
}

var codeFindingFingerprintRe = regexpMust(`^(sec|dep|sast):[A-Za-z0-9@._:/+~^=<>*-]{3,300}$`)

func newCodeFindingDecisionResource() resource.Resource { return &codeFindingDecisionResource{} }
func (r *codeFindingDecisionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_code_finding_decision"
}
func (r *codeFindingDecisionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{MarkdownDescription: "Record an admin's bounded, audited decision for one source security finding. `accept` requires a reason and RFC3339 expiry within 90 days; the server reopens it automatically at expiry. `reopen` clears an acceptance. Needs a human admin API token with `manage` scope; environment-bound CI tokens are refused. Destroy only forgets Terraform state and never changes the finding.", Attributes: map[string]schema.Attribute{
		"id":             schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"environment":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
		"service":        schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{nameValidator()}},
		"fingerprint":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(codeFindingFingerprintRe, "a source finding fingerprint (sec:, dep: or sast:)")}},
		"decision":       schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf("accept", "reopen")}},
		"reason":         schema.StringAttribute{Optional: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.LengthBetween(10, 500)}},
		"expires_at":     schema.StringAttribute{Optional: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})$`), "an RFC3339 timestamp")}},
		"state":          schema.StringAttribute{Computed: true},
		"accepted_until": schema.Int64Attribute{Computed: true, MarkdownDescription: "Unix time in milliseconds; null when the decision is reopen or expired."},
	}}
}
func (m *codeFindingDecisionModel) request() (map[string]any, error) {
	decision := m.Decision.ValueString()
	body := map[string]any{"env": m.Environment.ValueString(), "service": m.Service.ValueString(), "fingerprint": m.Fingerprint.ValueString(), "decision": decision}
	switch decision {
	case "accept":
		if m.Reason.IsNull() || m.Reason.IsUnknown() || len(m.Reason.ValueString()) < 10 || len(m.Reason.ValueString()) > 500 {
			return nil, fmt.Errorf("accept requires a reason of 10–500 characters")
		}
		if m.ExpiresAt.IsNull() || m.ExpiresAt.IsUnknown() {
			return nil, fmt.Errorf("accept requires expires_at")
		}
		until, err := time.Parse(time.RFC3339, m.ExpiresAt.ValueString())
		now := time.Now()
		if err != nil || !until.After(now) || until.Sub(now) > 90*24*time.Hour {
			return nil, fmt.Errorf("expires_at must be in the future and within 90 days")
		}
		body["reason"], body["expires_at"] = m.Reason.ValueString(), until.UTC().Format(time.RFC3339Nano)
	case "reopen":
		if !m.Reason.IsNull() && !m.Reason.IsUnknown() || !m.ExpiresAt.IsNull() && !m.ExpiresAt.IsUnknown() {
			return nil, fmt.Errorf("reopen does not take reason or expires_at")
		}
	default:
		return nil, fmt.Errorf("decision must be accept or reopen")
	}
	return body, nil
}
func (m *codeFindingDecisionModel) set(ack codeFindingDecisionAck) error {
	if ack.Finding.Fingerprint != m.Fingerprint.ValueString() || (ack.Finding.State != "accepted" && ack.Finding.State != "open") {
		return fmt.Errorf("the API returned a mismatched code finding decision")
	}
	if m.Decision.ValueString() == "accept" && (ack.Finding.State != "accepted" || ack.Finding.AcceptedUntil == nil) {
		return fmt.Errorf("the API returned an invalid acceptance receipt")
	}
	if m.Decision.ValueString() == "accept" {
		requested, err := time.Parse(time.RFC3339, m.ExpiresAt.ValueString())
		if err != nil || requested.UnixMilli() != *ack.Finding.AcceptedUntil {
			return fmt.Errorf("the API returned an acceptance receipt with a different expiry than requested")
		}
		until := time.UnixMilli(*ack.Finding.AcceptedUntil)
		now := time.Now()
		if !until.After(now) || until.Sub(now) > 90*24*time.Hour {
			return fmt.Errorf("the API returned an expired or out-of-bounds acceptance receipt")
		}
	}
	if m.Decision.ValueString() == "reopen" && (ack.Finding.State != "open" || ack.Finding.AcceptedUntil != nil) {
		return fmt.Errorf("the API returned an invalid reopen receipt")
	}
	m.ID, m.State = types.StringValue(m.Fingerprint.ValueString()), types.StringValue(ack.Finding.State)
	if ack.Finding.AcceptedUntil == nil {
		m.AcceptedUntil = types.Int64Null()
	} else {
		m.AcceptedUntil = types.Int64Value(*ack.Finding.AcceptedUntil)
	}
	return nil
}
func (r *codeFindingDecisionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m codeFindingDecisionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, err := m.request()
	if err != nil {
		resp.Diagnostics.AddError("Invalid code finding decision", err.Error())
		return
	}
	var ack codeFindingDecisionAck
	if _, err := r.c.Do(ctx, client.OpDecideCodeFinding, nil, body, &ack); err != nil {
		fail(&resp.Diagnostics, "Submitting the code finding decision failed", err)
		return
	}
	if err := m.set(ack); err != nil {
		fail(&resp.Diagnostics, "Invalid code finding decision response", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (r *codeFindingDecisionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m codeFindingDecisionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var list codeFindingDecisionList
	err := r.c.Get(ctx, client.OpListCodeFindings, nil, envQuery("env", str(m.Environment), "service", str(m.Service)), &list)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading code finding decisions failed", err)
		return
	}
	for _, f := range list.Findings {
		if f.Fingerprint != m.Fingerprint.ValueString() {
			continue
		}
		m.State = types.StringValue(f.State)
		if f.AcceptedUntil == nil {
			m.AcceptedUntil = types.Int64Null()
		} else {
			m.AcceptedUntil = types.Int64Value(*f.AcceptedUntil)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
		return
	}
	resp.Diagnostics.AddError("Code finding is missing", "The exact fingerprint is no longer present for this service.")
}
func (*codeFindingDecisionResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Code finding decisions are immutable", "Changing a decision requires replacing this one-shot action resource.")
}
func (*codeFindingDecisionResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}
