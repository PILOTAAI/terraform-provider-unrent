package provider

// P22 phase B (docs/terraform-v2.md §3.B): a domain's route rules, from GET/PUT /domains/{host}/rules. The rules are
// one object on the server, replaced whole by every PUT, so this resource owns all of them for its host.
//
// The basic auth password is write-only (Terraform/OpenTofu ≥ 1.11): sealed here, on the machine that runs the plan,
// to each server of the domain's service (the recipients GET …/rules lists), never in the plan or the state. Because
// a PUT replaces the whole set, every create and update seals the password from the configuration again. When the
// service's servers change (a placement added or moved), the password is no longer sealed to every one of them (the
// ingress leaves the route out there rather than serve it open): the plan shows basic_auth_sealed_for changing and
// the apply seals it again.

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type domainRulesResource struct{ base }

func newDomainRulesResource() resource.Resource { return &domainRulesResource{} }

type redirectModel struct {
	Path      types.String `tfsdk:"path"`
	To        types.String `tfsdk:"to"`
	Status    types.Int64  `tfsdk:"status"`
	AppendURI types.Bool   `tfsdk:"append_uri"`
}

type forwardAuthModel struct {
	Service     types.String `tfsdk:"service"`
	Port        types.Int64  `tfsdk:"port"`
	URI         types.String `tfsdk:"uri"`
	CopyHeaders []string     `tfsdk:"copy_headers"`
}

type rateLimitModel struct {
	Requests      types.Int64 `tfsdk:"requests"`
	WindowSeconds types.Int64 `tfsdk:"window_seconds"`
	Burst         types.Int64 `tfsdk:"burst"`
}

type domainRulesModel struct {
	ID                types.String      `tfsdk:"id"`
	Host              types.String      `tfsdk:"host"`
	RedirectTo        types.String      `tfsdk:"redirect_to"`
	Redirects         []redirectModel   `tfsdk:"redirects"`
	SetHeaders        map[string]string `tfsdk:"set_headers"`
	DeleteHeaders     []string          `tfsdk:"delete_headers"`
	BasicAuthUsername types.String      `tfsdk:"basic_auth_username"`
	BasicAuthPassword types.String      `tfsdk:"basic_auth_password_wo"`
	BasicAuthVersion  types.String      `tfsdk:"basic_auth_version"`
	BasicAuthSealed   types.List        `tfsdk:"basic_auth_sealed_for"`
	ForwardAuth       *forwardAuthModel `tfsdk:"forward_auth"`
	RateLimit         *rateLimitModel   `tfsdk:"rate_limit"`
	Via               types.String      `tfsdk:"via"`
	Servers           types.List        `tfsdk:"servers"`
}

// domainRulesAPI is GET /domains/{host}/rules (the DomainRules component).
type domainRulesAPI struct {
	Host    string `json:"host"`
	Env     string `json:"env"`
	Service string `json:"service"`
	Rules   struct {
		RedirectTo string `json:"redirect_to"`
		Redirects  []struct {
			Path      string `json:"path"`
			To        string `json:"to"`
			Status    int64  `json:"status"`
			AppendURI bool   `json:"append_uri"`
		} `json:"redirects"`
		Headers *struct {
			Set    map[string]string `json:"set"`
			Delete []string          `json:"delete"`
		} `json:"headers"`
		BasicAuth *struct {
			Username  string   `json:"username"`
			SealedFor []string `json:"sealed_for"`
		} `json:"basic_auth"`
		ForwardAuth *struct {
			App         string   `json:"app"`
			Port        int64    `json:"port"`
			URI         string   `json:"uri"`
			CopyHeaders []string `json:"copy_headers"`
		} `json:"forward_auth"`
		RateLimit *struct {
			Requests      int64 `json:"requests"`
			WindowSeconds int64 `json:"window_seconds"`
			Burst         int64 `json:"burst"`
		} `json:"rate_limit"`
	} `json:"rules"`
	Via     string `json:"via"`
	Servers []struct {
		AgentID              string          `json:"agent_id"`
		Recipient            *string         `json:"recipient"`
		RecipientAttestation json.RawMessage `json:"recipient_attestation"` // docs/agent-keys.md §8.1
	} `json:"servers"`
}

var headerNameRe = regexpMust(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)

func (r *domainRulesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain_rules"
}

