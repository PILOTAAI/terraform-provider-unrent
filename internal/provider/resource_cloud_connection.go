package provider

// P22 E (docs/terraform-v2.md §3.E): unrent_cloud_connection, a cloud account Unrent creates servers in (Settings →
// Providers in the console). Hetzner, DigitalOcean, Vultr, Linode, Scaleway and UpCloud connect with an API key:
// `api_key_wo` is write-only — sent once over TLS in the create request (the control plane needs it to call the cloud, so
// nothing is sealed on this machine, as in the console), checked against the vendor, kept by Unrent only
// envelope-encrypted, never returned, never in the plan or the state. AWS, Lightsail, Google Cloud and Azure connect
// without a key: the connection is pending, and `aws` / `gcp` / `azure` are the trust to create with the customer's own
// aws, google or azurerm provider (no CloudFormation stack, gcloud script or ARM template run by hand); then
// unrent_cloud_connection_verification proves it. Renaming is in place; anything else is a new connection (Unrent cannot
// tell that a new key belongs to the same account, so a key is never swapped under existing servers).

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	cloudConnectionIDRe = regexpMust(`^pcn_[0-9a-f]{20}$`)
	// The providers with an API key, and the shape of each key (src/providers/index.ts PROVIDER_DEFS).
	cloudConnectionKeyRe = map[string]string{
		"hetzner": `^[A-Za-z0-9_-]{32,256}$`, "digitalocean": `^[A-Za-z0-9_-]{32,256}$`, "vultr": `^[A-Za-z0-9_-]{32,256}$`, "linode": `^[A-Za-z0-9_-]{32,256}$`,
		"scaleway": `^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`, "upcloud": `^ucat_[0-9A-Za-z]{20,64}$`,
	}
	cloudConnectionProviders = []string{"hetzner", "digitalocean", "vultr", "linode", "scaleway", "upcloud", "aws", "lightsail", "gcp", "azure", "ovh"}
)

// cloudConnectionCredentials are the credential kinds each provider accepts, the default first (src/providers).
func cloudConnectionCredentials(p string) []string {
	switch p {
	case "aws", "lightsail", "gcp", "azure":
		return []string{"federated", "stored_key"}
	case "ovh":
		return []string{"stored_key"}
	}
	return []string{"token"}
}

// cloudConnectionAPI is the CloudConnection component (never the key).
type cloudConnectionAPI struct {
	ID         string  `json:"id"`
	Provider   string  `json:"provider"`
	Name       string  `json:"name"`
	Credential string  `json:"credential"`
	Last4      string  `json:"last4"`
	Status     string  `json:"status"`
	Error      *string `json:"error"`
	Account    struct {
		AccountID      *string  `json:"account_id"`
		Regions        []string `json:"regions"`
		ProjectID      *string  `json:"project_id"`
		ProjectNumber  *string  `json:"project_number"`
		TenantID       *string  `json:"tenant_id"`
		SubscriptionID *string  `json:"subscription_id"`
		ResourceGroup  *string  `json:"resource_group"`
	} `json:"account"`
	Setup *struct {
		Issuer    string                       `json:"issuer"`
		Subject   string                       `json:"subject"`
		Terraform *cloudConnectionTerraformAPI `json:"terraform"`
	} `json:"setup"`
}

// cloudConnectionTerraformAPI is setup.terraform: the fields of one cloud are set.
type cloudConnectionTerraformAPI struct {
	OIDCProviderURL string            `json:"oidc_provider_url"`
	OIDCClientIDs   []string          `json:"oidc_client_ids"`
	OIDCProviderARN *string           `json:"oidc_provider_arn"`
	RoleName        string            `json:"role_name"`
	RoleARN         *string           `json:"role_arn"`
	AssumeRole      *string           `json:"assume_role_policy"`
	RolePolicyName  string            `json:"role_policy_name"`
	RolePolicy      string            `json:"role_policy"`
	Tags            map[string]string `json:"tags"`

	PoolID             string            `json:"workload_identity_pool_id"`
	PoolProviderID     string            `json:"workload_identity_pool_provider_id"`
	IssuerURI          string            `json:"issuer_uri"`
	AttributeMapping   map[string]string `json:"attribute_mapping"`
	AttributeCondition string            `json:"attribute_condition"`
	RoleID             string            `json:"role_id"`
	Permissions        []string          `json:"permissions"`
	Member             *string           `json:"member"`

	IdentityName      string   `json:"identity_name"`
	Issuer            string   `json:"issuer"`
	Subject           string   `json:"subject"`
	Audience          string   `json:"audience"`
	RoleDefinitionIDs []string `json:"role_definition_ids"`
}

