package provider

// P22 phase B (docs/terraform-v2.md §3.B): unrent_template_stack — an app from the template catalog deployed into an
// environment (deployTemplate): its databases, volumes, generated secrets and services, behind its setup gate when
// the template has a first-visitor wizard or a private route. Plain values are compared on every refresh (only the
// ones this configuration sets); secret values and the setup gate password are write-only: sealed to the stack's
// server before they are sent, never in the plan or the state, sent again when their *_version changes. Every change
// redeploys the stack through the same jobs and approvals as a deploy in the console; removing it is a destructive
// compose.remove that waits for approvers' passkeys.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type templateStackResource struct{ base }

func newTemplateStackResource() resource.Resource { return &templateStackResource{} }

type templateStackModel struct {
	ID                  types.String `tfsdk:"id"`
	Environment         types.String `tfsdk:"environment"`
	Name                types.String `tfsdk:"name"`
	Template            types.String `tfsdk:"template"`
	ServerID            types.String `tfsdk:"server_id"`
	StorageID           types.String `tfsdk:"storage_id"`
	Domain              types.String `tfsdk:"domain"`
	Variables           types.Map    `tfsdk:"variables"`
	SecretsWO           types.Map    `tfsdk:"secrets_wo"`
	SecretsVersion      types.String `tfsdk:"secrets_version"`
	SetupGatePasswordWO types.String `tfsdk:"setup_gate_password_wo"`
	SetupGateVersion    types.String `tfsdk:"setup_gate_version"`
	Version             types.Int64  `tfsdk:"version"`
	DeleteVolumes       types.Bool   `tfsdk:"delete_volumes_on_destroy"`
	LatestVersion       types.Int64  `tfsdk:"latest_version"`
	UpdateAvailable     types.Bool   `tfsdk:"update_available"`
	AllVariables        types.Map    `tfsdk:"all_variables"`
	SecretNames         types.List   `tfsdk:"secret_names"`
	Address             types.String `tfsdk:"address"`
	GateState           types.String `tfsdk:"gate_state"`
}

// templateStackAPI is the part of getTemplateStack the provider reads (TemplateStack in the OpenAPI document).
type templateStackAPI struct {
	Env             string            `json:"env"`
	Name            string            `json:"name"`
	Template        string            `json:"template"`
	Version         int64             `json:"version"`
	LatestVersion   *int64            `json:"latest_version"`
	UpdateAvailable bool              `json:"update_available"`
	AgentID         string            `json:"agent_id"`
	StorageID       string            `json:"storage_id"`
	Domain          *string           `json:"domain"`
	Address         *string           `json:"address"`
	Variables       map[string]string `json:"variables"`
	SecretVariables []struct {
		Name   string `json:"name"`
		Source string `json:"source"`
	} `json:"secret_variables"`
	Gate *struct {
		State string `json:"state"`
	} `json:"gate"`
	Deployment *struct {
		ID    string `json:"id"`
		State string `json:"state"`
		Steps []struct {
			JobID string `json:"job_id"`
			State string `json:"state"`
		} `json:"steps"`
	} `json:"deployment"`
}

func (r *templateStackResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_template_stack"
}

