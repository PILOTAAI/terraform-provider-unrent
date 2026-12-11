package provider

// P22 D: ci-policy (docs/terraform-v2.md §3.D): unrent_policy, the organisation's two-person rule (whoever requests a
// job cannot approve it). The control plane applies a change at once; every server whose policy differs gets a
// policy.approvals.set job held for approver passkeys, which the provider waits for (approval_timeout) and never
// approves. Under the rule, the member whose token asked cannot approve those jobs: another approver does. Destroying
// the resource leaves the rule as it is (removing a security control is a decision, not a side effect of a destroy):
// set two_person = false and apply first to turn it off. Needs an org admin.

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// twoPersonPolicyAPI is the TwoPersonPolicy component.
type twoPersonPolicyAPI struct {
	TwoPerson bool `json:"two_person"`
	Servers   []struct {
		AgentID string `json:"agent_id"`
		InStep  *bool  `json:"in_step"`
	} `json:"servers"`
}

type twoPersonPolicyResource struct{ base }

func newTwoPersonPolicyResource() resource.Resource { return &twoPersonPolicyResource{} }

type twoPersonPolicyModel struct {
	ID            types.String `tfsdk:"id"`
	TwoPerson     types.Bool   `tfsdk:"two_person"`
	ServersBehind types.Set    `tfsdk:"servers_behind"`
}

func (r *twoPersonPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_policy"
}

func (r *twoPersonPolicyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation's two-person rule (one per organisation): whoever requests a job cannot approve it. The control plane applies a change at once; every server whose policy differs gets a `policy.approvals.set` job held for approver passkeys, which the provider waits for (`approval_timeout`) and never approves. With the rule on, the member whose token asked cannot approve them: another approver does. Destroying it leaves the rule as it is; set `two_person = false` and apply to turn it off. Needs an org admin.",
		Attributes: map[string]schema.Attribute{
			"id":         schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"two_person": schema.BoolAttribute{Required: true, MarkdownDescription: "Whoever requests a job cannot approve it."},
			"servers_behind": schema.SetAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Servers (`agt_…`) that do not enforce the organisation's approval policy yet: their policy job waits for a passkey, failed, or their agent does not report a policy (update it).",
			},
		},
	}
}

func (r *twoPersonPolicyResource) set(m *twoPersonPolicyModel, p *twoPersonPolicyAPI) {
	m.ID = types.StringValue(r.c.Org + "/policy")
	m.TwoPerson = types.BoolValue(p.TwoPerson)
	behind := []string{}
	for _, s := range p.Servers {
		if s.InStep == nil || !*s.InStep {
			behind = append(behind, s.AgentID)
		}
	}
	sort.Strings(behind)
	m.ServersBehind = stringsToSet(behind)
}

// put sets the rule, waits for every server's held policy job, then reads it back.
func (r *twoPersonPolicyResource) put(ctx context.Context, m *twoPersonPolicyModel) error {
	var out twoPersonPolicyAPI
	appr, err := r.c.Do(ctx, client.OpSetTwoPersonPolicy, nil, map[string]any{"two_person": m.TwoPerson.ValueBool()}, &out)
	if err != nil {
		return err
	}
	if appr != nil {
		if err := r.c.WaitJobs(ctx, appr.JobIDs()); err != nil {
			return err
		}
	}
	return r.refresh(ctx, m)
}

func (r *twoPersonPolicyResource) refresh(ctx context.Context, m *twoPersonPolicyModel) error {
	var p twoPersonPolicyAPI
	if err := r.c.Get(ctx, client.OpGetTwoPersonPolicy, nil, nil, &p); err != nil {
		return err
	}
	r.set(m, &p)
	return nil
}

func (r *twoPersonPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m twoPersonPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the two-person rule failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *twoPersonPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m twoPersonPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.refresh(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Reading the two-person rule failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *twoPersonPolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m twoPersonPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the two-person rule failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete leaves the rule as it is: turning a security control off is an explicit change (two_person = false).
func (r *twoPersonPolicyResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The two-person rule is left as it is", "Removing unrent_policy from Terraform does not change the rule. To turn it off, set two_person = false and apply before removing the resource.")
}

func (r *twoPersonPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
