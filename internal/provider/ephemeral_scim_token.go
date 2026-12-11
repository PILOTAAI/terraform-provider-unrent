package provider

// P22 D (docs/terraform-v2.md §3.D): the ephemeral unrent_scim_token. A SCIM token for the organisation's identity
// provider, made here, on the machine that runs Terraform or OpenTofu, from 32 bytes of crypto/rand, in the form the
// console's tokens have (unr_scim_ and 43 base64url characters). It is never stored: ephemeral resources are opened
// on each run and never written to the plan or the state, and nothing is sent to Unrent when it is opened. Pass it to
// unrent_sso's write-only scim_token_wo and to the identity provider's own write-only token attribute, gated by the
// same version, so both get the same value in the apply that changes it; Unrent keeps only its SHA-256.

import (
	"context"
	"crypto/rand"
	"encoding/base64"

	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ ephemeral.EphemeralResource = (*scimTokenEphemeral)(nil)

type scimTokenEphemeral struct{}

func newScimTokenEphemeral() ephemeral.EphemeralResource { return &scimTokenEphemeral{} }

type scimTokenModel struct {
	Token types.String `tfsdk:"token"`
	Hint  types.String `tfsdk:"hint"`
}

func (e *scimTokenEphemeral) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scim_token"
}

func (e *scimTokenEphemeral) Schema(_ context.Context, _ ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A new SCIM token, made on this machine (32 random bytes) and never stored: not in the plan, not in the state, and not sent anywhere until a write-only attribute sends it. Give it to `unrent_sso`'s `scim_token_wo` and to your identity provider's SCIM configuration in the same apply, both gated by the same version (`scim_version`); Unrent keeps only its SHA-256. A new value is made on every run, so only the run that changes the version uses it.",
		Attributes: map[string]schema.Attribute{
			"token": schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "`unr_scim_` and 43 base64url characters."},
			"hint":  schema.StringAttribute{Computed: true, MarkdownDescription: "Its last 4 characters (the hint the console shows)."},
		},
	}
}

// scimTokenNew makes a token the way the control plane does (src/sso/store.ts secretToken).
func scimTokenNew() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "unr_scim_" + base64.RawURLEncoding.EncodeToString(b), nil
}

func (e *scimTokenEphemeral) Open(ctx context.Context, _ ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	t, err := scimTokenNew()
	if err != nil {
		resp.Diagnostics.AddError("Making a SCIM token failed", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.Result.Set(ctx, &scimTokenModel{Token: types.StringValue(t), Hint: types.StringValue(t[len(t)-4:])})...)
}