func (r *domainRulesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	header := stringvalidator.RegexMatches(headerNameRe, "a header name: letters, digits and -")
	resp.Schema = schema.Schema{
		MarkdownDescription: "The route rules of one `unrent_domain`: redirects, response headers, basic auth, forward auth, a rate limit, and whether it arrives directly or through the server's Cloudflare Tunnel. The rules are replaced whole on every change, so this resource owns all of them for its host (rules set in the console show as drift). The basic auth password is write-only: sealed on this machine to each server of the domain's service, never in the plan or the state. Destroying the resource removes every rule; the domain stays." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"host": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, MarkdownDescription: "The domain (e.g. `unrent_domain.app.host`).", Validators: []validator.String{stringvalidator.RegexMatches(hostRe, "a lower-case domain name such as app.example.com, or *.example.com")}},
			"redirect_to": schema.StringAttribute{Optional: true, MarkdownDescription: "Redirect every request to another domain of the same service (e.g. `www` to the apex). A host that redirects everything has no other rules.",
				Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`), "a domain name"), stringvalidator.ConflictsWith(path.MatchRoot("redirects"), path.MatchRoot("basic_auth_username"), path.MatchRoot("forward_auth"), path.MatchRoot("rate_limit"))}},
			"redirects": schema.ListNestedAttribute{
				Optional: true, MarkdownDescription: "Redirects by path (at most 50), in order.", Validators: []validator.List{listvalidator.SizeBetween(1, 50)},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"path":       schema.StringAttribute{Required: true, MarkdownDescription: "An exact path, or a prefix ending in `*`.", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^/`), "a path starting with /")}},
					"to":         schema.StringAttribute{Required: true, MarkdownDescription: "A path or an http(s) URL."},
					"status":     schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(308), Validators: []validator.Int64{int64validator.OneOf(301, 302, 307, 308)}},
					"append_uri": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "Append the rest of the request path (a prefix rule)."},
				}},
			},
			"set_headers":    schema.MapAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Response headers to set (at most 20).", Validators: []validator.Map{mapvalidator.SizeBetween(1, 20), mapvalidator.KeysAre(header)}},
			"delete_headers": schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Response headers to remove (at most 20).", Validators: []validator.List{listvalidator.SizeBetween(1, 20), listvalidator.ValueStringsAre(header)}},
			"basic_auth_username": schema.StringAttribute{Optional: true, MarkdownDescription: "Ask for a username and password (`basic_auth_password_wo`) before anything else.",
				Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Za-z0-9._@-]{1,64}$`), "1–64 letters, digits, . _ @ or -"), stringvalidator.AlsoRequires(path.MatchRoot("basic_auth_password_wo"))}},
			"basic_auth_password_wo": schema.StringAttribute{Optional: true, WriteOnly: true, Sensitive: true, MarkdownDescription: "Write-only (Terraform/OpenTofu ≥ 1.11): sealed here to each server of the domain's service, sent with every change of the rules, never stored. Change `basic_auth_version` to send a new password.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 1024), stringvalidator.AlsoRequires(path.MatchRoot("basic_auth_username"))}},
			"basic_auth_version":    schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send `basic_auth_password_wo` again (any other change sends it too)."},
			"basic_auth_sealed_for": schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The servers the password is sealed to (sorted). When the service's servers change, the plan shows this changing and the apply seals the password again."},
			"forward_auth": schema.SingleNestedAttribute{
				Optional: true, MarkdownDescription: "Ask a service of the same environment first: a 2xx answer lets the request through.",
				Attributes: map[string]schema.Attribute{
					"service":      schema.StringAttribute{Required: true, Validators: []validator.String{nameValidator()}},
					"port":         schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 65535)}},
					"uri":          schema.StringAttribute{Required: true, MarkdownDescription: "The path it is asked on, e.g. `/api/verify`.", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^/`), "a path starting with /")}},
					"copy_headers": schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Headers of its answer copied into the request (at most 10).", Validators: []validator.List{listvalidator.SizeBetween(1, 10), listvalidator.ValueStringsAre(header)}},
				},
			},
			"rate_limit": schema.SingleNestedAttribute{
				Optional: true, MarkdownDescription: "Per client address: `requests` per `window_seconds` on average, at most `burst` at once (then 429). Not through a tunnel; every server of the service must support it.",
				Attributes: map[string]schema.Attribute{
					"requests":       schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 100000)}},
					"window_seconds": schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 3600)}},
					"burst":          schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 100000)}},
				},
			},
			"via":     schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("direct"), MarkdownDescription: "`direct`, or `tunnel` through the server's Cloudflare Tunnel.", Validators: []validator.String{stringvalidator.OneOf("direct", "tunnel")}},
			"servers": schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The servers of the domain's service (sorted): what the password is sealed to."},
		},
	}
}

func sortedList(v []string) types.List {
	s := append([]string{}, v...)
	sort.Strings(s)
	return listOfStrings(s)
}

func listOfStrings(v []string) types.List {
	l, _ := types.ListValueFrom(context.Background(), types.StringType, v)
	return l
}