type cloudConnectionOut struct {
	Connection cloudConnectionAPI `json:"connection"`
}

type cloudConnectionResource struct{ base }

func newCloudConnectionResource() resource.Resource { return &cloudConnectionResource{} }

type cloudConnectionModel struct {
	ID             types.String `tfsdk:"id"`
	Provider       types.String `tfsdk:"cloud"`
	Name           types.String `tfsdk:"name"`
	Credential     types.String `tfsdk:"credential"`
	APIKeyWO       types.String `tfsdk:"api_key_wo"`
	APIKeyVersion  types.String `tfsdk:"api_key_version"`
	ProjectID      types.String `tfsdk:"project_id"`
	AccountID      types.String `tfsdk:"account_id"`
	Regions        types.List   `tfsdk:"regions"`
	ProjectNumber  types.String `tfsdk:"project_number"`
	TenantID       types.String `tfsdk:"tenant_id"`
	SubscriptionID types.String `tfsdk:"subscription_id"`
	ResourceGroup  types.String `tfsdk:"resource_group"`
	ClientID       types.String `tfsdk:"client_id"`
	APIKeyLast4    types.String `tfsdk:"api_key_last4"`
	Status         types.String `tfsdk:"status"`
	OIDCIssuer     types.String `tfsdk:"oidc_issuer"`
	OIDCSubject    types.String `tfsdk:"oidc_subject"`
	AWS            types.Object `tfsdk:"aws"`
	GCP            types.Object `tfsdk:"gcp"`
	Azure          types.Object `tfsdk:"azure"`
}

var (
	cloudConnectionStrs    = types.ListType{ElemType: types.StringType}
	cloudConnectionStrMap  = types.MapType{ElemType: types.StringType}
	cloudConnectionAWSType = map[string]attr.Type{
		"oidc_provider_url": types.StringType, "oidc_client_ids": cloudConnectionStrs, "oidc_provider_arn": types.StringType, "role_name": types.StringType,
		"role_arn": types.StringType, "assume_role_policy": types.StringType, "role_policy_name": types.StringType, "role_policy": types.StringType, "tags": cloudConnectionStrMap,
	}
	cloudConnectionGCPType = map[string]attr.Type{
		"workload_identity_pool_id": types.StringType, "workload_identity_pool_provider_id": types.StringType, "issuer_uri": types.StringType,
		"attribute_mapping": cloudConnectionStrMap, "attribute_condition": types.StringType, "role_id": types.StringType, "permissions": cloudConnectionStrs, "member": types.StringType,
	}
	cloudConnectionAzureType = map[string]attr.Type{
		"identity_name": types.StringType, "issuer": types.StringType, "subject": types.StringType, "audience": types.StringType, "role_definition_ids": cloudConnectionStrs,
	}
)

func (r *cloudConnectionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cloud_connection"
}

// cloudConnectionReplaceOnceSet replaces the connection when a create-time value changes, but not when it is first set
// after an import (the API never returns the key, and a Scaleway project lives inside it).
func cloudConnectionReplaceOnceSet() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
		resp.RequiresReplace = !req.StateValue.IsNull()
	}, "Replaces the connection (a new key is a new connection); setting it for the first time after an import does not.", "")
}

