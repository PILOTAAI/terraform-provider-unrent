package provider

// P22 A6 (docs/terraform-v2.md): read-only views of what runs: services, databases, deployments, one service's
// effective configuration, one sandbox. Each reads one API operation and keeps the fields that say what the thing is
// (never a secret value, a connection detail or a ciphertext: the API drops those too, src/api-v1-do.ts noSecrets).

import (
	"context"
	"net/url"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// msTime is an API time (ms since the epoch) in RFC 3339, UTC.
func msTime(ms int64) types.String {
	return types.StringValue(time.UnixMilli(ms).UTC().Format(time.RFC3339))
}

// nullMsTime is a nullable API time in RFC 3339.
func nullMsTime(ms *int64) types.String {
	if ms == nil {
		return types.StringNull()
	}
	return msTime(*ms)
}

// apiStrings is a list of API strings, never null.
func apiStrings(in []string) []types.String {
	out := make([]types.String, 0, len(in))
	for _, s := range in {
		out = append(out, types.StringValue(s))
	}
	return out
}

// failNotFound names what does not exist on a 404, and reports any other error as fail does.
func failNotFound(diags *diag.Diagnostics, summary, what string, err error) {
	if client.IsNotFound(err) {
		diags.AddError(summary, what+" ("+err.Error()+").")
		return
	}
	fail(diags, summary, err)
}

// envQuery is the optional ?env= (and other) filters of a list operation.
func envQuery(kv ...string) url.Values {
	q := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			q.Set(kv[i], kv[i+1])
		}
	}
	return q
}

var computedStr = schema.StringAttribute{Computed: true}

// ---------------------------------------------------------------- unrent_services

type servicesDataSource struct{ dsBase }

func newServicesDataSource() datasource.DataSource { return &servicesDataSource{} }

type serviceDSModel struct {
	ID          types.String `tfsdk:"id"`
	Environment types.String `tfsdk:"environment"`
	Name        types.String `tfsdk:"name"`
	ServerID    types.String `tfsdk:"server_id"`
	ServerName  types.String `tfsdk:"server_name"`
	Image       types.String `tfsdk:"image"`
	Port        types.Int64  `tfsdk:"port"`
	State       types.String `tfsdk:"state"`
	LiveDigest  types.String `tfsdk:"live_digest"`
	SourceType  types.String `tfsdk:"source_type"`
}

type servicesDSModel struct {
	Environment types.String     `tfsdk:"environment"`
	Services    []serviceDSModel `tfsdk:"services"`
}

func (d *servicesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_services"
}

func (d *servicesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation's services (by environment, then name), or those of one `environment`: where each runs, its image and port, its state and the digest that is live. Manage one with `unrent_service`.",
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Optional: true, MarkdownDescription: "Only the services of this environment.", Validators: []validator.String{envValidator()}},
			"services": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "`<environment>/<name>` (the import id of `unrent_service`)."},
				"environment": computedStr, "name": computedStr,
				"server_id":   schema.StringAttribute{Computed: true, MarkdownDescription: "The server it runs on (`agt_…`)."},
				"server_name": schema.StringAttribute{Computed: true, MarkdownDescription: "That server's hostname; null until it reported one."},
				"image":       computedStr, "port": schema.Int64Attribute{Computed: true},
				"state":       schema.StringAttribute{Computed: true, MarkdownDescription: "`running`, `stopped`, `failed`, `restarting`, `deploying`, `never_deployed` or `unknown` (the server has not reported lately)."},
				"live_digest": schema.StringAttribute{Computed: true, MarkdownDescription: "The image digest that is live; null before the first deploy."},
				"source_type": schema.StringAttribute{Computed: true, MarkdownDescription: "Where its image comes from: `image`, or a repository it builds (e.g. `github`)."},
			}}},
		},
	}
}

