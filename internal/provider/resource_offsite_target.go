package provider

// P22 C (docs/terraform-v2.md §3.C): an SFTP or WebDAV destination of a server (docs/data.md), where the server copies
// a database's or volume's backups as replicas (already encrypted to the backup recipient: the API refuses a
// destination on a server that does not hold it yet). Its password is write-only: sealed on this machine to that server,
// never in the plan or the state. For SFTP key login the server makes the key and only its public half comes back
// (`public_key`): add it to the account's authorized_keys. Every change and the delete are policy jobs: the provider
// prints the approval page and waits for an approver's passkey.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	offsiteHostKeyRe = regexpMust(`^(ssh-ed25519|ecdsa-sha2-nistp256|ecdsa-sha2-nistp384|ecdsa-sha2-nistp521|rsa-sha2-256|rsa-sha2-512|ssh-rsa) [A-Za-z0-9+/=]{20,1000}( [ -~]{0,128})?$`)
	offsiteURLRe     = regexpMust(`^https://[A-Za-z0-9.-]{1,253}(:[0-9]{1,5})?(/[A-Za-z0-9._~%-]+){0,16}$`)
)

// offsiteTargetAPI is one destination of GET /offsite-targets (the OffsiteTarget component).
type offsiteTargetAPI struct {
	AgentID            string   `json:"agent_id"`
	ID                 string   `json:"id"`
	Protocol           string   `json:"protocol"`
	Host               *string  `json:"host"`
	Port               *int64   `json:"port"`
	User               string   `json:"user"`
	Path               *string  `json:"path"`
	URL                *string  `json:"url"`
	HostKeyFingerprint *string  `json:"host_key_fingerprint"`
	PublicKey          *string  `json:"public_key"`
	State              string   `json:"state"`
	Error              *string  `json:"error"`
	UsedBy             []string `json:"used_by"`
}

type offsiteTargetResource struct{ base }

func newOffsiteTargetResource() resource.Resource { return &offsiteTargetResource{} }

type offsiteTargetModel struct {
	ID                 types.String `tfsdk:"id"`
	ServerID           types.String `tfsdk:"server_id"`
	TargetID           types.String `tfsdk:"target_id"`
	Protocol           types.String `tfsdk:"protocol"`
	User               types.String `tfsdk:"user"`
	Host               types.String `tfsdk:"host"`
	Port               types.Int64  `tfsdk:"port"`
	Path               types.String `tfsdk:"path"`
	HostKey            types.String `tfsdk:"host_key"`
	Auth               types.String `tfsdk:"auth"`
	URL                types.String `tfsdk:"url"`
	PasswordWO         types.String `tfsdk:"password_wo"`
	CredentialsVersion types.String `tfsdk:"credentials_version"`
	State              types.String `tfsdk:"state"`
	HostKeyFingerprint types.String `tfsdk:"host_key_fingerprint"`
	PublicKey          types.String `tfsdk:"public_key"`
	UsedBy             types.List   `tfsdk:"used_by"`
}

func (r *offsiteTargetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_offsite_target"
}