func (r *cloudConnectionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, MarkdownDescription: desc, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}}
	}
	computed := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	}
	cs := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	cl := func(d string) schema.ListAttribute {
		return schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: d}
	}
	cm := func(d string) schema.MapAttribute {
		return schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: d}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A cloud account Unrent creates servers in (Settings → Providers). Hetzner, DigitalOcean, Vultr, Linode, Scaleway and UpCloud connect with an API key (`api_key_wo`, write-only: sent once, checked against the vendor, kept by Unrent only encrypted, never returned and never in the plan or the state). AWS, Lightsail, Google Cloud and Azure connect without a key (`credential = \"federated\"`, the default): the connection starts `pending`, `aws` / `gcp` / `azure` hold the trust to create with your own `aws`, `google` or `azurerm` provider, and `unrent_cloud_connection_verification` proves it. A stored key for those clouds, or OVHcloud's service account, goes in `api_key_wo` with `credential = \"stored_key\"`. Renaming changes it in place; any other change is a new connection (and replaces the `unrent_server`s that use it). Needs an org admin.",
		Attributes: map[string]schema.Attribute{
			"id": computed("`pcn_…`"),
			"cloud": schema.StringAttribute{
				Required: true, MarkdownDescription: "`hetzner`, `digitalocean`, `vultr`, `linode`, `scaleway`, `upcloud` (an API key); `aws`, `lightsail`, `gcp`, `azure` (federated, or a stored key); `ovh` (a stored key).",
				Validators:    []validator.String{stringvalidator.OneOf(cloudConnectionProviders...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "1 to 64 letters, digits, spaces, dots, dashes or underscores. Changes in place.",
				Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[\p{L}\p{N} ._-]{1,64}$`), "1 to 64 letters, digits, spaces, dots, dashes or underscores")},
			},
			"credential": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "`token` (an API key: the clouds with keys), `federated` (no key stored: the default for AWS, Lightsail, Google Cloud and Azure) or `stored_key` (a key for those clouds, only if you choose it; OVHcloud's only kind).",
				Validators:          []validator.String{stringvalidator.OneOf("token", "federated", "stored_key")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace(), stringplanmodifier.UseStateForUnknown()},
			},
			"api_key_wo": schema.StringAttribute{
				Optional: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The API key (write-only), sent only when the connection is created. Its shape is checked at plan time, without showing it. For a stored key, what the vendor issues (an IAM access key as JSON `{\"access_key_id\",\"secret_access_key\"}`, a service-account key JSON, a client secret, OVHcloud's `{\"client_id\",\"client_secret\"}`).",
			},
			"api_key_version": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Change it to connect with a new key: that is a new connection (and new servers). Setting it for the first time after an import changes nothing.",
				PlanModifiers: []planmodifier.String{cloudConnectionReplaceOnceSet()},
			},
			"project_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Scaleway: the Project id servers are created in (kept inside the encrypted key). Google Cloud: the project id.",
				PlanModifiers: []planmodifier.String{cloudConnectionReplaceOnceSet()},
			},
			"account_id": str("AWS and Lightsail: the 12-digit account id (federated)."),
			"regions": schema.ListAttribute{
				Optional: true, ElementType: types.StringType, MarkdownDescription: "AWS and Lightsail: 1 to 4 regions, e.g. `[\"eu-central-1\"]`.",
				PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
			},
			"project_number":  str("Google Cloud: the project number (federated)."),
			"tenant_id":       str("Azure: the tenant id."),
			"subscription_id": str("Azure: the subscription id."),
			"resource_group":  str("Azure: the resource group servers are created in."),
			"client_id":       str("Azure with a stored key: the app registration's client id. A federated connection takes the managed identity's client id in `unrent_cloud_connection_verification`."),
			"api_key_last4":   computed("The last four characters of the key; empty for a federated connection."),
			"status":          cs("`ok`, `pending` (a federated connection not verified yet) or `invalid` (the cloud refused the key)."),
			"oidc_issuer":     computed("Federated: Unrent's OIDC issuer for this organisation, which your cloud trusts."),
			"oidc_subject":    computed("Federated: the subject Unrent's tokens carry for this connection (`org:<org>:conn:<pcn>`): trust exactly this one."),
			"aws": schema.SingleNestedAttribute{
				Computed: true, PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "AWS and Lightsail, federated: an `aws_iam_openid_connect_provider` (`url`, `client_id_list`; skip it if the account already has one for this issuer) and an `aws_iam_role` with `assume_role_policy` and an `aws_iam_role_policy` (`role_policy_name`, `role_policy`: least privilege on resources tagged for this organisation).",
				Attributes: map[string]schema.Attribute{
					"oidc_provider_url": cs("The issuer URL."), "oidc_client_ids": cl("The audience: `[\"sts.amazonaws.com\"]`."), "oidc_provider_arn": cs("The OIDC provider's ARN in your account."),
					"role_name": cs("The role's name (Unrent assumes exactly this role)."), "role_arn": cs("The role's ARN."), "assume_role_policy": cs("JSON: trusts only this connection's subject and audience."),
					"role_policy_name": cs("The inline policy's name."), "role_policy": cs("JSON: the permissions Unrent uses."), "tags": cm("Tags to put on the role and the OIDC provider."),
				},
			},
			"gcp": schema.SingleNestedAttribute{
				Computed: true, PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Google Cloud, federated: a `google_iam_workload_identity_pool`, a `google_iam_workload_identity_pool_provider` (`issuer_uri`, `attribute_mapping`, `attribute_condition`), a `google_project_iam_custom_role` (`role_id`, `permissions`) and a `google_project_iam_member` for `member`.",
				Attributes: map[string]schema.Attribute{
					"workload_identity_pool_id": cs("The pool id."), "workload_identity_pool_provider_id": cs("The OIDC provider id in the pool."), "issuer_uri": cs("The issuer URL."),
					"attribute_mapping": cm("`google.subject = assertion.sub`."), "attribute_condition": cs("Only this connection's subject."), "role_id": cs("The custom role's id."),
					"permissions": cl("Exactly the Compute Engine permissions Unrent calls."), "member": cs("The federated principal to grant the role to."),
				},
			},
			"azure": schema.SingleNestedAttribute{
				Computed: true, PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Azure, federated: an `azurerm_user_assigned_identity` (`identity_name`), an `azurerm_federated_identity_credential` (`issuer`, `subject`, `audience`) and an `azurerm_role_assignment` on the resource group per `role_definition_ids` (Virtual Machine Contributor, Network Contributor). Pass the identity's `client_id` to `unrent_cloud_connection_verification`.",
				Attributes: map[string]schema.Attribute{
					"identity_name": cs("The managed identity's name."), "issuer": cs("The issuer URL."), "subject": cs("This connection's subject."), "audience": cs("`api://AzureADTokenExchange`."),
					"role_definition_ids": cl("Built-in role ids to assign on the resource group."),
				},
			},
		},
	}
}