func (r *templateStackResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	names := mapvalidator.KeysAre(stringvalidator.RegexMatches(regexpMust(`^[A-Z][A-Z0-9_]{0,63}$`), "upper-case names such as ADMIN_EMAIL"))
	resp.Schema = schema.Schema{
		MarkdownDescription: "An app from the template catalog deployed into an environment as a stack: its databases (Unrent-managed, backed up), its volumes (snapshotted), the secrets it generates on the server, and its services, routed at its address (`domain`, else its default hostname). " +
			"See the `unrent_templates` and `unrent_template` data sources for the catalog, each template's variables and which secrets it needs. " +
			"Plain values are compared on every refresh (only the ones set here). Secret values and the setup gate password are write-only (Terraform/OpenTofu ≥ 1.11): sealed to the stack's server before they are sent, never in the plan or the state; change `secrets_version` or `setup_gate_version` to send new ones. " +
			"Every change redeploys the stack, through the jobs and approvals a deploy in the console has; the catalog holds one version of each template, so a change runs it: set `version` to the catalog's (`latest_version`) to upgrade, and a stack is never moved past the version set here. " +
			"Destroying it removes its services with a destructive job that waits for approvers' passkeys; its databases stay (drop them with the console or `unrent_database`), and so do its volumes unless `delete_volumes_on_destroy`. " +
			"A replacement (a new environment, name, template, server, storage target or domain) is refused while the old stack's databases or volumes exist under the same names. Opening the setup gate (\"setup done\") is an action in the console, CLI and API." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"name":        schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{nameValidator()}, MarkdownDescription: "The stack's name: its own service; its members are `<name>-<service>`, its databases `<name without hyphens><id>`."},
			"template":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{catalogValidator()}, MarkdownDescription: "The template's id in the catalog (e.g. `umami`)."},
			"server_id":   schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{agentValidator()}, MarkdownDescription: "The server it runs on."},
			"storage_id":  schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("local"), PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(storageRe, "a storage target id")}, MarkdownDescription: "Backup target of its databases and volumes. Default `local`."},
			"domain":      schema.StringAttribute{Optional: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.LengthAtMost(253)}, MarkdownDescription: "The domain people will use (added to the stack and verified like any domain). Default: the stack's default hostname. More domains: `unrent_domain`."},
			"variables": schema.MapAttribute{
				Optional: true, ElementType: types.StringType, Validators: []validator.Map{names},
				MarkdownDescription: "Plain values by name; a template's defaults fill the rest (see `all_variables`). Removing one puts its default back.",
			},
			"secrets_wo": schema.MapAttribute{
				Optional: true, WriteOnly: true, Sensitive: true, ElementType: types.StringType, Validators: []validator.Map{names},
				MarkdownDescription: "Secret values by name (write-only): the template's secrets that are not generated, and its sign-in credentials (shown once in the console; here you choose them). Sent at create and when `secrets_version` changes.",
			},
			"secrets_version":        schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send `secrets_wo` again (the stack is redeployed with them)."},
			"setup_gate_password_wo": schema.StringAttribute{Optional: true, WriteOnly: true, Sensitive: true, MarkdownDescription: "The setup gate's password (user name `setup`), write-only: required by a template with a first-visitor wizard or a private route. Sent at create and when `setup_gate_version` changes."},
			"setup_gate_version":     schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send a new `setup_gate_password_wo` (refused once the setup is done, unless the template keeps a private route)."},
			"version": schema.Int64Attribute{
				Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Validators: []validator.Int64{int64validator.AtLeast(1)},
				MarkdownDescription: "The template version it runs. Set it to `latest_version` to upgrade; it must be the catalog's version at create and at every change (the catalog keeps one).",
			},
			"delete_volumes_on_destroy": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "On destroy, also delete its volumes after a final snapshot to `storage_id` (which must then be a tested target, not `local`). Default false: they are kept."},
			"latest_version":            schema.Int64Attribute{Computed: true, MarkdownDescription: "The catalog's version of the template (null once it is retired)."},
			"update_available":          schema.BoolAttribute{Computed: true},
			"all_variables":             schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Every plain value it renders with, defaults included."},
			"secret_names":              schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Names of its secret values (given or generated on the server); never a value."},
			"address":                   schema.StringAttribute{Computed: true, MarkdownDescription: "https://<domain or default hostname> once deployed."},
			"gate_state":                schema.StringAttribute{Computed: true, MarkdownDescription: "closed (behind basic auth until the setup is done), open, or null without a gate."},
		},
	}
}

func (r *templateStackResource) params(m *templateStackModel) client.Params {
	return client.Params{"env": m.Environment.ValueString(), "name": m.Name.ValueString()}
}