func (d *servicesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m servicesDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Services []struct {
			Env        string  `json:"env"`
			Name       string  `json:"name"`
			AgentID    string  `json:"agent_id"`
			ServerName *string `json:"server_name"`
			Image      string  `json:"image"`
			Port       int64   `json:"port"`
			State      string  `json:"state"`
			Live       *struct {
				Digest string `json:"digest"`
			} `json:"live"`
			Source *struct {
				Type *string `json:"type"`
			} `json:"source"`
		} `json:"services"`
	}
	if err := d.c.Get(ctx, client.OpListServices, nil, envQuery("env", str(m.Environment)), &out); err != nil {
		fail(&resp.Diagnostics, "Listing services failed", err)
		return
	}
	m.Services = []serviceDSModel{}
	for _, s := range out.Services {
		live, src := types.StringNull(), types.StringNull()
		if s.Live != nil {
			live = types.StringValue(s.Live.Digest)
		}
		if s.Source != nil {
			src = nullStr(s.Source.Type)
		}
		m.Services = append(m.Services, serviceDSModel{
			ID: types.StringValue(s.Env + "/" + s.Name), Environment: types.StringValue(s.Env), Name: types.StringValue(s.Name), ServerID: types.StringValue(s.AgentID),
			ServerName: nullStr(s.ServerName), Image: types.StringValue(s.Image), Port: types.Int64Value(s.Port), State: types.StringValue(s.State), LiveDigest: live, SourceType: src,
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---------------------------------------------------------------- unrent_databases

type databasesDataSource struct{ dsBase }

func newDatabasesDataSource() datasource.DataSource { return &databasesDataSource{} }

type databaseDSModel struct {
	ID           types.String   `tfsdk:"id"`
	Environment  types.String   `tfsdk:"environment"`
	Name         types.String   `tfsdk:"name"`
	ServerID     types.String   `tfsdk:"server_id"`
	Engine       types.String   `tfsdk:"engine"`
	Version      types.String   `tfsdk:"version"`
	MemoryMB     types.Int64    `tfsdk:"memory_mb"`
	State        types.String   `tfsdk:"state"`
	Error        types.String   `tfsdk:"error"`
	StorageID    types.String   `tfsdk:"storage_id"`
	Offsite      types.Bool     `tfsdk:"offsite"`
	Health       types.String   `tfsdk:"health"`
	HealthReason types.String   `tfsdk:"health_reason"`
	LastBackupAt types.String   `tfsdk:"last_backup_at"`
	Links        []types.String `tfsdk:"links"`
	CreatedAt    types.String   `tfsdk:"created_at"`
}

type databasesDSModel struct {
	Environment types.String      `tfsdk:"environment"`
	Databases   []databaseDSModel `tfsdk:"databases"`
}

func (d *databasesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_databases"
}

func (d *databasesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation's managed databases (by environment, then name), or those of one `environment`: engine, version, state, where backups go, backup health and the services linked to each. Never a connection detail or a credential. Manage one with `unrent_database`.",
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Optional: true, MarkdownDescription: "Only the databases of this environment.", Validators: []validator.String{envValidator()}},
			"databases": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "`<environment>/<name>` (the import id of `unrent_database`)."},
				"environment": computedStr, "name": computedStr,
				"server_id": schema.StringAttribute{Computed: true, MarkdownDescription: "The server it runs on (`agt_…`)."},
				"engine":    schema.StringAttribute{Computed: true, MarkdownDescription: "`postgres`, `mysql`, `mariadb`, `valkey`, … "},
				"version":   computedStr, "memory_mb": schema.Int64Attribute{Computed: true},
				"state":          schema.StringAttribute{Computed: true, MarkdownDescription: "e.g. `creating`, `ready`, `failed`, `deleting`."},
				"error":          schema.StringAttribute{Computed: true, MarkdownDescription: "Why its creation failed; null otherwise."},
				"storage_id":     schema.StringAttribute{Computed: true, MarkdownDescription: "Where its backups go: `local` or a storage target's id."},
				"offsite":        schema.BoolAttribute{Computed: true, MarkdownDescription: "Its backups leave the server (an S3 storage target)."},
				"health":         schema.StringAttribute{Computed: true, MarkdownDescription: "Backup health: `ok`, `late`, `failing` or `unknown`."},
				"health_reason":  schema.StringAttribute{Computed: true, MarkdownDescription: "Why it is not `ok`; null when it is."},
				"last_backup_at": schema.StringAttribute{Computed: true, MarkdownDescription: "The last verified backup (RFC 3339); null before the first."},
				"links":          schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The services of its environment linked to it."},
				"created_at":     schema.StringAttribute{Computed: true, MarkdownDescription: "RFC 3339."},
			}}},
		},
	}
}

