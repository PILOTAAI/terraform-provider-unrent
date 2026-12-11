package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_compliance_exception, an exception for a failing compliance control (or
// one of its tests, one subject, one environment) until a time at most 90 days ahead. Terraform only requests it: it
// covers nothing until an approver signs its challenge with a passkey on the console page the API names (a token never
// can; under the two-person rule, not the requester). The provider waits for that approval up to approval_timeout, as
// for a held job; when it is not approved in time the exception stays requested, the apply warns with the page, and
// the next plan waits again (state shows as changing). Every field is the approved request, so a change replaces it:
// a new request, approved again. An exception that was revoked or expired is gone from the state and planned anew.
// Destroying it revokes it.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type complianceExceptionResource struct{ base }

func newComplianceExceptionResource() resource.Resource { return &complianceExceptionResource{} }

type complianceExceptionModel struct {
	ID           types.String `tfsdk:"id"`
	Control      types.String `tfsdk:"control"`
	Test         types.String `tfsdk:"test"`
	Subject      types.String `tfsdk:"subject"`
	Environment  types.String `tfsdk:"environment"`
	Reason       types.String `tfsdk:"reason"`
	Compensating types.String `tfsdk:"compensating"`
	ExpiresAt    types.String `tfsdk:"expires_at"`
	State        types.String `tfsdk:"state"`
	ApproveURL   types.String `tfsdk:"approve_url"`
	RequestedBy  types.String `tfsdk:"requested_by"`
	ApprovedBy   types.String `tfsdk:"approved_by"`
}

// complianceExceptionAPI is the ComplianceException component.
type complianceExceptionAPI struct {
	Exception complianceExceptionBody `json:"exception"`
}

// complianceExceptionBody is the component itself (api_contract_test.go checks its fields).
type complianceExceptionBody struct {
	ID           string  `json:"id"`
	Control      string  `json:"control"`
	Test         *string `json:"test"`
	Subject      *string `json:"subject"`
	Env          *string `json:"env"`
	Reason       string  `json:"reason"`
	Compensating string  `json:"compensating"`
	ExpiresAt    int64   `json:"expires_at"`
	State        string  `json:"state"`
	RequestedBy  string  `json:"requested_by"`
	ApprovedBy   *string `json:"approved_by"`
	ApproveURL   string  `json:"approve_url"`
}

func (r *complianceExceptionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compliance_exception"
}

func (r *complianceExceptionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	text := func(min, max int) []validator.String {
		return []validator.String{stringvalidator.LengthBetween(min, max), stringvalidator.RegexMatches(regexpMust(`^[^\x00-\x1f\x7f]*$`), "no control characters")}
	}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An exception for a failing compliance control (or one of its tests, one subject, one environment) until a time at most 90 days ahead, with the reason and the compensating control. Terraform only **requests** it: it covers nothing until an approver approves it with a passkey on `approve_url` in the console (a token never can; under the two-person rule, not the requester). " +
			"The provider waits for the approval up to `approval_timeout`; when it is not approved in time, the apply warns with the page, the exception stays `requested`, and the next apply waits again. Every field is the approved request, so changing one replaces the exception (a new request, approved again). A revoked or expired exception is planned anew. Destroying it revokes it. " +
			"Needs an org admin, the `manage` scope (never a CI token) and the compliance add-on.",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"control":      schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Z]{2,4}-[0-9]{2}$`), "a control id such as CHG-04")}, MarkdownDescription: "The control, e.g. `CHG-04`."},
			"test":         schema.StringAttribute{Optional: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^t\.[a-z]{2,4}\.[a-z][a-z0-9_]{1,40}$`), "one of the control's tests, e.g. t.chg.no_unmanaged")}, MarkdownDescription: "One of the control's tests (unset: all of them)."},
			"subject":      schema.StringAttribute{Optional: true, PlanModifiers: replace, Validators: text(1, 120), MarkdownDescription: "The failing subject as the result names it (a server, a service, a database); unset: every subject."},
			"environment":  schema.StringAttribute{Optional: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}, MarkdownDescription: "An environment; unset: every environment."},
			"reason":       schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: text(10, 500), MarkdownDescription: "Why, 10–500 characters."},
			"compensating": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: text(10, 500), MarkdownDescription: "The compensating control, 10–500 characters."},
			"expires_at":   schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{scanGateTimeValidator{}}, MarkdownDescription: "When it ends: an RFC 3339 time at most 90 days after it is requested, e.g. `2027-01-31T00:00:00Z`."},
			"state":        schema.StringAttribute{Computed: true, MarkdownDescription: "`requested` (waiting for an approver's passkey) or `active`."},
			"approve_url":  schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The console page where an approver approves it."},
			"requested_by": schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"approved_by":  schema.StringAttribute{Computed: true},
		},
	}
}

func (r *complianceExceptionResource) params(id string) client.Params {
	return client.Params{"complianceexception": id}
}

