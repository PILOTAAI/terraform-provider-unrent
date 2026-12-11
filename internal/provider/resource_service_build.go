package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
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

// unrent_service_build (P22 phase B, docs/terraform-v2.md §3.B): a repository service's build secrets — the ones this
// configuration owns. Watch paths belong to unrent_service (watch_paths, setServiceSpec's watch). A build secret is write-only: sealed on this machine to every
// server of the organisation (as the console does; the one that builds opens it), never in the plan, the state or a
// log, and sent again when build_secrets_version changes. Build secrets set elsewhere are left alone. Nothing here is
// a job: a secret travels with the service's next build.

type serviceBuildResource struct{ base }

func newServiceBuildResource() resource.Resource { return &serviceBuildResource{} }

var buildSecretRe = regexpMust(`^[A-Z][A-Z0-9_]{0,63}$`)

type serviceBuildModel struct {
	ID                  types.String `tfsdk:"id"`
	Environment         types.String `tfsdk:"environment"`
	Service             types.String `tfsdk:"service"`
	BuildSecretsWO      types.Map    `tfsdk:"build_secrets_wo"`
	BuildSecretsVersion types.String `tfsdk:"build_secrets_version"`
	BuildSecretNames    types.List   `tfsdk:"build_secret_names"`
	BuildsOn            types.String `tfsdk:"builds_on"`
}

// serviceBuildAPI is getServiceBuild's answer (ServiceBuild): names and servers, never a value.
type serviceBuildAPI struct {
	BuildSecrets []struct {
		Name    string   `json:"name"`
		Servers []string `json:"servers"`
	} `json:"build_secrets"`
	BuildsOn      *string `json:"builds_on"`
	BuildsOnError *string `json:"builds_on_error"`
}

// buildOwned is the private state: the build secrets this resource set (names only).
type buildOwned struct {
	Secrets []string `json:"secrets"`
}

func loadBuildOwned(ctx context.Context, p privateState) (buildOwned, bool) {
	var o buildOwned
	b, _ := p.GetKey(ctx, "build")
	if b == nil {
		return o, false
	}
	_ = json.Unmarshal(b, &o)
	return o, true
}

func (r *serviceBuildResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_build"
}

func (r *serviceBuildResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The build secrets of a repository service that this configuration owns (BuildKit `--secret`, read in the Dockerfile with `RUN --mount=type=secret,id=<NAME>`; never in the image). Build secrets are write-only: sealed on this machine to every server of the organisation before they are sent, never in the plan or the state; bump `build_secrets_version` to send new values. Build secrets set elsewhere are left alone. Nothing here waits for an approval: a secret travels with the service's next build. The service's watch paths are `unrent_service`'s `watch_paths`." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"service":     schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{nameValidator()}, MarkdownDescription: "A repository service (an image service has no build)."},
			"build_secrets_wo": schema.MapAttribute{
				Optional: true, WriteOnly: true, Sensitive: true, ElementType: types.StringType,
				MarkdownDescription: "Build secret values by name (write-only, Terraform/OpenTofu ≥ 1.11). Sent when the names change or `build_secrets_version` changes.",
				Validators:          []validator.Map{mapvalidator.SizeAtMost(50), mapvalidator.KeysAre(stringvalidator.RegexMatches(buildSecretRe, "upper-case letters, digits and _, such as NPM_TOKEN"))},
			},
			"build_secrets_version": schema.StringAttribute{Optional: true, MarkdownDescription: "Change it (e.g. a date or a counter) to send `build_secrets_wo` again. A managed secret deleted elsewhere, or not sealed to a server added since, shows as a change here."},
			"build_secret_names":    schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Every build secret the service has (names only)."},
			"builds_on":             schema.StringAttribute{Computed: true, MarkdownDescription: "The server the next build runs on (a builder server or the service's own); null when the next build cannot run."},
		},
	}
}

func (r *serviceBuildResource) params(m *serviceBuildModel) client.Params {
	return client.Params{"env": m.Environment.ValueString(), "name": m.Service.ValueString()}
}

// recipients are the servers a build secret is sealed to: every server of the organisation (listStorageTargets lists
// each with its public key). A token that cannot list servers (a CI token) seals to the service's own server. Each is
// returned only once trust has checked that its server signed it (recipient_attestation, docs/agent-keys.md §8.1).
func (r *serviceBuildResource) recipients(ctx context.Context, m *serviceBuildModel, trust *sealTrust) (map[string]string, error) {
	servers, err := storageServers(ctx, r.c)
	var ae *client.Error
	if errors.As(err, &ae) && ae.Status == http.StatusForbidden {
		var svc serviceRecipientAPI
		if err := r.c.Get(ctx, client.OpGetService, r.params(m), nil, &svc); err != nil {
			return nil, err
		}
		if svc.Recipient == nil || *svc.Recipient == "" {
			return nil, errorf("the service's server has no public key yet: build secrets cannot be sealed")
		}
		if err := trust.recipients([]recipientClaim{{Agent: svc.AgentID, Recipient: *svc.Recipient, Attestation: svc.RecipientAttestation}}); err != nil {
			return nil, err
		}
		return map[string]string{svc.AgentID: *svc.Recipient}, nil
	}
	if err != nil {
		return nil, err
	}
	rs := map[string]string{}
	var claims []recipientClaim
	for _, s := range servers {
		if s.recipient() != "" {
			rs[s.AgentID] = s.recipient()
			claims = append(claims, s.claim())
		}
	}
	if len(rs) == 0 {
		return nil, errorf("no server of the organisation has a public key yet: build secrets cannot be sealed")
	}
	if err := trust.recipients(claims); err != nil {
		return nil, err
	}
	return rs, nil
}