func (r *cloudConnectionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m cloudConnectionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !known(m.Provider) {
		return
	}
	p := m.Provider.ValueString()
	kinds := cloudConnectionCredentials(p)
	cred := kinds[0]
	if known(m.Credential) {
		cred = m.Credential.ValueString()
		if !slices.Contains(kinds, cred) {
			resp.Diagnostics.AddAttributeError(path.Root("credential"), "Credential not offered", fmt.Sprintf("%s connects with %v.", p, kinds))
			return
		}
	}
	need := func(a string, v attr.Value, why string) {
		if v.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root(a), "Missing "+a, why)
		}
	}
	keyNull := m.APIKeyWO.IsNull()
	switch {
	case cred == "federated" && !keyNull:
		resp.Diagnostics.AddAttributeError(path.Root("api_key_wo"), "A federated connection stores no key", "Remove api_key_wo, or set credential = \"stored_key\".")
	case cred != "federated":
		need("api_key_wo", m.APIKeyWO, p+" connects with a key: set api_key_wo.")
		if known(m.APIKeyWO) {
			if re, ok := cloudConnectionKeyRe[p]; ok && !regexpMust(re).MatchString(m.APIKeyWO.ValueString()) {
				resp.Diagnostics.AddAttributeError(path.Root("api_key_wo"), "Not a "+p+" API key", "The key does not have the shape of a "+p+" API key (its value is not shown).")
			}
			if l := len(m.APIKeyWO.ValueString()); cred == "stored_key" && (l < 16 || l > 8192) {
				resp.Diagnostics.AddAttributeError(path.Root("api_key_wo"), "Not a stored key", "A stored key is 16 to 8192 characters.")
			}
		}
	}
	switch p {
	case "scaleway":
		need("project_id", m.ProjectID, "Scaleway servers are created in a Project: set project_id.")
	case "aws", "lightsail":
		need("regions", m.Regions, "Set 1 to 4 regions.")
		if cred == "federated" {
			need("account_id", m.AccountID, "A federated AWS connection names its account: set account_id.")
		}
	case "gcp":
		need("project_id", m.ProjectID, "Set the Google Cloud project id.")
		if cred == "federated" {
			need("project_number", m.ProjectNumber, "A federated Google Cloud connection needs the project number.")
		}
	case "azure":
		need("tenant_id", m.TenantID, "Set the Azure tenant id.")
		need("subscription_id", m.SubscriptionID, "Set the Azure subscription id.")
		need("resource_group", m.ResourceGroup, "Set the resource group servers are created in.")
		if cred == "stored_key" {
			need("client_id", m.ClientID, "A stored Azure key belongs to an app registration: set its client_id.")
		}
	}
}