func (d *databasesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databasesDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Databases []struct {
			Env      string  `json:"env"`
			Name     string  `json:"name"`
			AgentID  string  `json:"agent_id"`
			Engine   string  `json:"engine"`
			Version  string  `json:"version"`
			MemoryMB int64   `json:"memory_mb"`
			State    string  `json:"state"`
			Error    *string `json:"error"`
			Storage  struct {
				ID      string `json:"id"`
				Offsite bool   `json:"offsite"`
			} `json:"storage"`
			Health *struct {
				Status string  `json:"status"`
				Reason *string `json:"reason"`
			} `json:"health"`
			LastBackupAt *int64   `json:"last_backup_at"`
			Links        []string `json:"links"`
			CreatedAt    int64    `json:"created_at"`
		} `json:"databases"`
	}
	if err := d.c.Get(ctx, client.OpListDatabases, nil, envQuery("env", str(m.Environment)), &out); err != nil {
		fail(&resp.Diagnostics, "Listing databases failed", err)
		return
	}
	m.Databases = []databaseDSModel{}
	for _, x := range out.Databases {
		health, reason := types.StringNull(), types.StringNull()
		if x.Health != nil {
			health, reason = types.StringValue(x.Health.Status), nullStr(x.Health.Reason)
		}
		m.Databases = append(m.Databases, databaseDSModel{
			ID: types.StringValue(x.Env + "/" + x.Name), Environment: types.StringValue(x.Env), Name: types.StringValue(x.Name), ServerID: types.StringValue(x.AgentID),
			Engine: types.StringValue(x.Engine), Version: types.StringValue(x.Version), MemoryMB: types.Int64Value(x.MemoryMB), State: types.StringValue(x.State), Error: nullStr(x.Error),
			StorageID: types.StringValue(x.Storage.ID), Offsite: types.BoolValue(x.Storage.Offsite), Health: health, HealthReason: reason,
			LastBackupAt: nullMsTime(x.LastBackupAt), Links: apiStrings(x.Links), CreatedAt: msTime(x.CreatedAt),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---------------------------------------------------------------- unrent_deployments

type deploymentsDataSource struct{ dsBase }

func newDeploymentsDataSource() datasource.DataSource { return &deploymentsDataSource{} }

type deploymentDSModel struct {
	ID            types.String `tfsdk:"id"`
	Environment   types.String `tfsdk:"environment"`
	Service       types.String `tfsdk:"service"`
	Kind          types.String `tfsdk:"kind"`
	State         types.String `tfsdk:"state"`
	Source        types.String `tfsdk:"source"`
	Digest        types.String `tfsdk:"digest"`
	ConfigVersion types.Int64  `tfsdk:"config_version"`
	CreatedAt     types.String `tfsdk:"created_at"`
	FinishedAt    types.String `tfsdk:"finished_at"`
	Error         types.String `tfsdk:"error"`
	RequestedBy   types.String `tfsdk:"requested_by"`
}

type deploymentsDSModel struct {
	Environment types.String        `tfsdk:"environment"`
	Service     types.String        `tfsdk:"service"`
	Deployments []deploymentDSModel `tfsdk:"deployments"`
}

func (d *deploymentsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_deployments"
}

func (d *deploymentsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The newest deployments (at most 100, newest first), optionally of one `environment` and/or one `service`: deploys, builds, config applies, restarts, stops, starts, rollbacks and template deploys, with who asked and how each ended.",
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Optional: true, MarkdownDescription: "Only deployments in this environment.", Validators: []validator.String{envValidator()}},
			"service":     schema.StringAttribute{Optional: true, MarkdownDescription: "Only deployments of services with this name.", Validators: []validator.String{nameValidator()}},
			"deployments": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "`dep_…`"},
				"environment": computedStr, "service": computedStr,
				"kind":           schema.StringAttribute{Computed: true, MarkdownDescription: "`deploy`, `build`, `config`, `restart`, `stop`, `start`, `rollback` or `template`."},
				"state":          schema.StringAttribute{Computed: true, MarkdownDescription: "`pending_approval`, `pulling`, `building`, `deploying`, `succeeded`, `failed`, `cancelled`, …"},
				"source":         schema.StringAttribute{Computed: true, MarkdownDescription: "The image or commit it started from, when it records one."},
				"digest":         schema.StringAttribute{Computed: true, MarkdownDescription: "The image digest it deployed; null until known."},
				"config_version": schema.Int64Attribute{Computed: true, MarkdownDescription: "The config version it applied; null when none."},
				"created_at":     schema.StringAttribute{Computed: true, MarkdownDescription: "RFC 3339."},
				"finished_at":    schema.StringAttribute{Computed: true, MarkdownDescription: "RFC 3339; null while it runs."},
				"error":          schema.StringAttribute{Computed: true, MarkdownDescription: "Why it failed; null otherwise."},
				"requested_by":   schema.StringAttribute{Computed: true, MarkdownDescription: "The name of the person or token that asked."},
			}}},
		},
	}
}