func (r *offsiteTargetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An SFTP or WebDAV destination of a server: backups of its databases and volumes are copied there as replicas (`backup_replicas` of `unrent_database`, `replicas` of `unrent_volume`) and verified every minute. Backups are encrypted to the organisation's backup recipient before they leave the server, so the server must hold it first (`unrent_backup_encryption`; depend on it). The password is write-only: sealed here to the server, never in the plan or the state. SFTP pins the host key; with `auth = \"key\"` the server makes a key and `public_key` shows its public half to add to the account's authorized_keys (the server keeps the same key across changes). Every change and the delete are policy jobs: the provider prints the approval page and waits for an approver's passkey. After a change the server tests the destination; `state` shows the result (a key login fails its test until the key is added). Needs an org admin." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id":        schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"server_id": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{agentValidator()}},
			"target_id": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The destination's name on the server (what replicas refer to).",
				Validators: []validator.String{stringvalidator.RegexMatches(storageRe, "lower-case letters, digits, - and _"), stringvalidator.NoneOf("local")}},
			"protocol": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf("sftp", "webdav")}},
			"user":     schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Za-z0-9._@+-]{1,64}$`), "letters, digits and . _ @ + -")}},
			"host":     schema.StringAttribute{Optional: true, MarkdownDescription: "SFTP: the server name or address.", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`), "a host name or address")}},
			"port": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, MarkdownDescription: "SFTP: the port (22 when unset).",
				Validators: []validator.Int64{int64validator.Between(1, 65535)}},
			"path":     schema.StringAttribute{Optional: true, MarkdownDescription: "SFTP: the folder, e.g. `backups`.", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^/?[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+){0,15}/?$`), "folders of letters, digits, . _ -")}},
			"host_key": schema.StringAttribute{Optional: true, MarkdownDescription: "SFTP: the host's public key line, e.g. from `ssh-keyscan -t ed25519 <host>` (pinned; the server reports its fingerprint as `host_key_fingerprint`).", Validators: []validator.String{stringvalidator.RegexMatches(offsiteHostKeyRe, "a public host key line such as ssh-ed25519 AAAA…")}},
			"auth":     schema.StringAttribute{Optional: true, MarkdownDescription: "SFTP: `key` (the server makes one; the default) or `password`.", Validators: []validator.String{stringvalidator.OneOf("key", "password")}},
			"url":      schema.StringAttribute{Optional: true, MarkdownDescription: "WebDAV: the `https://` folder, without a trailing slash.", Validators: []validator.String{stringvalidator.RegexMatches(offsiteURLRe, "an https:// WebDAV folder without a trailing slash")}},
			"password_wo": schema.StringAttribute{
				Optional: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The password (write-only, Terraform/OpenTofu ≥ 1.11): WebDAV, or SFTP with `auth = \"password\"`. Sealed to the server, never stored; sent with every change.",
			},
			"credentials_version":  schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send a new `password_wo` (any other change sends it too)."},
			"state":                schema.StringAttribute{Computed: true, MarkdownDescription: "testing, ok, failed, untested, set_failed, …"},
			"host_key_fingerprint": schema.StringAttribute{Computed: true},
			"public_key":           schema.StringAttribute{Computed: true, MarkdownDescription: "SFTP key login: the public key the server made. Add it to the account's authorized_keys."},
			"used_by":              schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "What copies its backups here (`<env>/<database>` or `<env>/volume <name>`)."},
		},
	}
}

func (r *offsiteTargetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m offsiteTargetModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Protocol.IsUnknown() || m.Protocol.IsNull() {
		return
	}
	set := func(v interface{ IsNull() bool }) bool { return !v.IsNull() }
	pw := set(m.PasswordWO)
	switch m.Protocol.ValueString() {
	case "sftp":
		if !set(m.Host) || !set(m.HostKey) {
			resp.Diagnostics.AddError("SFTP needs host and host_key", "Set host and the host's public key line (ssh-keyscan -t ed25519 <host>), which the server pins.")
		}
		if set(m.URL) {
			resp.Diagnostics.AddAttributeError(path.Root("url"), "url is for WebDAV", "An SFTP destination takes host, port and path.")
		}
		if m.Auth.ValueString() == "password" && !pw && !m.PasswordWO.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("password_wo"), "A password is required", "auth = \"password\" needs password_wo.")
		}
		if m.Auth.ValueString() != "password" && pw {
			resp.Diagnostics.AddAttributeError(path.Root("password_wo"), "No password with a key login", "auth is key (the server makes the key): set auth = \"password\" to log in with password_wo.")
		}
	case "webdav":
		if !set(m.URL) {
			resp.Diagnostics.AddAttributeError(path.Root("url"), "WebDAV needs url", "Set the https:// folder.")
		}
		if !pw && !m.PasswordWO.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("password_wo"), "A password is required", "A WebDAV destination needs password_wo.")
		}
		for name, v := range map[string]interface{ IsNull() bool }{"host": m.Host, "port": m.Port, "path": m.Path, "host_key": m.HostKey, "auth": m.Auth} {
			if set(v) {
				resp.Diagnostics.AddAttributeError(path.Root(name), name+" is for SFTP", "A WebDAV destination takes url, user and password_wo.")
			}
		}
	}
}