func (r *domainRulesResource) read(ctx context.Context, host string) (*domainRulesAPI, error) {
	var out domainRulesAPI
	if err := r.c.Get(ctx, client.OpGetDomainRules, client.Params{"host": host}, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *domainRulesResource) set(m *domainRulesModel, a *domainRulesAPI) {
	m.ID = types.StringValue(a.Host)
	m.Host = types.StringValue(a.Host)
	m.RedirectTo = types.StringNull()
	if a.Rules.RedirectTo != "" {
		m.RedirectTo = types.StringValue(a.Rules.RedirectTo)
	}
	m.Redirects = nil
	for _, x := range a.Rules.Redirects {
		st := x.Status
		if st == 0 {
			st = 308
		}
		m.Redirects = append(m.Redirects, redirectModel{Path: types.StringValue(x.Path), To: types.StringValue(x.To), Status: types.Int64Value(st), AppendURI: types.BoolValue(x.AppendURI)})
	}
	m.SetHeaders, m.DeleteHeaders = nil, nil
	if h := a.Rules.Headers; h != nil {
		if len(h.Set) > 0 {
			m.SetHeaders = h.Set
		}
		if len(h.Delete) > 0 {
			m.DeleteHeaders = h.Delete
		}
	}
	m.BasicAuthUsername = types.StringNull()
	m.BasicAuthSealed = listOfStrings([]string{})
	if b := a.Rules.BasicAuth; b != nil {
		m.BasicAuthUsername = types.StringValue(b.Username)
		m.BasicAuthSealed = sortedList(b.SealedFor)
	}
	m.ForwardAuth = nil
	if f := a.Rules.ForwardAuth; f != nil {
		m.ForwardAuth = &forwardAuthModel{Service: types.StringValue(f.App), Port: types.Int64Value(f.Port), URI: types.StringValue(f.URI)}
		if len(f.CopyHeaders) > 0 {
			m.ForwardAuth.CopyHeaders = f.CopyHeaders
		}
	}
	m.RateLimit = nil
	if l := a.Rules.RateLimit; l != nil {
		m.RateLimit = &rateLimitModel{Requests: types.Int64Value(l.Requests), WindowSeconds: types.Int64Value(l.WindowSeconds), Burst: types.Int64Value(l.Burst)}
	}
	m.Via = types.StringValue("direct")
	if a.Via == "tunnel" {
		m.Via = types.StringValue("tunnel")
	}
	ids := make([]string, 0, len(a.Servers))
	for _, s := range a.Servers {
		ids = append(ids, s.AgentID)
	}
	m.Servers = sortedList(ids)
}

// body is the PUT body: the whole rule set, the password sealed to every server of the service as it is now.
func (r *domainRulesResource) body(ctx context.Context, m *domainRulesModel, password string, trust *sealTrust) (map[string]any, error) {
	b := map[string]any{"via": str(m.Via)}
	if b["via"] == "" {
		b["via"] = "direct"
	}
	if v := str(m.RedirectTo); v != "" {
		b["redirect_to"] = v
	}
	if len(m.Redirects) > 0 {
		rs := make([]any, 0, len(m.Redirects))
		for _, x := range m.Redirects {
			d := map[string]any{"path": x.Path.ValueString(), "to": x.To.ValueString(), "status": x.Status.ValueInt64()}
			if x.Status.IsNull() || x.Status.IsUnknown() {
				d["status"] = 308
			}
			if x.AppendURI.ValueBool() {
				d["append_uri"] = true
			}
			rs = append(rs, d)
		}
		b["redirects"] = rs
	}
	if len(m.SetHeaders) > 0 || len(m.DeleteHeaders) > 0 {
		h := map[string]any{}
		if len(m.SetHeaders) > 0 {
			h["set"] = m.SetHeaders
		}
		if len(m.DeleteHeaders) > 0 {
			h["delete"] = m.DeleteHeaders
		}
		b["headers"] = h
	}
	if f := m.ForwardAuth; f != nil {
		fa := map[string]any{"app": f.Service.ValueString(), "port": f.Port.ValueInt64(), "uri": f.URI.ValueString()}
		if len(f.CopyHeaders) > 0 {
			fa["copy_headers"] = f.CopyHeaders
		}
		b["forward_auth"] = fa
	}
	if l := m.RateLimit; l != nil {
		b["rate_limit"] = map[string]any{"requests": l.Requests.ValueInt64(), "window_seconds": l.WindowSeconds.ValueInt64(), "burst": l.Burst.ValueInt64()}
	}
	if u := str(m.BasicAuthUsername); u != "" {
		if password == "" {
			return nil, errorf("basic_auth_password_wo is empty: write-only values need Terraform or OpenTofu 1.11 or later")
		}
		cur, err := r.read(ctx, m.Host.ValueString())
		if err != nil {
			return nil, err
		}
		var claims []recipientClaim
		for _, s := range cur.Servers {
			if s.Recipient == nil || *s.Recipient == "" {
				return nil, errorf("server %s has no public key yet (is it enrolled?): the password cannot be sealed to it", s.AgentID)
			}
			claims = append(claims, recipientClaim{Agent: s.AgentID, Recipient: *s.Recipient, Attestation: s.RecipientAttestation})
		}
		// docs/agent-keys.md §8.1: every server of the domain's service signed its key, before anything is sealed.
		if err := trust.recipients(claims); err != nil {
			return nil, err
		}
		sealed := map[string]any{}
		for _, s := range cur.Servers {
			ct, err := client.Seal(*s.Recipient, password)
			if err != nil {
				return nil, err
			}
			sealed[s.AgentID] = ct
		}
		if len(sealed) == 0 {
			return nil, errorf("the domain's service runs on no server yet: the password cannot be sealed")
		}
		b["basic_auth"] = map[string]any{"username": u, "password": sealed}
	}
	return b, nil
}

// put sends the rules and waits for the route tables (a held job waits for its approval in the client).
func (r *domainRulesResource) put(ctx context.Context, host string, body map[string]any) error {
	var out struct {
		Jobs []string `json:"jobs"`
	}
	appr, err := r.c.Do(ctx, client.OpSetDomainRules, client.Params{"host": host}, body, &out)
	if err != nil {
		return err
	}
	ids := out.Jobs
	if appr != nil {
		ids = appr.JobIDs()
	}
	return r.c.WaitJobs(ctx, ids)
}

func (r *domainRulesResource) apply(ctx context.Context, plan *domainRulesModel, password types.String, trust *sealTrust) error {
	body, err := r.body(ctx, plan, str(password), trust)
	if err != nil {
		return err
	}
	if err := r.put(ctx, plan.Host.ValueString(), body); err != nil {
		return err
	}
	a, err := r.read(ctx, plan.Host.ValueString())
	if err != nil {
		return err
	}
	// The configuration's values stay as planned; the computed ones come from the server.
	got := *plan
	r.set(&got, a)
	plan.ID, plan.BasicAuthSealed, plan.Servers = got.ID, got.BasicAuthSealed, got.Servers
	if plan.Via.IsNull() || plan.Via.IsUnknown() {
		plan.Via = got.Via
	}
	return nil
}

func (r *domainRulesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m domainRulesModel
	var pw types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("basic_auth_password_wo"), &pw)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new resource has pinned nothing: each server's key is pinned on first use
	err := r.apply(ctx, &m, pw, trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Setting the domain's rules failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *domainRulesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m domainRulesModel
	var pw types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("basic_auth_password_wo"), &pw)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, req.Private)
	err := r.apply(ctx, &m, pw, trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Changing the domain's rules failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *domainRulesResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m domainRulesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	a, err := r.read(ctx, m.Host.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the domain's rules failed", err)
		return
	}
	r.set(&m, a)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ModifyPlan: basic auth whose password is not sealed to exactly the service's servers (they changed) is sealed again.