func (d *deploymentsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m deploymentsDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Deployments []struct {
			ID            string  `json:"id"`
			Env           string  `json:"env"`
			Service       string  `json:"service"`
			Kind          string  `json:"kind"`
			State         string  `json:"state"`
			Source        *string `json:"source"`
			Digest        *string `json:"digest"`
			ConfigVersion *int64  `json:"config_version"`
			RequestedBy   struct {
				Name string `json:"name"`
			} `json:"requested_by"`
			CreatedAt  int64   `json:"created_at"`
			FinishedAt *int64  `json:"finished_at"`
			Error      *string `json:"error"`
		} `json:"deployments"`
	}
	if err := d.c.Get(ctx, client.OpListDeployments, nil, envQuery("env", str(m.Environment), "service", str(m.Service)), &out); err != nil {
		fail(&resp.Diagnostics, "Listing deployments failed", err)
		return
	}
	m.Deployments = []deploymentDSModel{}
	for _, x := range out.Deployments {
		m.Deployments = append(m.Deployments, deploymentDSModel{
			ID: types.StringValue(x.ID), Environment: types.StringValue(x.Env), Service: types.StringValue(x.Service), Kind: types.StringValue(x.Kind), State: types.StringValue(x.State),
			Source: nullStr(x.Source), Digest: nullStr(x.Digest), ConfigVersion: nullInt(x.ConfigVersion), CreatedAt: msTime(x.CreatedAt), FinishedAt: nullMsTime(x.FinishedAt),
			Error: nullStr(x.Error), RequestedBy: types.StringValue(x.RequestedBy.Name),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---------------------------------------------------------------- unrent_service_config

type serviceConfigDataSource struct{ dsBase }

func newServiceConfigDataSource() datasource.DataSource { return &serviceConfigDataSource{} }

type resolvedVarDSModel struct {
	Name      types.String   `tfsdk:"name"`
	Kind      types.String   `tfsdk:"kind"`
	Value     types.String   `tfsdk:"value"`
	From      types.String   `tfsdk:"from"`
	Shadows   []types.String `tfsdk:"shadows"`
	UpdatedBy types.String   `tfsdk:"updated_by"`
	UpdatedAt types.String   `tfsdk:"updated_at"`
}

type serviceConfigDSModel struct {
	Environment    types.String         `tfsdk:"environment"`
	Service        types.String         `tfsdk:"service"`
	ProjectID      types.String         `tfsdk:"project_id"`
	Tier           types.String         `tfsdk:"tier"`
	Version        types.Int64          `tfsdk:"version"`
	AppliedVersion types.Int64          `tfsdk:"applied_version"`
	Variables      []resolvedVarDSModel `tfsdk:"variables"`
}

func (d *serviceConfigDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_config"
}

// The values are not sensitive: a value is returned only for a plain variable or a reference (secret-manager
// address), which are not secret by definition (unrent_service_variables and unrent_variables keep them unmarked in
// the state too); a secret's value never leaves the server, so it is null here.
func (d *serviceConfigDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every variable a service effectively gets, by name: its own, its environment's and its project's, the most specific winning, with where each comes from and which layers it hides. Values of plain variables and references only (for developers and up); a secret's value is never returned.",
		Attributes: map[string]schema.Attribute{
			"environment":     schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
			"service":         schema.StringAttribute{Required: true, Validators: []validator.String{nameValidator()}},
			"project_id":      schema.StringAttribute{Computed: true, MarkdownDescription: "The environment's project."},
			"tier":            schema.StringAttribute{Computed: true, MarkdownDescription: "The environment's tier (it decides which project values apply)."},
			"version":         schema.Int64Attribute{Computed: true, MarkdownDescription: "The service's current config version."},
			"applied_version": schema.Int64Attribute{Computed: true, MarkdownDescription: "The config version the running service has; null before the first apply."},
			"variables": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"name":       computedStr,
				"kind":       schema.StringAttribute{Computed: true, MarkdownDescription: "`plain`, `secret` or `ref` (a secret manager reference)."},
				"value":      schema.StringAttribute{Computed: true, MarkdownDescription: "The value of a plain variable or the reference; null for a secret, and for every variable when the token's role is below developer."},
				"from":       schema.StringAttribute{Computed: true, MarkdownDescription: "The layer that wins: `service`, `environment` or `project`."},
				"shadows":    schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The less specific layers it hides."},
				"updated_by": schema.StringAttribute{Computed: true, MarkdownDescription: "Who set it last."},
				"updated_at": schema.StringAttribute{Computed: true, MarkdownDescription: "RFC 3339."},
			}}},
		},
	}
}

