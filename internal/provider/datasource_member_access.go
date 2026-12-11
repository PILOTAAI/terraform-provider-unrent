package provider

// docs/members.md §3–§6: unrent_member_access, what one member may reach: whether they are restricted, their access
// grants (with expiry and secrets level) and their passkeys (which this organisation revoked). Read-only; an admin
// reads anyone's, a member their own.

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type memberAccessDataSource struct{ dsBase }

func newMemberAccessDataSource() datasource.DataSource { return &memberAccessDataSource{} }

type memberAccessGrantModel struct {
	ID        types.String `tfsdk:"id"`
	ScopeKind types.String `tfsdk:"scope_kind"`
	Scope     types.String `tfsdk:"scope"`
	Role      types.String `tfsdk:"role"`
	Secrets   types.String `tfsdk:"secrets"`
	ExpiresAt types.String `tfsdk:"expires_at"`
}

type memberAccessPasskeyModel struct {
	ID        types.String `tfsdk:"id"`
	CreatedAt types.String `tfsdk:"created_at"`
	Revoked   types.Bool   `tfsdk:"revoked"`
}

type memberAccessModel struct {
	UserID     types.String               `tfsdk:"user_id"`
	Restricted types.Bool                 `tfsdk:"restricted"`
	Grants     []memberAccessGrantModel   `tfsdk:"grants"`
	Passkeys   []memberAccessPasskeyModel `tfsdk:"passkeys"`
}

func (d *memberAccessDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_member_access"
}

func (d *memberAccessDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "What one member may reach (docs/members.md §3–§6): whether they are restricted, their access grants and their passkeys, with those this organisation revoked. An admin reads anyone's; a member reads their own.",
		Attributes: map[string]schema.Attribute{
			"user_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The member (`usr_…`).",
				Validators: []validator.String{stringvalidator.RegexMatches(memberUserIDRe, "a user id (usr_…)")},
			},
			"restricted": schema.BoolAttribute{Computed: true, MarkdownDescription: "They see and do nothing beyond their project roles and grants."},
			"grants": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Grants in force (expired ones are gone).", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id": str("`grt_…`"), "scope_kind": str("`project`, `environment`, `service` or `database`."), "scope": str("The project id, environment, or `<environment>/<name>`."),
				"role": str("`admin`, `developer` or `viewer`."), "secrets": str("`none`, `write` or `reveal`."), "expires_at": str("RFC 3339, or null for a lasting grant."),
			}}},
			"passkeys": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Their passkeys that this organisation can accept.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id": str("The credential id (for `unrent_passkey_revocation`)."), "created_at": str("RFC 3339."),
				"revoked": schema.BoolAttribute{Computed: true, MarkdownDescription: "This organisation no longer accepts it."},
			}}},
		},
	}
}

func (d *memberAccessDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m memberAccessModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	user := m.UserID.ValueString()
	acc, err := readMemberAccess(ctx, d.c, user)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the member's access failed", err)
		return
	}
	keys, err := readMemberPasskeys(ctx, d.c, user)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the member's passkeys failed", err)
		return
	}
	ms := func(v int64) string { return time.UnixMilli(v).UTC().Format(time.RFC3339) }
	m.Restricted = types.BoolValue(acc.Restricted)
	m.Grants = []memberAccessGrantModel{}
	for _, g := range acc.Grants {
		exp := types.StringNull()
		if g.ExpiresAt != nil {
			exp = types.StringValue(ms(*g.ExpiresAt))
		}
		m.Grants = append(m.Grants, memberAccessGrantModel{ID: types.StringValue(g.ID), ScopeKind: types.StringValue(g.ScopeKind), Scope: types.StringValue(g.Scope), Role: types.StringValue(g.Role), Secrets: types.StringValue(g.Secrets), ExpiresAt: exp})
	}
	m.Passkeys = []memberAccessPasskeyModel{}
	for _, k := range keys {
		m.Passkeys = append(m.Passkeys, memberAccessPasskeyModel{ID: types.StringValue(k.ID), CreatedAt: types.StringValue(ms(k.CreatedAt)), Revoked: types.BoolValue(k.Revoked != nil)})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
