package provider

import (
	"context"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// ---------------------------------------------------------------- unrent_database

type databaseResource struct{ base }

func newDatabaseResource() resource.Resource { return &databaseResource{} }

// pgExtensions are db.create's offered extensions (packages/schemas/jobs/db.create.schema.json; pinned by a test).
var pgExtensions = []string{"pgvector", "pg_trgm", "btree_gist", "btree_gin", "cube", "earthdistance", "pgcrypto", "citext", "hstore", "uuid-ossp", "unaccent", "fuzzystrmatch", "ltree", "intarray", "tablefunc"}

type databaseModel struct {
	ID          types.String `tfsdk:"id"`
	Environment types.String `tfsdk:"environment"`
	Name        types.String `tfsdk:"name"`
	ServerID    types.String `tfsdk:"server_id"`
	Engine      types.String `tfsdk:"engine"`
	Version     types.String `tfsdk:"version"`
	MemoryMB    types.Int64  `tfsdk:"memory_mb"`
	StorageID   types.String `tfsdk:"storage_id"`
	FinalBackup types.String `tfsdk:"final_backup"`
	KeepDays    types.Int64  `tfsdk:"keep_days"`
	State       types.String `tfsdk:"state"`
	Connection  types.Map    `tfsdk:"connection_values"`
	SecretNames types.List   `tfsdk:"secret_names"`
	// P22 B (database_settings.go): managed only when set.
	BackupReplicas types.Set            `tfsdk:"backup_replicas"`
	Retention      *retentionModel      `tfsdk:"retention"`
	DrillSchedule  *drillScheduleModel  `tfsdk:"drill_schedule"`
	ExternalAccess *externalAccessModel `tfsdk:"external_access"`
	// docs/postgres.md §12, docs/data-engines.md §8.1: create-time only.
	Extensions types.Set `tfsdk:"extensions"`
	// docs/postgres.md §12.2: the extensions Terraform does not own (computed, never dropped).
	UnmanagedExtensions types.Set    `tfsdk:"unmanaged_extensions"`
	CachePersistence    types.String `tfsdk:"cache_persistence"`
	MaxmemoryPolicy     types.String `tfsdk:"maxmemory_policy"`
	// docs/postgres.md §15: managed only when set (database_preload.go).
	PreloadLibraries types.Set `tfsdk:"preload_libraries"`
}

type databaseAPI struct {
	Env      string `json:"env"`
	Name     string `json:"name"`
	AgentID  string `json:"agent_id"`
	Engine   string `json:"engine"`
	Version  string `json:"version"`
	MemoryMB int64  `json:"memory_mb"`
	State    string `json:"state"`
	Storage  struct {
		ID string `json:"id"`
	} `json:"storage"`
	Connection *struct {
		Plain       map[string]string `json:"plain"`
		SecretNames []string          `json:"secret_names"`
	} `json:"connection"`
	Links []string `json:"links"`
}

func (r *databaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database"
}

func (r *databaseResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A database (Postgres, MySQL, MariaDB, Valkey, Redis, ClickHouse, Meilisearch, OpenSearch, NATS JetStream, RabbitMQ, MongoDB or DocumentDB (MongoDB-compatible); ClickHouse and OpenSearch need a server with at least 4 GB) on one server with verified backups to a storage target. Its password is generated on the server and sealed there: only connection names and plain values are visible. **Destroying it drops it**: a destructive job (after a final backup, unless waived) that waits for an approver's passkey; unlink every service first. Only the environment, name, server and engine replace it. A `version` change is a Postgres major upgrade in place: a rehearsal on a scratch copy, then a promote of that copy, which waits for an approver's passkey (the previous cluster is kept `keep_days`). A `storage_id` change moves the backups (a policy job: admin, then the approvers' passkeys; the server proves a backup there first). A `memory_mb` change takes a fresh verified backup, briefly recreates the container on the same data volume with its new tuning, verifies readiness and rolls back automatically on failure; remove an ordinary replica first. `backup_replicas`, `retention`, `drill_schedule` and `external_access` are managed only when set.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"name":        schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{dbValidator()}},
			"server_id":   schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{agentValidator()}},
			"engine": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("postgres"), PlanModifiers: replace,
				Validators: []validator.String{stringvalidator.OneOf("postgres", "mysql", "mariadb", "valkey", "redis", "clickhouse", "meilisearch", "opensearch", "nats", "rabbitmq", "mongodb", "documentdb", "postgres-supabase")}},
			"version":    schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "The engine version (default: the newest Unrent supports)."},
			"memory_mb":  schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Validators: []validator.Int64{int64validator.Between(256, 262144)}},
			"storage_id": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("local"), MarkdownDescription: "Where backups go: `local` or an `unrent_storage_target` of the same server.", Validators: []validator.String{stringvalidator.RegexMatches(storageRe, "a storage target id")}},
			"final_backup": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("take"),
				MarkdownDescription: "On destroy: `take` a final backup first (default) or `waive` it.", Validators: []validator.String{stringvalidator.OneOf("take", "waive")}},
			"keep_days":         schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(7), MarkdownDescription: "On destroy: days the data volume is kept (1–30).", Validators: []validator.Int64{int64validator.Between(1, 30)}},
			"state":             schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"connection_values": schema.MapAttribute{Computed: true, ElementType: types.StringType, PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Plain connection values (host, port, database, user)."},
			"secret_names":      schema.ListAttribute{Computed: true, ElementType: types.StringType, PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Names of the sealed connection values (the password): link a service to receive them."},
			// ---------- docs/postgres.md §12, docs/data-engines.md §8.1: set when the database is created ----------
			"extensions": schema.SetAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Postgres: extensions made when the database is created: `pgvector`, and the contrib extensions `pg_trgm`, `btree_gist`, `btree_gin`, `cube`, `earthdistance` (with `cube`), `pgcrypto`, `citext`, `hstore`, `uuid-ossp`, `unaccent`, `fuzzystrmatch`, `ltree`, `intarray`, `tablefunc`. The database's own role creates every trusted one itself too (not `earthdistance` or `pgvector`). Changed in place: an added one is made (a protected environment's approval floor applies), a removed one is dropped with RESTRICT (destructive: an approver's passkey; it fails, dropping nothing, while an object depends on it). Terraform owns only what it declares: an extension added in the console, by the API, MCP, a plan or a template, or made by the app itself, is never dropped and is listed in `unmanaged_extensions`; declaring one that the database already has takes it over in place (nothing is made or dropped), and `terraform import` brings in none until they are declared. Read from the database: a requested extension that is gone (a restore to before its add) shows as a change, which the next apply makes again.",
				Validators:          []validator.Set{setvalidator.SizeAtMost(15), setvalidator.ValueStringsAre(stringvalidator.OneOf(pgExtensions...))},
			},
			"unmanaged_extensions": schema.SetAttribute{
				// Unknown in every update plan: what an apply adopts or adds changes it, and Terraform never plans it.
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Postgres: the database's extensions Terraform does not manage (added in the console, by the API, MCP, a plan, a template or a clone, or made by the app itself). Terraform never drops them; declaring one in `extensions` takes it over.",
			},
			"preload_libraries": schema.SetAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Postgres: libraries loaded at start (`shared_preload_libraries`) from the allow list: `pg_stat_statements` (query statistics; create its extension in the console once it is loaded). Managed only when set; an empty set removes every library. A change restarts the database (seconds; a pooler holds its clients), its replica's server first, and a protected environment's approval floor applies. Not offered for `postgres-supabase` or a Patroni cluster.",
				Validators:          []validator.Set{setvalidator.SizeAtMost(1), setvalidator.ValueStringsAre(stringvalidator.OneOf(preloadAllowed...))},
			},
			"cache_persistence": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Valkey and Redis: `aof+rdb` (the default: AOF and the server's snapshots), `aof`, `rdb` or `none`. Changed in place, online, on the database and its replica; turning the append-only file off or dropping the last snapshots waits for an approver's passkey.",
				Validators:          []validator.String{stringvalidator.OneOf("aof+rdb", "aof", "rdb", "none")},
			},
			"maxmemory_policy": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Valkey and Redis: what happens at the memory limit: `noeviction` (the default: writes are refused, which queues need), `allkeys-lru`, `allkeys-lfu`, `allkeys-random`, `volatile-lru`, `volatile-lfu`, `volatile-random` or `volatile-ttl`. Changed in place, online; turning eviction on or widening it waits for an approver's passkey.",
				Validators:          []validator.String{stringvalidator.OneOf("noeviction", "allkeys-lru", "allkeys-lfu", "allkeys-random", "volatile-lru", "volatile-lfu", "volatile-random", "volatile-ttl")},
			},
		},
	}
	for k, a := range databaseSettingsSchema() { // P22 B
		resp.Schema.Attributes[k] = a
	}
}

