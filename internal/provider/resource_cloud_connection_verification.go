package provider

// P22 E (docs/terraform-v2.md §3.E): unrent_cloud_connection_verification proves a federated connection's trust once the
// customer's own aws / google / azurerm resources created it (the console's "Check" button): a token exchange and a read
// call by the control plane. It is a resource of its own so it can depend on those resources, which themselves take the
// connection's `aws` / `gcp` / `azure` outputs. Nothing secret: no key exists.

import (
	"context"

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

type cloudConnectionVerificationResource struct{ base }

func newCloudConnectionVerificationResource() resource.Resource {
	return &cloudConnectionVerificationResource{}
}

type cloudConnectionVerificationModel struct {
	ConnectionID types.String `tfsdk:"connection_id"`
	ClientID     types.String `tfsdk:"client_id"`
	Status       types.String `tfsdk:"status"`
}

func (r *cloudConnectionVerificationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cloud_connection_verification"
}

func (r *cloudConnectionVerificationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Verifies a federated `unrent_cloud_connection` (AWS, Lightsail, Google Cloud, Azure) once its trust exists in your cloud: Unrent exchanges a token and makes a read call. Put `depends_on` on the cloud resources that create the trust. When the connection is not `ok` any more (the trust was removed), the next plan verifies again. Destroying it changes nothing in Unrent. Needs an org admin.",
		Attributes: map[string]schema.Attribute{
			"connection_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The federated connection (`pcn_…`).",
				Validators:    []validator.String{stringvalidator.RegexMatches(cloudConnectionIDRe, "a cloud connection id (pcn_…)")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"client_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Azure: the managed identity's client id (`azurerm_user_assigned_identity.<name>.client_id`).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"status": schema.StringAttribute{Computed: true, MarkdownDescription: "The connection's status after the check: `ok`.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *cloudConnectionVerificationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m cloudConnectionVerificationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{}
	if known(m.ClientID) {
		body["client_id"] = m.ClientID.ValueString()
	}
	var out cloudConnectionOut
	if _, err := r.c.Do(ctx, client.OpVerifyCloudConnection, client.Params{"cloudconnection": m.ConnectionID.ValueString()}, body, &out); err != nil {
		fail(&resp.Diagnostics, "Verifying the cloud connection failed (is the trust created in your cloud yet?)", err)
		return
	}
	m.Status = types.StringValue(out.Connection.Status)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *cloudConnectionVerificationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m cloudConnectionVerificationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out cloudConnectionOut
	err := r.c.Get(ctx, client.OpGetCloudConnection, client.Params{"cloudconnection": m.ConnectionID.ValueString()}, nil, &out)
	if client.IsNotFound(err) || (err == nil && out.Connection.Status != "ok") {
		resp.State.RemoveResource(ctx) // verify again
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the cloud connection failed", err)
		return
	}
	m.Status = types.StringValue(out.Connection.Status)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *cloudConnectionVerificationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m cloudConnectionVerificationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *cloudConnectionVerificationResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *cloudConnectionVerificationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !cloudConnectionIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected pcn_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("connection_id"), req.ID)...)
}