func (r *offsiteTargetResource) find(ctx context.Context, agent, id string) (*offsiteTargetAPI, error) {
	var out struct {
		Targets []offsiteTargetAPI `json:"targets"`
	}
	if err := r.c.Get(ctx, client.OpListOffsiteTargets, nil, nil, &out); err != nil {
		return nil, err
	}
	for i := range out.Targets {
		if out.Targets[i].AgentID == agent && out.Targets[i].ID == id {
			return &out.Targets[i], nil
		}
	}
	return nil, nil
}

// set fills what the API reports; the host key line and the login method are only sent (it reports the fingerprint).
func (r *offsiteTargetResource) set(m *offsiteTargetModel, t *offsiteTargetAPI) {
	m.ID = types.StringValue(t.AgentID + "/" + t.ID)
	m.ServerID = types.StringValue(t.AgentID)
	m.TargetID = types.StringValue(t.ID)
	m.Protocol = types.StringValue(t.Protocol)
	m.User = types.StringValue(t.User)
	m.Host = nullStr(t.Host)
	m.Port = types.Int64Null()
	if t.Port != nil {
		m.Port = types.Int64Value(*t.Port)
	}
	m.Path = keep(m.Path, t.Path)
	m.URL = nullStr(t.URL)
	m.State = types.StringValue(t.State)
	m.HostKeyFingerprint = nullStr(t.HostKeyFingerprint)
	m.PublicKey = nullStr(t.PublicKey)
	m.UsedBy = stringList(append([]string{}, t.UsedBy...))
	m.PasswordWO = types.StringNull()
}

func (r *offsiteTargetResource) put(ctx context.Context, m *offsiteTargetModel, password string, trust *sealTrust) error {
	b := map[string]any{"agent_id": m.ServerID.ValueString(), "id": m.TargetID.ValueString(), "protocol": m.Protocol.ValueString(), "user": m.User.ValueString()}
	if m.Protocol.ValueString() == "sftp" {
		b["host"], b["host_key"] = m.Host.ValueString(), m.HostKey.ValueString()
		b["auth"] = "key"
		if s := str(m.Auth); s != "" {
			b["auth"] = s
		}
		if !m.Port.IsNull() && !m.Port.IsUnknown() {
			b["port"] = m.Port.ValueInt64()
		}
		if s := str(m.Path); s != "" {
			b["path"] = s
		}
	} else {
		b["url"] = m.URL.ValueString()
	}
	if password != "" {
		recipient, err := serverRecipient(ctx, r.c, trust, m.ServerID.ValueString()) // docs/agent-keys.md §8.1
		if err != nil {
			return err
		}
		ct, err := client.Seal(recipient, password)
		if err != nil {
			return err
		}
		b["sealed"] = map[string]any{"password": ct}
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpPutOffsiteTarget, nil, b, &out)
	if err != nil {
		return err
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		return err
	}
	t, err := r.find(ctx, m.ServerID.ValueString(), m.TargetID.ValueString())
	if err != nil {
		return err
	}
	if t == nil {
		return errorf("the destination %s is not listed after its job", m.TargetID.ValueString())
	}
	r.set(m, t)
	return nil
}

func (r *offsiteTargetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m offsiteTargetModel
	var pw types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo"), &pw)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new resource has pinned nothing: the server's key is pinned on first use
	err := r.put(ctx, &m, str(pw), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Setting the off-site target failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *offsiteTargetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m offsiteTargetModel
	var pw types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo"), &pw)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Every change sends the password again: the API keeps no clear password to re-seal (and must not).
	trust := newSealTrust(ctx, r.c, req.Private)
	err := r.put(ctx, &m, str(pw), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Changing the off-site target failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *offsiteTargetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m offsiteTargetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	t, err := r.find(ctx, m.ServerID.ValueString(), m.TargetID.ValueString())
	if err != nil {
		fail(&resp.Diagnostics, "Reading off-site targets failed", err)
		return
	}
	if t == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	r.set(&m, t)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *offsiteTargetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m offsiteTargetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpDeleteOffsiteTarget, client.Params{"agent": m.ServerID.ValueString(), "storage": m.TargetID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Removing the off-site target failed", err)
		return
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		fail(&resp.Diagnostics, "Removing the off-site target failed on its server", err)
	}
}

func (r *offsiteTargetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<server_id>/<target_id>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("target_id"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