// servers are the organisation's servers with a public key, or nil when this token cannot list them.
func (r *serviceBuildResource) servers(ctx context.Context) []string {
	var out struct {
		Servers []struct {
			AgentID   string `json:"agent_id"`
			Recipient string `json:"recipient"`
		} `json:"servers"`
	}
	if err := r.c.Get(ctx, client.OpListStorageTargets, nil, nil, &out); err != nil {
		return nil
	}
	var ids []string
	for _, s := range out.Servers {
		if s.Recipient != "" {
			ids = append(ids, s.AgentID)
		}
	}
	return ids
}

// send seals each secret to every recipient and sets it (one call per secret), once every recipient is checked.
func (r *serviceBuildResource) send(ctx context.Context, m *serviceBuildModel, secrets map[string]string, trust *sealTrust) error {
	if len(secrets) == 0 {
		return nil
	}
	rs, err := r.recipients(ctx, m, trust)
	if err != nil {
		return err
	}
	for _, name := range keys(secrets) {
		sealed := map[string]any{}
		for agent, rcp := range rs {
			ct, err := client.Seal(rcp, secrets[name])
			if err != nil {
				return err
			}
			sealed[agent] = ct
		}
		p := r.params(m)
		p["secret"] = name
		if _, err := r.c.Do(ctx, client.OpSetServiceBuildSecret, p, map[string]any{"sealed": sealed}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (r *serviceBuildResource) remove(ctx context.Context, m *serviceBuildModel, names []string) error {
	for _, name := range names {
		p := r.params(m)
		p["secret"] = name
		if _, err := r.c.Do(ctx, client.OpRemoveServiceBuildSecret, p, nil, nil); err != nil && !client.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func (r *serviceBuildResource) refresh(ctx context.Context, m *serviceBuildModel, own buildOwned) error {
	var out serviceBuildAPI
	if err := r.c.Get(ctx, client.OpGetServiceBuild, r.params(m), nil, &out); err != nil {
		return err
	}
	names := []string{}
	servers := map[string][]string{}
	for _, s := range out.BuildSecrets {
		names = append(names, s.Name)
		servers[s.Name] = s.Servers
	}
	sort.Strings(names)
	// A secret this configuration set and deleted elsewhere, or not sealed to every server (one enrolled since may
	// build): a changed version makes the plan send it again.
	var stale []string
	all := r.servers(ctx)
	for _, s := range own.Secrets {
		have, ok := servers[s]
		if !ok {
			stale = append(stale, s)
			continue
		}
		for _, a := range all {
			if !contains(have, a) {
				stale = append(stale, s)
				break
			}
		}
	}
	if len(stale) > 0 {
		m.BuildSecretsVersion = types.StringValue(strings.TrimSpace(str(m.BuildSecretsVersion) + " (to send again: " + strings.Join(stale, ", ") + ")"))
	}
	nl, _ := types.ListValueFrom(ctx, types.StringType, names)
	m.BuildSecretNames = nl
	m.BuildsOn = nullStr(out.BuildsOn)
	m.ID = types.StringValue(m.Environment.ValueString() + "/" + m.Service.ValueString())
	return nil
}

func (r *serviceBuildResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serviceBuildModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	var wo types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("build_secrets_wo"), &wo)...)
	secrets := mapOf(ctx, wo, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new resource has pinned nothing: each server's key is pinned on first use
	err := r.send(ctx, &m, secrets, trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Setting the build secrets failed", err)
		return
	}
	own := buildOwned{Secrets: keys(secrets)}
	b, _ := json.Marshal(own)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, "build", b)...)
	if err := r.refresh(ctx, &m, own); err != nil {
		fail(&resp.Diagnostics, "Reading the build pipeline failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceBuildResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serviceBuildModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	own, ok := loadBuildOwned(ctx, req.Private)
	err := r.refresh(ctx, &m, own)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the build pipeline failed", err)
		return
	}
	if !ok {
		// Imported: build secrets cannot be imported (their values never leave the servers), so none is owned until
		// the configuration sets it.
		b, _ := json.Marshal(buildOwned{Secrets: []string{}})
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, "build", b)...)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceBuildResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st serviceBuildModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	var wo types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("build_secrets_wo"), &wo)...)
	secrets := mapOf(ctx, wo, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	own, _ := loadBuildOwned(ctx, req.Private)
	if !m.BuildSecretsVersion.Equal(st.BuildSecretsVersion) || strings.Join(keys(secrets), ",") != strings.Join(own.Secrets, ",") {
		trust := newSealTrust(ctx, r.c, req.Private)
		err := r.send(ctx, &m, secrets, trust)
		trust.finish(ctx, resp.Private, &resp.Diagnostics)
		if err != nil {
			fail(&resp.Diagnostics, "Changing the build secrets failed", err)
			return
		}
	}
	var gone []string
	for _, s := range own.Secrets {
		if _, ok := secrets[s]; !ok {
			gone = append(gone, s)
		}
	}
	if err := r.remove(ctx, &m, gone); err != nil {
		fail(&resp.Diagnostics, "Removing build secrets failed", err)
		return
	}
	own = buildOwned{Secrets: keys(secrets)}
	b, _ := json.Marshal(own)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, "build", b)...)
	if err := r.refresh(ctx, &m, own); err != nil {
		fail(&resp.Diagnostics, "Reading the build pipeline failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceBuildResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serviceBuildModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	own, _ := loadBuildOwned(ctx, req.Private)
	if err := r.remove(ctx, &m, own.Secrets); err != nil {
		fail(&resp.Diagnostics, "Removing the build secrets failed", err)
	}
}

func (r *serviceBuildResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<service>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("service"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