func (r *templateStackResource) get(ctx context.Context, m *templateStackModel) (*templateStackAPI, error) {
	var out templateStackAPI
	if err := r.c.Get(ctx, client.OpGetTemplateStack, r.params(m), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// set copies the stack into the model. variables keeps the names it held (nil: every value, as after an import).
func (r *templateStackResource) set(ctx context.Context, m *templateStackModel, s *templateStackAPI, keep map[string]bool) {
	m.ID = types.StringValue(s.Env + "/" + s.Name)
	m.Environment = types.StringValue(s.Env)
	m.Name = types.StringValue(s.Name)
	m.Template = types.StringValue(s.Template)
	m.ServerID = types.StringValue(s.AgentID)
	if s.StorageID != "" {
		m.StorageID = types.StringValue(s.StorageID)
	}
	m.Domain = nullStr(s.Domain)
	m.Version = types.Int64Value(s.Version)
	if s.LatestVersion != nil {
		m.LatestVersion = types.Int64Value(*s.LatestVersion)
	} else {
		m.LatestVersion = types.Int64Null()
	}
	m.UpdateAvailable = types.BoolValue(s.UpdateAvailable)
	m.Address = nullStr(s.Address)
	m.GateState = types.StringNull()
	if s.Gate != nil {
		m.GateState = types.StringValue(s.Gate.State)
	}
	all := s.Variables
	if all == nil {
		all = map[string]string{}
	}
	m.AllVariables, _ = types.MapValueFrom(ctx, types.StringType, all)
	if keep != nil {
		own := map[string]string{}
		for k := range keep {
			if v, ok := all[k]; ok {
				own[k] = v
			}
		}
		if len(own) == 0 && m.Variables.IsNull() {
			m.Variables = types.MapNull(types.StringType)
		} else {
			m.Variables, _ = types.MapValueFrom(ctx, types.StringType, own)
		}
	}
	names := make([]string, 0, len(s.SecretVariables))
	for _, v := range s.SecretVariables {
		names = append(names, v.Name)
	}
	sort.Strings(names)
	m.SecretNames, _ = types.ListValueFrom(ctx, types.StringType, names)
}

func stackMap(ctx context.Context, v types.Map) (map[string]string, error) {
	out := map[string]string{}
	if v.IsNull() || v.IsUnknown() {
		return out, nil
	}
	if d := v.ElementsAs(ctx, &out, false); d.HasError() {
		return nil, errorf("%v", d)
	}
	return out, nil
}

func nameSet(m map[string]string) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

// sealAll seals each value to the server (the plaintext never leaves this process).
func sealAll(recipient string, vals map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(vals))
	for k, v := range vals {
		s, err := client.Seal(recipient, v)
		if err != nil {
			return nil, fmt.Errorf("sealing %s: %w", k, err)
		}
		out[k] = s
	}
	return out, nil
}

// catalogVersion is the catalog's version of a template (an error for one that is not published).
func (r *templateStackResource) catalogVersion(ctx context.Context, id string) (int64, error) {
	var out struct {
		Template struct {
			Version int64 `json:"version"`
		} `json:"template"`
	}
	if err := r.c.Get(ctx, client.OpGetTemplate, client.Params{"template": id}, nil, &out); err != nil {
		return 0, err
	}
	return out.Template.Version, nil
}

// wait follows the stack's deployment to its end. Every job it waits for that is held for passkeys (the
// deployment's own steps and the stack's: each database, volume and generated secret) is announced with its page.
func (r *templateStackResource) wait(ctx context.Context, m *templateStackModel, depID string) error {
	if depID == "" {
		return nil
	}
	announced := map[string]bool{}
	for i := 0; ; i++ {
		var d deployment
		if err := r.c.Get(ctx, client.OpGetDeployment, client.Params{"deployment": depID}, nil, &d); err != nil {
			return err
		}
		switch d.State {
		case "succeeded":
			return nil
		case "failed", "cancelled", "expired", "rejected", "blocked":
			msg := d.State
			if d.Error != nil && *d.Error != "" {
				msg += ": " + *d.Error
			}
			return fmt.Errorf("deployment %s of the stack %s", depID, msg)
		case "pending_approval":
			var ids []string
			for _, s := range d.Steps {
				if s.JobID != nil {
					ids = append(ids, *s.JobID)
				}
			}
			if s, err := r.get(ctx, m); err == nil && s.Deployment != nil && s.Deployment.ID == depID {
				for _, st := range s.Deployment.Steps {
					ids = append(ids, st.JobID)
				}
			}
			for _, id := range ids {
				if id == "" || announced[id] {
					continue
				}
				announced[id] = true
				if err := r.c.WaitApproval(ctx, id); err != nil {
					return err
				}
			}
		}
		if err := r.c.Tick(ctx, i); err != nil {
			return fmt.Errorf("deployment %s of the stack still %s: %w", depID, d.State, err)
		}
	}
}

type deployAnswer struct {
	Deployment struct {
		ID string `json:"id"`
	} `json:"deployment"`
}

func (r *templateStackResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m templateStackModel
	var secretsWO types.Map
	var gateWO types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("secrets_wo"), &secretsWO)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("setup_gate_password_wo"), &gateWO)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !m.Version.IsNull() && !m.Version.IsUnknown() {
		v, err := r.catalogVersion(ctx, m.Template.ValueString())
		if err != nil {
			fail(&resp.Diagnostics, "Reading the template failed", err)
			return
		}
		if v != m.Version.ValueInt64() {
			resp.Diagnostics.AddAttributeError(path.Root("version"), "Not the catalog's version", fmt.Sprintf("The catalog has version %d of %s (it keeps one): set version = %d, or leave it out.", v, m.Template.ValueString(), v))
			return
		}
	}
	vars, err := stackMap(ctx, m.Variables)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("variables"), "Invalid variables", err.Error())
		return
	}
	secrets, err := stackMap(ctx, secretsWO)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("secrets_wo"), "Invalid secrets", err.Error())
		return
	}
	b := map[string]any{"name": m.Name.ValueString(), "agent_id": m.ServerID.ValueString(), "storage_id": m.StorageID.ValueString()}
	if len(vars) > 0 {
		b["variables"] = vars
	}
	if d := str(m.Domain); d != "" {
		b["domain"] = d
	}
	if len(secrets) > 0 || str(gateWO) != "" {
		// docs/agent-keys.md §8.1: only to a key the server signed, with the signing key pinned for it on first use.
		trust := newSealTrust(ctx, r.c, nil)
		defer trust.finish(ctx, resp.Private, &resp.Diagnostics)
		recipient, err := serverRecipient(ctx, r.c, trust, m.ServerID.ValueString())
		if err != nil {
			fail(&resp.Diagnostics, "Sealing to the server failed", err)
			return
		}
		if len(secrets) > 0 {
			sealed, err := sealAll(recipient, secrets)
			if err != nil {
				fail(&resp.Diagnostics, "Sealing the secrets failed", err)
				return
			}
			b["secrets"] = sealed
		}
		if pw := str(gateWO); pw != "" {
			sealed, err := client.Seal(recipient, pw)
			if err != nil {
				fail(&resp.Diagnostics, "Sealing the setup gate password failed", err)
				return
			}
			b["setup_gate"] = map[string]any{"password": sealed}
		}
	}
	var out deployAnswer
	appr, err := r.c.Do(ctx, client.OpDeployTemplate, client.Params{"env": m.Environment.ValueString(), "template": m.Template.ValueString()}, b, &out)
	if err != nil {
		fail(&resp.Diagnostics, "Deploying the template failed", err)
		return
	}
	if appr != nil {
		if err := r.c.WaitJobs(ctx, appr.JobIDs()); err != nil {
			fail(&resp.Diagnostics, "Deploying the template failed", err)
			return
		}
	}
	depID := out.Deployment.ID
	s, err := r.get(ctx, &m)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the stack failed", err)
		return
	}
	if depID == "" && s.Deployment != nil {
		depID = s.Deployment.ID
	}
	// The stack exists from here: it is in the state even if its first deployment fails (then tainted).
	werr := r.wait(ctx, &m, depID)
	if s2, err := r.get(ctx, &m); err == nil {
		s = s2
	}
	r.set(ctx, &m, s, nameSet(vars))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if werr != nil {
		fail(&resp.Diagnostics, "The stack's first deployment did not succeed", werr)
	}
}