func (r *databaseResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m databaseModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateDatabaseSettings(&m, func(p, summary, detail string) { resp.Diagnostics.AddAttributeError(path.Root(p), summary, detail) })
}

// ModifyPlan refuses what the platform cannot change in place, instead of replacing (dropping) the database: the
// version of another engine than Postgres and a downgrade. Resize, Postgres major upgrades, extensions and cache
// settings are planned in place.
func (r *databaseResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, st databaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// docs/postgres.md §12.1, docs/data-engines.md §8.1: changed in place; say what needs an approver.
	for _, w := range optionsWarnings(ctx, &plan, &st) {
		resp.Diagnostics.AddWarning("A change an approver signs", w)
	}
	if !plan.MemoryMB.IsUnknown() && !plan.MemoryMB.Equal(st.MemoryMB) {
		resp.Diagnostics.AddAttributeWarning(path.Root("memory_mb"), "A brief database restart", fmt.Sprintf("%s is resized from %d MiB to %d MiB in place. The agent takes a fresh verified backup, recreates the container on the same data volume, verifies readiness and restores the previous container if that fails.", st.Name.ValueString(), st.MemoryMB.ValueInt64(), plan.MemoryMB.ValueInt64()))
	}
	if !plan.Version.IsUnknown() && !plan.Version.Equal(st.Version) {
		from, to := st.Version.ValueString(), plan.Version.ValueString()
		switch {
		case st.Engine.ValueString() != "postgres":
			resp.Diagnostics.AddAttributeError(path.Root("version"), "Not changed in place", fmt.Sprintf("Changing version of an existing %s database is not offered: it keeps the version it was created with (%s). Only Postgres has major upgrades.", st.Engine.ValueString(), from))
		case !newerMajor(from, to):
			resp.Diagnostics.AddAttributeError(path.Root("version"), "Not changed in place", fmt.Sprintf("Changing version of %s from %s to %s: an upgrade goes to a newer Postgres major only (the database runs %s now).", st.Name.ValueString(), from, to, from))
		default:
			resp.Diagnostics.AddAttributeWarning(path.Root("version"), "A Postgres major upgrade", fmt.Sprintf("%s goes from Postgres %s to %s in place: a rehearsal on a scratch copy (compared with production), then a promote of that copy, which waits for an approver's passkey. The previous cluster is kept %d days.", st.Name.ValueString(), from, to, plan.KeepDays.ValueInt64()))
		}
	}
}