func (r *cloudConnectionResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan cloudConnectionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Credential.IsUnknown() && known(plan.Provider) && req.State.Raw.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("credential"), cloudConnectionCredentials(plan.Provider.ValueString())[0])...)
	}
	if !req.State.Raw.IsNull() && len(resp.RequiresReplace) > 0 {
		resp.Diagnostics.AddWarning("A new cloud connection", "This change connects the account again under a new id: every unrent_server that uses this connection is replaced too, and deleting each of them waits for an approver's passkey. Only the name changes in place.")
	}
}

func (r *cloudConnectionResource) set(ctx context.Context, m *cloudConnectionModel, c *cloudConnectionAPI, diags *diag.Diagnostics) {
	m.ID = types.StringValue(c.ID)
	m.Provider = types.StringValue(c.Provider)
	m.Name = types.StringValue(c.Name)
	m.Credential = types.StringValue(c.Credential)
	m.APIKeyLast4 = types.StringValue(c.Last4)
	m.Status = types.StringValue(c.Status)
	m.APIKeyWO = types.StringNull()
	a := c.Account
	for _, f := range []struct {
		dst *types.String
		v   *string
	}{{&m.AccountID, a.AccountID}, {&m.ProjectNumber, a.ProjectNumber}, {&m.TenantID, a.TenantID}, {&m.SubscriptionID, a.SubscriptionID}, {&m.ResourceGroup, a.ResourceGroup}} {
		if f.v != nil {
			*f.dst = types.StringValue(*f.v)
		}
	}
	if a.ProjectID != nil {
		m.ProjectID = types.StringValue(*a.ProjectID) // Google Cloud; Scaleway's stays the configuration's (inside the key)
	}
	if a.Regions != nil {
		l, d := types.ListValueFrom(ctx, types.StringType, a.Regions)
		diags.Append(d...)
		m.Regions = l
	}
	m.OIDCIssuer, m.OIDCSubject = types.StringValue(""), types.StringValue("")
	m.AWS, m.GCP, m.Azure = types.ObjectNull(cloudConnectionAWSType), types.ObjectNull(cloudConnectionGCPType), types.ObjectNull(cloudConnectionAzureType)
	if c.Setup == nil {
		return
	}
	m.OIDCIssuer, m.OIDCSubject = types.StringValue(c.Setup.Issuer), types.StringValue(c.Setup.Subject)
	t := c.Setup.Terraform
	if t == nil {
		return
	}
	list := func(v []string) types.List {
		l, d := types.ListValueFrom(ctx, types.StringType, v)
		diags.Append(d...)
		return l
	}
	smap := func(v map[string]string) types.Map {
		x, d := types.MapValueFrom(ctx, types.StringType, v)
		diags.Append(d...)
		return x
	}
	obj := func(t map[string]attr.Type, v map[string]attr.Value) types.Object {
		o, d := types.ObjectValue(t, v)
		diags.Append(d...)
		return o
	}
	switch c.Provider {
	case "aws", "lightsail":
		m.AWS = obj(cloudConnectionAWSType, map[string]attr.Value{
			"oidc_provider_url": types.StringValue(t.OIDCProviderURL), "oidc_client_ids": list(t.OIDCClientIDs), "oidc_provider_arn": nullStr(t.OIDCProviderARN),
			"role_name": types.StringValue(t.RoleName), "role_arn": nullStr(t.RoleARN), "assume_role_policy": nullStr(t.AssumeRole),
			"role_policy_name": types.StringValue(t.RolePolicyName), "role_policy": types.StringValue(t.RolePolicy), "tags": smap(t.Tags),
		})
	case "gcp":
		m.GCP = obj(cloudConnectionGCPType, map[string]attr.Value{
			"workload_identity_pool_id": types.StringValue(t.PoolID), "workload_identity_pool_provider_id": types.StringValue(t.PoolProviderID), "issuer_uri": types.StringValue(t.IssuerURI),
			"attribute_mapping": smap(t.AttributeMapping), "attribute_condition": types.StringValue(t.AttributeCondition), "role_id": types.StringValue(t.RoleID),
			"permissions": list(t.Permissions), "member": nullStr(t.Member),
		})
	case "azure":
		m.Azure = obj(cloudConnectionAzureType, map[string]attr.Value{
			"identity_name": types.StringValue(t.IdentityName), "issuer": types.StringValue(t.Issuer), "subject": types.StringValue(t.Subject), "audience": types.StringValue(t.Audience),
			"role_definition_ids": list(t.RoleDefinitionIDs),
		})
	}
}