func (d *serviceConfigDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m serviceConfigDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Project        string `json:"project"`
		Tier           string `json:"tier"`
		Version        int64  `json:"version"`
		AppliedVersion *int64 `json:"applied_version"`
		Vars           []struct {
			Name      string   `json:"name"`
			Kind      string   `json:"kind"`
			Value     *string  `json:"value"`
			From      string   `json:"from"`
			Shadows   []string `json:"shadows"`
			UpdatedBy string   `json:"updated_by"`
			UpdatedAt int64    `json:"updated_at"`
		} `json:"vars"`
	}
	env, svc := m.Environment.ValueString(), m.Service.ValueString()
	if err := d.c.Get(ctx, client.OpGetResolvedConfig, client.Params{"env": env, "name": svc}, nil, &out); err != nil {
		failNotFound(&resp.Diagnostics, "Reading the service's configuration failed", "No service "+svc+" in "+env, err)
		return
	}
	m.ProjectID, m.Tier, m.Version, m.AppliedVersion = types.StringValue(out.Project), types.StringValue(out.Tier), types.Int64Value(out.Version), nullInt(out.AppliedVersion)
	m.Variables = []resolvedVarDSModel{}
	for _, v := range out.Vars {
		value := nullStr(v.Value)
		if v.Kind == "secret" {
			value = types.StringNull() // fail closed: never a secret's value, whatever arrives
		}
		m.Variables = append(m.Variables, resolvedVarDSModel{
			Name: types.StringValue(v.Name), Kind: types.StringValue(v.Kind), Value: value, From: types.StringValue(v.From), Shadows: apiStrings(v.Shadows),
			UpdatedBy: types.StringValue(v.UpdatedBy), UpdatedAt: msTime(v.UpdatedAt),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---------------------------------------------------------------- unrent_sandbox

type sandboxDataSource struct{ dsBase }

func newSandboxDataSource() datasource.DataSource { return &sandboxDataSource{} }

func (d *sandboxDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sandbox"
}

// The attributes of one row of unrent_sandboxes, with the id as the input.
func (d *sandboxDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	var list datasource.SchemaResponse
	(&sandboxesDataSource{}).Schema(ctx, datasource.SchemaRequest{}, &list)
	row := list.Schema.Attributes["sandboxes"].(schema.ListNestedAttribute).NestedObject.Attributes
	attrs := map[string]schema.Attribute{}
	for k, v := range row {
		attrs[k] = v
	}
	attrs["id"] = schema.StringAttribute{Required: true, MarkdownDescription: "`sbx_…`", Validators: []validator.String{sandboxValidator()}}
	attrs["state"] = schema.StringAttribute{Computed: true, MarkdownDescription: "`preparing` (its database is being copied), `open` or `closed`."}
	attrs["status"] = schema.StringAttribute{Computed: true, MarkdownDescription: "`preparing`, `deploying`, `live`, `failed` or `closed`."}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One sandbox by id, open or recently closed: its environment, task, source, server, status, the app or token that created it, when it expires and each service's URL.",
		Attributes:          attrs,
	}
}

func (d *sandboxDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m sandboxDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Sandbox sandboxAPI `json:"sandbox"`
	}
	id := m.ID.ValueString()
	if err := d.c.Get(ctx, client.OpGetSandbox, client.Params{"sandbox": id}, nil, &out); err != nil {
		failNotFound(&resp.Diagnostics, "Reading the sandbox failed", "No sandbox "+id, err)
		return
	}
	m = sandboxRows([]sandboxAPI{out.Sandbox}, "")[0]
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