func (r *databaseResource) params(m *databaseModel) client.Params {
	return client.Params{"env": m.Environment.ValueString(), "db": m.Name.ValueString()}
}

func (r *databaseResource) get(ctx context.Context, m *databaseModel) (*databaseAPI, error) {
	var d databaseAPI
	if err := r.c.Get(ctx, client.OpGetDatabase, r.params(m), nil, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func (r *databaseResource) set(ctx context.Context, m *databaseModel, d *databaseAPI) {
	m.ID = types.StringValue(d.Env + "/" + d.Name)
	m.Environment = types.StringValue(d.Env)
	m.Name = types.StringValue(d.Name)
	m.ServerID = types.StringValue(d.AgentID)
	m.Engine = types.StringValue(d.Engine)
	m.Version = types.StringValue(d.Version)
	m.MemoryMB = types.Int64Value(d.MemoryMB)
	m.StorageID = types.StringValue(d.Storage.ID)
	m.State = types.StringValue(d.State)
	if m.UnmanagedExtensions.IsUnknown() { // known after readOptions; never unknown in state
		m.UnmanagedExtensions = types.SetNull(types.StringType)
	}
	plain := map[string]string{}
	names := []string{}
	if d.Connection != nil {
		plain = d.Connection.Plain
		names = append(names, d.Connection.SecretNames...)
	}
	sort.Strings(names)
	m.Connection, _ = types.MapValueFrom(ctx, types.StringType, plain)
	m.SecretNames, _ = types.ListValueFrom(ctx, types.StringType, names)
	if m.FinalBackup.IsNull() || m.FinalBackup.IsUnknown() {
		m.FinalBackup = types.StringValue("take")
	}
	if m.KeepDays.IsNull() || m.KeepDays.IsUnknown() {
		m.KeepDays = types.Int64Value(7)
	}
}

func (r *databaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m databaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"env": m.Environment.ValueString(), "name": m.Name.ValueString(), "agent_id": m.ServerID.ValueString(), "engine": m.Engine.ValueString(), "storage_id": m.StorageID.ValueString()}
	if v := str(m.Version); v != "" {
		body["version"] = v
	}
	if !m.MemoryMB.IsNull() && !m.MemoryMB.IsUnknown() {
		body["memory_mb"] = m.MemoryMB.ValueInt64()
	}
	// docs/postgres.md §12, docs/data-engines.md §8.1
	if !m.Extensions.IsNull() && !m.Extensions.IsUnknown() && len(m.Extensions.Elements()) > 0 {
		var ext []string
		resp.Diagnostics.Append(m.Extensions.ElementsAs(ctx, &ext, false)...)
		sort.Strings(ext)
		body["extensions"] = ext
	}
	cache := map[string]any{}
	if v := str(m.CachePersistence); v != "" {
		cache["persistence"] = v
	}
	if v := str(m.MaxmemoryPolicy); v != "" {
		cache["maxmemory_policy"] = v
	}
	if len(cache) > 0 {
		body["cache"] = cache
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpCreateDatabase, nil, body, &out)
	if err != nil {
		fail(&resp.Diagnostics, "Creating the database failed", err)
		return
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	werr := r.c.WaitJobs(ctx, ids)
	want := m
	d, gerr := r.get(ctx, &m)
	if gerr == nil {
		r.set(ctx, &m, d)
		// No setting is applied yet: state holds none until it is (a failed apply plans them again).
		created := m
		created.BackupReplicas, created.Retention, created.DrillSchedule, created.ExternalAccess = types.SetNull(types.StringType), nil, nil, nil
		created.PreloadLibraries = types.SetNull(types.StringType)
		resp.Diagnostics.Append(resp.State.Set(ctx, &created)...)
	}
	if werr != nil {
		fail(&resp.Diagnostics, "The database was not created on its server", werr)
		return
	}
	if gerr != nil {
		fail(&resp.Diagnostics, "Reading the database failed", gerr)
		return
	}
	if err := r.applySettings(ctx, &want); err != nil {
		fail(&resp.Diagnostics, "Setting up the database failed", err)
		return
	}
	if err := r.readSettings(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Reading the database's settings failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m databaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	d, err := r.get(ctx, &m)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the database failed", err)
		return
	}
	r.set(ctx, &m, d)
	if err := r.readSettings(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Reading the database's settings failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update changes the version and the backup target in place (jobs, held for passkeys where their class says), then
// the settings the plan manages; final_backup and keep_days only change what destroy (and a promote) does.
func (r *databaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st databaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// What is not in place yet stays as the server has it, so a failed or unapproved step is planned again.
	save := func() {
		if d, err := r.get(ctx, &st); err == nil {
			r.set(ctx, &st, d)
			if r.readSettings(ctx, &st) == nil {
				st.FinalBackup, st.KeepDays = m.FinalBackup, m.KeepDays
				resp.Diagnostics.Append(resp.State.Set(ctx, &st)...)
			}
		}
	}
	if err := r.changeInPlace(ctx, &m); err != nil {
		save()
		fail(&resp.Diagnostics, "Changing the database failed", err)
		return
	}
	if err := r.applyOptions(ctx, &m, &st); err != nil { // docs/postgres.md §12.1, docs/data-engines.md §8.1
		save()
		fail(&resp.Diagnostics, "Changing the database's extensions or cache settings failed", err)
		return
	}
	if err := r.applySettings(ctx, &m); err != nil {
		save()
		fail(&resp.Diagnostics, "Changing the database's settings failed", err)
		return
	}
	d, err := r.get(ctx, &m)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the database failed", err)
		return
	}
	r.set(ctx, &m, d)
	if err := r.readSettings(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Reading the database's settings failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m databaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"confirm": m.Name.ValueString(), "final_backup": m.FinalBackup.ValueString(), "keep_days": m.KeepDays.ValueInt64()}
	if m.FinalBackup.ValueString() == "waive" {
		body["waiver"] = "drop " + m.Name.ValueString() + " without a final backup"
	}
	var out struct {
		Jobs []client.JobRef `json:"jobs"`
	}
	appr, err := r.c.Do(ctx, client.OpDropDatabase, r.params(&m), body, &out)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Dropping the database failed", err)
		return
	}
	ids := jobIDs(out.Jobs)
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		fail(&resp.Diagnostics, "Dropping the database failed on its server", err)
	}
}

func (r *databaseResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<name>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ---------------------------------------------------------------- unrent_database_link

type databaseLinkResource struct{ base }

func newDatabaseLinkResource() resource.Resource { return &databaseLinkResource{} }

type databaseLinkModel struct {
	ID          types.String `tfsdk:"id"`
	Environment types.String `tfsdk:"environment"`
	Database    types.String `tfsdk:"database"`
	Service     types.String `tfsdk:"service"`
	Apply       types.Bool   `tfsdk:"apply"`
	Pooled      types.Bool   `tfsdk:"pooled"`
	Names       types.List   `tfsdk:"names"`
}

func (r *databaseLinkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_link"
}

func (r *databaseLinkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Links a database to a service on the same server: its connection (the password sealed to that server) becomes the service's variables. With `apply` (default) the service is reconfigured at once.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"database":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{dbValidator()}},
			"service":     schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{nameValidator()}},
			"apply":       schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true)},
			"pooled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
				MarkdownDescription: "Through the database's pooler on the service's server (`unrent_database_pooler`): adds `PGPOOLHOST`, `PGPOOLPORT`, `DATABASE_POOL_URL` and `DATABASE_DIRECT_URL`; `DATABASE_URL` stays direct (docs/postgres.md §13)."},
			"names": schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The variables the link set.", PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *databaseLinkResource) applyEnv(ctx context.Context, m *databaseLinkModel) error {
	if !m.Apply.ValueBool() {
		return nil
	}
	var dep struct {
		Deployment *deployment `json:"deployment"`
	}
	appr, err := r.c.Do(ctx, client.OpApplyEnv, client.Params{"env": m.Environment.ValueString(), "name": m.Service.ValueString()}, map[string]any{}, &dep)
	if err != nil {
		return err
	}
	id := ""
	if dep.Deployment != nil {
		id = dep.Deployment.ID
	}
	if appr != nil {
		id = appr.DeploymentID
	}
	_, err = waitDeployment(ctx, r.c, id)
	return err
}