func (r *cloudConnectionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m cloudConnectionModel
	var key types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("api_key_wo"), &key)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"provider": m.Provider.ValueString(), "name": m.Name.ValueString(), "credential": m.Credential.ValueString()}
	if known(key) {
		body["token"] = key.ValueString()
	}
	for k, v := range map[string]types.String{"project_id": m.ProjectID, "account_id": m.AccountID, "project_number": m.ProjectNumber, "tenant_id": m.TenantID, "subscription_id": m.SubscriptionID, "resource_group": m.ResourceGroup, "client_id": m.ClientID} {
		if known(v) {
			body[k] = v.ValueString()
		}
	}
	if known(m.Regions) {
		var regions []string
		resp.Diagnostics.Append(m.Regions.ElementsAs(ctx, &regions, false)...)
		body["regions"] = regions
	}
	var out cloudConnectionOut
	if _, err := r.c.Do(ctx, client.OpCreateCloudConnection, nil, body, &out); err != nil {
		fail(&resp.Diagnostics, "Connecting the cloud account failed", err)
		return
	}
	r.set(ctx, &m, &out.Connection, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if out.Connection.Status == "pending" {
		resp.Diagnostics.AddWarning("The connection waits for its trust", fmt.Sprintf("%s is connected without a key: create the trust in aws, gcp or azure of %s with your cloud's own provider, then verify it with unrent_cloud_connection_verification. Until then no server can be created through it.", out.Connection.ID, out.Connection.Name))
	}
}

func (r *cloudConnectionResource) read(ctx context.Context, id string) (*cloudConnectionAPI, error) {
	var out cloudConnectionOut
	if err := r.c.Get(ctx, client.OpGetCloudConnection, client.Params{"cloudconnection": id}, nil, &out); err != nil {
		return nil, err
	}
	return &out.Connection, nil
}

func (r *cloudConnectionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m cloudConnectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := r.read(ctx, m.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the cloud connection failed", err)
		return
	}
	r.set(ctx, &m, c, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *cloudConnectionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st cloudConnectionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out cloudConnectionOut
	if _, err := r.c.Do(ctx, client.OpUpdateCloudConnection, client.Params{"cloudconnection": st.ID.ValueString()}, map[string]any{"name": m.Name.ValueString()}, &out); err != nil {
		fail(&resp.Diagnostics, "Renaming the cloud connection failed", err)
		return
	}
	r.set(ctx, &m, &out.Connection, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *cloudConnectionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m cloudConnectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteCloudConnection, client.Params{"cloudconnection": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Removing the cloud connection failed", err)
	}
}

func (r *cloudConnectionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !cloudConnectionIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected pcn_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