func (r *templateStackResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m templateStackModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.get(ctx, &m)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the stack failed", err)
		return
	}
	prior, err := stackMap(ctx, m.Variables)
	if err != nil {
		resp.Diagnostics.AddError("Reading the stack failed", err.Error())
		return
	}
	keep := nameSet(prior)
	// After an import every value that is not the template's default is this configuration's.
	if b, _ := req.Private.GetKey(ctx, "imported"); len(b) > 0 {
		keep = r.nonDefault(ctx, s)
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, "imported", nil)...)
	}
	r.set(ctx, &m, s, keep)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// defaults are the template's plain defaults (nil when the catalog no longer serves it).
func (r *templateStackResource) defaults(ctx context.Context, id string) map[string]string {
	var out struct {
		Template struct {
			Variables []struct {
				Name    string  `json:"name"`
				Type    string  `json:"type"`
				Default *string `json:"default"`
			} `json:"variables"`
		} `json:"template"`
	}
	if err := r.c.Get(ctx, client.OpGetTemplate, client.Params{"template": id}, nil, &out); err != nil {
		return nil
	}
	d := map[string]string{}
	for _, v := range out.Template.Variables {
		if v.Type != "secret" && v.Default != nil {
			d[v.Name] = *v.Default
		}
	}
	return d
}