// set writes the API's view into m; expires_at keeps the configuration's spelling of the same instant.
func (r *complianceExceptionResource) set(m *complianceExceptionModel, a *complianceExceptionAPI) {
	e := a.Exception
	m.ID = types.StringValue(e.ID)
	m.Control = types.StringValue(e.Control)
	m.Test = nullStr(e.Test)
	m.Subject = nullStr(e.Subject)
	m.Environment = nullStr(e.Env)
	m.Reason = types.StringValue(e.Reason)
	m.Compensating = types.StringValue(e.Compensating)
	if ms, ok := scanGateInstant(m.ExpiresAt.ValueString()); !ok || ms != e.ExpiresAt {
		m.ExpiresAt = types.StringValue(time.UnixMilli(e.ExpiresAt).UTC().Format(time.RFC3339Nano))
	}
	m.State = types.StringValue(e.State)
	m.ApproveURL = types.StringValue(e.ApproveURL)
	m.RequestedBy = types.StringValue(e.RequestedBy)
	m.ApprovedBy = nullStr(e.ApprovedBy)
}

// awaitApproval follows a requested exception until an approver approves it, up to approval_timeout. Not approved in
// time: a warning with the page (the exception stays requested, and the next apply waits again).
func (r *complianceExceptionResource) awaitApproval(ctx context.Context, m *complianceExceptionModel, diags *diag.Diagnostics) error {
	if m.State.ValueString() != "requested" {
		return nil
	}
	timeout := r.c.ApprovalTimeout
	poll := r.c.Poll
	if poll <= 0 {
		poll = 3 * time.Second
	}
	if r.c.Log != nil {
		r.c.Log(ctx, fmt.Sprintf("compliance exception %s (%s) needs an approver's passkey: open %s; waiting up to %s", m.ID.ValueString(), m.Control.ValueString(), m.ApproveURL.ValueString(), timeout))
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		t := time.NewTimer(min(poll, time.Until(deadline)))
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		var out complianceExceptionAPI
		if err := r.c.Get(ctx, client.OpGetComplianceException, r.params(m.ID.ValueString()), nil, &out); err != nil {
			return err
		}
		r.set(m, &out)
		switch m.State.ValueString() {
		case "active":
			return nil
		case "requested":
		default:
			return errorf("compliance exception %s was %s before it was approved", m.ID.ValueString(), m.State.ValueString())
		}
	}
	diags.AddWarning("Approval required: the compliance exception is requested, not active",
		fmt.Sprintf("Exception %s for %s covers nothing until an approver approves it with a passkey at %s (it was not approved within approval_timeout, %s). It stays requested; the next apply waits for the approval again.",
			m.ID.ValueString(), m.Control.ValueString(), m.ApproveURL.ValueString(), timeout))
	return nil
}

func (r *complianceExceptionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m complianceExceptionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b := map[string]any{"control": m.Control.ValueString(), "reason": m.Reason.ValueString(), "compensating": m.Compensating.ValueString(), "expires_at": m.ExpiresAt.ValueString()}
	if !m.Test.IsNull() {
		b["test"] = m.Test.ValueString()
	}
	if !m.Subject.IsNull() {
		b["subject"] = m.Subject.ValueString()
	}
	if !m.Environment.IsNull() {
		b["env"] = m.Environment.ValueString()
	}
	var out complianceExceptionAPI
	if _, err := r.c.Do(ctx, client.OpRequestComplianceException, nil, b, &out); err != nil {
		fail(&resp.Diagnostics, "Requesting the compliance exception failed", err)
		return
	}
	r.set(&m, &out)
	// Saved as requested first: an interrupted wait leaves no request Terraform does not know.
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if err := r.awaitApproval(ctx, &m, &resp.Diagnostics); err != nil {
		fail(&resp.Diagnostics, "Waiting for the compliance exception's approval failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ModifyPlan: an exception still requested plans its state as changing, so the apply waits for the approval again.
func (r *complianceExceptionResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var st types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("state"), &st)...)
	if st.ValueString() == "requested" {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("state"), types.StringUnknown())...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("approved_by"), types.StringUnknown())...)
	}
}

// Update only happens for a requested exception (every input replaces it): it waits for the approval again.
func (r *complianceExceptionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m complianceExceptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out complianceExceptionAPI
	if err := r.c.Get(ctx, client.OpGetComplianceException, r.params(m.ID.ValueString()), nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading the compliance exception failed", err)
		return
	}
	r.set(&m, &out)
	if err := r.awaitApproval(ctx, &m, &resp.Diagnostics); err != nil {
		fail(&resp.Diagnostics, "Waiting for the compliance exception's approval failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceExceptionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m complianceExceptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out complianceExceptionAPI
	err := r.c.Get(ctx, client.OpGetComplianceException, r.params(m.ID.ValueString()), nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the compliance exception failed", err)
		return
	}
	if s := out.Exception.State; s != "requested" && s != "active" {
		resp.State.RemoveResource(ctx) // revoked or expired: it covers nothing any more, so it is planned anew
		return
	}
	r.set(&m, &out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete revokes it (one already revoked or expired is left as it is).
func (r *complianceExceptionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m complianceExceptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpRevokeComplianceException, r.params(m.ID.ValueString()), nil, nil)
	var ae *client.Error
	if err == nil || client.IsNotFound(err) || (errors.As(err, &ae) && ae.Status == 409) {
		return
	}
	fail(&resp.Diagnostics, "Revoking the compliance exception failed", err)
}

func (r *complianceExceptionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