func (r *databaseLinkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m databaseLinkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Linked struct {
			Names []string `json:"names"`
		} `json:"linked"`
	}
	if _, err := r.c.Do(ctx, client.OpLinkDatabase, client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}, linkBody(&m), &out); err != nil {
		fail(&resp.Diagnostics, "Linking the database failed", err)
		return
	}
	m.ID = types.StringValue(m.Environment.ValueString() + "/" + m.Database.ValueString() + "/" + m.Service.ValueString())
	m.Names, _ = types.ListValueFrom(ctx, types.StringType, out.Linked.Names)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if err := r.applyEnv(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Applying the link to the service failed", err)
	}
}

func linkBody(m *databaseLinkModel) map[string]any {
	b := map[string]any{"service": m.Service.ValueString()}
	if m.Pooled.ValueBool() {
		b["pooled"] = true
	}
	return b
}

func (r *databaseLinkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m databaseLinkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var d databaseAPI
	err := r.c.Get(ctx, client.OpGetDatabase, client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}, nil, &d)
	if client.IsNotFound(err) || (err == nil && !contains(d.Links, m.Service.ValueString())) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the database failed", err)
		return
	}
	m.ID = types.StringValue(m.Environment.ValueString() + "/" + m.Database.ValueString() + "/" + m.Service.ValueString())
	if m.Apply.IsNull() || m.Apply.IsUnknown() {
		m.Apply = types.BoolValue(true)
	}
	if m.Pooled.IsNull() || m.Pooled.IsUnknown() {
		m.Pooled = types.BoolValue(false)
	}
	if m.Names.IsNull() || m.Names.IsUnknown() {
		names := []string{}
		if d.Connection != nil {
			for k := range d.Connection.Plain {
				names = append(names, k)
			}
			names = append(names, d.Connection.SecretNames...)
		}
		sort.Strings(names)
		m.Names, _ = types.ListValueFrom(ctx, types.StringType, names)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseLinkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st databaseLinkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	m.Names = st.Names
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseLinkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m databaseLinkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpUnlinkDatabase, client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString(), "name": m.Service.ValueString()}, nil, nil)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Unlinking the database failed", err)
		return
	}
	if err := r.applyEnv(ctx, &m); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Applying the unlink to the service failed", err)
	}
}

func (r *databaseLinkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 3, "<environment>/<database>/<service>", &resp.Diagnostics)
	if p == nil {
		return
	}
	for i, k := range []string{"environment", "database", "service"} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), p[i])...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