func (r *domainRulesResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var user types.String
	var sealed, servers types.List
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("basic_auth_username"), &user)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("basic_auth_sealed_for"), &sealed)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("servers"), &servers)...)
	if resp.Diagnostics.HasError() || user.IsNull() || sealed.IsNull() || sealed.IsUnknown() || servers.IsUnknown() || sealed.Equal(servers) {
		return
	}
	resp.Diagnostics.AddWarning("The basic auth password is sealed again",
		"The servers of the domain's service changed since the password was sealed ("+strings.Join(elems(sealed), ", ")+" → "+strings.Join(elems(servers), ", ")+"): the apply seals basic_auth_password_wo to each of them. Until then the route is left out on a server it is not sealed to.")
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("basic_auth_sealed_for"), types.ListUnknown(types.StringType))...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("servers"), types.ListUnknown(types.StringType))...)
}

func elems(l types.List) []string {
	var out []string
	for _, v := range l.Elements() {
		if s, ok := v.(types.String); ok {
			out = append(out, s.ValueString())
		}
	}
	if len(out) == 0 {
		return []string{"none"}
	}
	return out
}

// Delete removes every rule (an empty set); the domain itself is unrent_domain's.
func (r *domainRulesResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m domainRulesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.put(ctx, m.Host.ValueString(), map[string]any{})
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Removing the domain's rules failed", err)
	}
}

func (r *domainRulesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !hostRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected the domain name, e.g. app.example.com")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("host"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