func (r *templateStackResource) nonDefault(ctx context.Context, s *templateStackAPI) map[string]bool {
	d := r.defaults(ctx, s.Template)
	out := map[string]bool{}
	for k, v := range s.Variables {
		if dv, ok := d[k]; !ok || dv != v {
			out[k] = true
		}
	}
	return out
}

func (r *templateStackResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st templateStackModel
	var secretsWO types.Map
	var gateWO types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("secrets_wo"), &secretsWO)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("setup_gate_password_wo"), &gateWO)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan, err := stackMap(ctx, m.Variables)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("variables"), "Invalid variables", err.Error())
		return
	}
	cur, err := stackMap(ctx, st.AllVariables)
	if err != nil {
		resp.Diagnostics.AddError("Reading the state failed", err.Error())
		return
	}
	prior, _ := stackMap(ctx, st.Variables)
	recipient := ""
	trust := newSealTrust(ctx, r.c, req.Private) // docs/agent-keys.md §8.1, checked before the first seal
	defer trust.finish(ctx, resp.Private, &resp.Diagnostics)
	seal := func() (string, error) {
		if recipient != "" {
			return recipient, nil
		}
		rc, err := serverRecipient(ctx, r.c, trust, m.ServerID.ValueString())
		recipient = rc
		return rc, err
	}
	// A new setup gate password (its own route; it does not redeploy).
	if !m.SetupGateVersion.Equal(st.SetupGateVersion) {
		pw := str(gateWO)
		if pw == "" {
			resp.Diagnostics.AddAttributeError(path.Root("setup_gate_password_wo"), "No password to send", "setup_gate_version changed: give the new password in setup_gate_password_wo.")
			return
		}
		rc, err := seal()
		if err != nil {
			fail(&resp.Diagnostics, "Sealing to the server failed", err)
			return
		}
		sealed, err := client.Seal(rc, pw)
		if err != nil {
			fail(&resp.Diagnostics, "Sealing the setup gate password failed", err)
			return
		}
		if _, err := r.c.Do(ctx, client.OpSetTemplateGatePassword, r.params(&m), map[string]any{"password": sealed}, nil); err != nil {
			fail(&resp.Diagnostics, "Changing the setup gate password failed", err)
			return
		}
	}
	// What changes: values that differ from what runs, removed names back to their default, secrets, the version.
	vars := map[string]any{}
	for k, v := range plan {
		if cv, ok := cur[k]; !ok || cv != v {
			vars[k] = v
		}
	}
	var defaults map[string]string
	for k := range prior {
		if _, ok := plan[k]; ok {
			continue
		}
		if defaults == nil {
			defaults = r.defaults(ctx, m.Template.ValueString())
		}
		if dv, ok := defaults[k]; !ok || dv != cur[k] {
			vars[k] = nil
		}
	}
	b := map[string]any{}
	if len(vars) > 0 {
		b["variables"] = vars
	}
	if !m.SecretsVersion.Equal(st.SecretsVersion) {
		secrets, err := stackMap(ctx, secretsWO)
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("secrets_wo"), "Invalid secrets", err.Error())
			return
		}
		if len(secrets) > 0 {
			rc, err := seal()
			if err != nil {
				fail(&resp.Diagnostics, "Sealing to the server failed", err)
				return
			}
			sealed, err := sealAll(rc, secrets)
			if err != nil {
				fail(&resp.Diagnostics, "Sealing the secrets failed", err)
				return
			}
			b["secrets"] = sealed
		}
	}
	// Never past the version this configuration (or, without one, the state) names: the API refuses another.
	version := st.Version.ValueInt64()
	if !m.Version.IsNull() && !m.Version.IsUnknown() {
		version = m.Version.ValueInt64()
	}
	if len(b) > 0 || version != st.Version.ValueInt64() {
		b["version"] = version
		var out deployAnswer
		appr, err := r.c.Do(ctx, client.OpUpdateTemplateStack, r.params(&m), b, &out)
		if err != nil {
			fail(&resp.Diagnostics, "Changing the stack failed", err)
			return
		}
		if appr != nil {
			if err := r.c.WaitJobs(ctx, appr.JobIDs()); err != nil {
				fail(&resp.Diagnostics, "Changing the stack failed", err)
				return
			}
		}
		if err := r.wait(ctx, &m, out.Deployment.ID); err != nil {
			fail(&resp.Diagnostics, "The stack's deployment did not succeed", err)
			return
		}
	}
	s, err := r.get(ctx, &m)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the stack failed", err)
		return
	}
	r.set(ctx, &m, s, nameSet(plan))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *templateStackResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m templateStackModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b := map[string]any{"confirm": m.Name.ValueString(), "volumes": "keep"}
	if m.DeleteVolumes.ValueBool() {
		b["volumes"] = "delete"
		b["storage_id"] = m.StorageID.ValueString()
	}
	var out struct {
		Jobs []struct {
			JobID string `json:"job_id"`
		} `json:"jobs"`
	}
	appr, err := r.c.Do(ctx, client.OpDeleteTemplateStack, r.params(&m), b, &out)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Removing the stack failed", err)
		return
	}
	var ids []string
	if appr != nil {
		ids = appr.JobIDs()
	} else {
		for _, j := range out.Jobs {
			ids = append(ids, j.JobID)
		}
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		fail(&resp.Diagnostics, "Removing the stack failed on its server", err)
		return
	}
	resp.Diagnostics.AddWarning("The stack's databases are kept", fmt.Sprintf("%s/%s is removed; its databases stay in %s (drop them in the console or with the API) and so do its volumes unless delete_volumes_on_destroy was set.", m.Environment.ValueString(), m.Name.ValueString(), m.Environment.ValueString()))
}

func (r *templateStackResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<name>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("delete_volumes_on_destroy"), false)...)
	b, _ := json.Marshal(true)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, "imported", b)...)
}
