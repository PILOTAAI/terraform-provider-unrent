package provider

// unrent_database_import (docs/source-import.md): import a database from a provider (Neon, Supabase, Vercel, AWS,
// Google Cloud, Azure or any Postgres; or MySQL and MariaDB from AWS, Google Cloud, Azure or anywhere) into an Unrent database, with no dump. The database's server connects to the
// source and copies one consistent snapshot of the chosen schemas and tables into a separate copy, verified table by
// table; with make_live it then replaces the database (an approver signs with a passkey). The source's password is
// write-only: sealed here to the database's server (source.import, bound to host:port and user) after the server's
// signature over its key is checked, never in the plan or the state.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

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
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type databaseImportResource struct{ base }

func newDatabaseImportResource() resource.Resource { return &databaseImportResource{} }

type databaseImportModel struct {
	ID             types.String `tfsdk:"id"`
	Environment    types.String `tfsdk:"environment"`
	Database       types.String `tfsdk:"database"`
	SourceProvider types.String `tfsdk:"source_provider"`
	Host           types.String `tfsdk:"host"`
	Port           types.Int64  `tfsdk:"port"`
	SourceDatabase types.String `tfsdk:"source_database"`
	User           types.String `tfsdk:"user"`
	CA             types.String `tfsdk:"ca"`
	CustomCA       types.String `tfsdk:"custom_ca"`
	PasswordWO     types.String `tfsdk:"password_wo"`
	Schemas        types.List   `tfsdk:"schemas"`
	Tables         types.List   `tfsdk:"tables"`
	Exclude        types.List   `tfsdk:"exclude"`
	Keys           types.List   `tfsdk:"keys"`
	ExcludeKeys    types.List   `tfsdk:"exclude_keys"`
	PlanJSON       types.String `tfsdk:"plan_json"`
	SkipPolicies   types.Bool   `tfsdk:"skip_policies"`
	Write          types.String `tfsdk:"write"`
	OnExisting     types.Map    `tfsdk:"on_existing"`
	Sync           types.Bool   `tfsdk:"sync"`
	Network        types.String `tfsdk:"network"`
	SSHHost        types.String `tfsdk:"ssh_host"`
	SSHPort        types.Int64  `tfsdk:"ssh_port"`
	SSHUser        types.String `tfsdk:"ssh_user"`
	SSHPublicKey   types.String `tfsdk:"ssh_public_key"`
	SSHHostKey     types.String `tfsdk:"ssh_host_key"`
	TTLHours       types.Int64  `tfsdk:"ttl_hours"`
	MakeLive       types.Bool   `tfsdk:"make_live"`
	State          types.String `tfsdk:"state"`
	Rows           types.Int64  `tfsdk:"rows"`
	TableCount     types.Int64  `tfsdk:"table_count"`
	Inserted       types.Int64  `tfsdk:"inserted"`
	Updated        types.Int64  `tfsdk:"updated"`
	Kept           types.Int64  `tfsdk:"kept"`
}

// mergeAPI is what adding did, or would do in the rehearsal.
type mergeAPI struct {
	Inserted int64 `json:"inserted"`
	Updated  int64 `json:"updated"`
	Kept     int64 `json:"kept"`
}

type importAPI struct {
	ImportID string `json:"import_id"`
	State    string `json:"state"`
	Mode     string `json:"mode"`
	Checks   []struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
		Title  string `json:"title"`
		Remedy string `json:"remedy"`
	} `json:"checks"`
	SSH *struct {
		PublicKey string `json:"public_key"`
		HostKey   string `json:"host_key"`
	} `json:"ssh"`
	Issues []struct {
		Message  string `json:"message"`
		Blocking bool   `json:"blocking"`
	} `json:"issues"`
	Copy *struct {
		Rows       int64  `json:"rows"`
		TableCount *int64 `json:"table_count"`
	} `json:"copy"`
	Rehearsal *mergeAPI `json:"rehearsal"`
	Merge     *mergeAPI `json:"merge"`
	Error     string    `json:"error"`
	Jobs      struct {
		Live *struct {
			JobID string `json:"job_id"`
			State string `json:"state"`
		} `json:"live"`
	} `json:"jobs"`
}

func (r *databaseImportResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_import"
}

func (r *databaseImportResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	list := []planmodifier.List{listplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Imports a database from a provider into an Unrent database, with no dump: into Postgres from Neon, Supabase, Vercel, AWS, Google Cloud, Azure or any Postgres; into MySQL or MariaDB from AWS RDS or Aurora, Google Cloud SQL, Azure or any MySQL or MariaDB; into Valkey or Redis from Upstash, Redis Cloud, Azure Cache for Redis or any Redis, Valkey or KeyDB reachable over TLS (chosen by `keys` patterns): the database's server connects to the source, copies one consistent snapshot of the chosen schemas and tables into a separate copy and verifies every table. With `make_live` the copy then replaces the database (an approver signs with a passkey; it can be rolled back in the console for 7 days). With `write = \"add\"` (Postgres) the copy is added to the database's data instead: rehearsed on a clone first (`inserted`, `updated` and `kept` say what it would do), then, with `make_live`, added in one transaction. The source is only read. The password is write-only: sealed to the database's server, never in the plan or the state. Any change but `make_live` starts a new import. Deleting the resource cancels an import that is not live; a live one stays." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id":              schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "The import (`si_…`)."},
			"environment":     schema.StringAttribute{Required: true, PlanModifiers: replace},
			"database":        schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The Unrent database (Postgres, MySQL, MariaDB, Valkey or Redis) to fill; its engine decides the source's (MariaDB sources fill MySQL-family databases too; Redis, Valkey and KeyDB sources fill Valkey and Redis databases)."},
			"source_provider": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf("neon", "supabase", "vercel", "aws", "gcp", "azure", "upstash", "redis-cloud", "other")}},
			"host":            schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The source's host name (not an IP address: its certificate names the host). Neon: the direct host, without `-pooler`; Supabase: the Session pooler; Vercel: the host of `DATABASE_URL_UNPOOLED`."},
			"port":            schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplace()}, MarkdownDescription: "The source's port: 5432 for Postgres, 3306 for MySQL and MariaDB, 6379 for Redis when not set (Azure Cache for Redis: 6380)."},
			"source_database": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The source database's name; for a Redis source its number (`\"0\"` on most providers)."},
			"user":            schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "A user that can read every table (a read-only user is best); for a Redis source `default` unless the provider gave another."},
			"ca":              schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "Who signed the source's certificate: `system` (a public CA; the default), `aws-rds`, `supabase` or `custom` (with `custom_ca`). Defaults by provider.", Validators: []validator.String{stringvalidator.OneOf("system", "aws-rds", "supabase", "custom")}},
			"custom_ca":       schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "PEM certificate(s) of the CA, with `ca = \"custom\"` (Google Cloud SQL or Memorystore: the instance's server CA; Redis Cloud: `redis_ca.pem`)."},
			"password_wo":     schema.StringAttribute{Required: true, WriteOnly: true, Sensitive: true, MarkdownDescription: "Write-only (Terraform/OpenTofu ≥ 1.11); sealed to the database's server for this host, port and user."},
			"schemas":         schema.ListAttribute{Optional: true, ElementType: types.StringType, PlanModifiers: list, MarkdownDescription: "Copy every table of these schemas. With neither `schemas`, `tables` nor `plan_json`: every schema but the provider's own."},
			"tables":          schema.ListAttribute{Optional: true, ElementType: types.StringType, PlanModifiers: list, MarkdownDescription: "Copy these tables (`schema.table`)."},
			"exclude":         schema.ListAttribute{Optional: true, ElementType: types.StringType, PlanModifiers: list, MarkdownDescription: "Leave these tables out (`schema.table`)."},
			"keys":            schema.ListAttribute{Optional: true, ElementType: types.StringType, PlanModifiers: list, MarkdownDescription: "A Redis source: copy the keys matching these patterns (Redis globs such as `user:*`; `*`, the default, is every key)."},
			"exclude_keys":    schema.ListAttribute{Optional: true, ElementType: types.StringType, PlanModifiers: list, MarkdownDescription: "A Redis source: leave out the keys matching these patterns (`tmp:*`)."},
			"plan_json":       schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "The whole selection as JSON (`jsonencode({...})`): schemas, tables with `data`, `exclude_columns` and typed `where` conditions, `foreign_keys`, `policies`. Instead of `schemas`, `tables` and `exclude`."},
			"skip_policies":   schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()}, MarkdownDescription: "Leave row-level security policies out (needed when they name roles this database lacks, such as Supabase's)."},
			"write": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("replace"), PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf("replace", "add")},
				MarkdownDescription: "`replace` (the default): the copy replaces the database. `add` (Postgres databases): the copy is added to the database's data; a table it does not have is created, one it has follows `on_existing`."},
			"on_existing": schema.MapAttribute{Optional: true, ElementType: types.StringType, PlanModifiers: []planmodifier.Map{mapplanmodifier.RequiresReplace()},
				MarkdownDescription: "With `write = \"add\"`: for each `schema.table` the database already has, `append` (the default: rows whose key is already there are kept as they are), `upsert` (rows with the same primary key are updated) or `skip` (the table is left as it is)."},
			"sync": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
				MarkdownDescription: "After the copy, keep it in sync with the source until `make_live`, so nothing written meanwhile is lost; the apply ends with `state = \"syncing\"`. Postgres 10+ sources follow by logical replication (logical replication on, a primary key on every table, no row filters); `make_live` catches up (10 minutes at most), compares every table's row count, carries sequences over and removes the slot at the source. MySQL and MariaDB sources follow by binary log replication (`binlog_format = ROW`, `binlog_row_image = FULL`, a user with `REPLICATION SLAVE` and `REPLICATION CLIENT`, a primary key on every table); `make_live` waits until the copy applied everything and compares counts. Redis sources follow keyspace notifications (`notify-keyspace-events` `KA`, or a user that may set it); `make_live` waits for a quiet moment and reconciles every key. Not with `write = \"add\"`."},
			"network": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("public"), PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf("public", "private", "ssh")},
				MarkdownDescription: "How the database's server reaches the source: `public` (over the internet, public addresses only; the default), `private` (a private network the server is part of, such as the same VPC or a peering: private addresses allowed, never loopback, link-local or a metadata address) or `ssh` (through the bastion in `ssh_host`). TLS to the source is verified end to end either way."},
			"ssh_host": schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "With `network = \"ssh\"`: the bastion's public host name or IPv4 address."},
			"ssh_port": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(22), PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}, MarkdownDescription: "With `network = \"ssh\"`: the bastion's SSH port."},
			"ssh_user": schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "With `network = \"ssh\"`: the user the server signs in as on the bastion (`ec2-user`, `ubuntu`, …)."},
			"ssh_public_key": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "With `network = \"ssh\"`: the server's own key for this import, to add to the bastion user's `authorized_keys`. The first apply stops at `state = \"check_failed\"` with a warning until the key is there; add it (for example with your bastion's own resource) and apply again: the checks run again and the import goes on."},
			"ssh_host_key": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "With `network = \"ssh\"`: the bastion's host key fingerprint, pinned on first use."},
			"inserted":     schema.Int64Attribute{Computed: true, MarkdownDescription: "With `write = \"add\"`: rows inserted (by the rehearsal until `make_live`, then by adding)."},
			"updated":      schema.Int64Attribute{Computed: true, MarkdownDescription: "With `write = \"add\"`: rows updated (`upsert`)."},
			"kept":         schema.Int64Attribute{Computed: true, MarkdownDescription: "With `write = \"add\"`: rows already there and kept as they were."},
			"ttl_hours":    schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(72), PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}, MarkdownDescription: "How long the copy waits to be made live (1–168)."},
			"make_live":    schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "Replace the database with the verified copy (an approver signs with a passkey). Set it in a second apply after looking at the copy, or from the start."},
			"state":        schema.StringAttribute{Computed: true, MarkdownDescription: "copied, live, …"},
			"rows":         schema.Int64Attribute{Computed: true, MarkdownDescription: "Rows copied and verified (a Redis source: keys copied)."},
			"table_count":  schema.Int64Attribute{Computed: true},
		},
	}
}

func (r *databaseImportResource) params(m *databaseImportModel) client.Params {
	return client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}
}

func listStrings(ctx context.Context, l types.List) []string {
	if l.IsNull() || l.IsUnknown() {
		return nil
	}
	var out []string
	_ = l.ElementsAs(ctx, &out, false)
	return out
}

// adding sets a selection's write mode and per-table rules.
func (r *databaseImportResource) adding(ctx context.Context, m *databaseImportModel, p map[string]any) (map[string]any, error) {
	rules := map[string]string{}
	if !m.OnExisting.IsNull() && !m.OnExisting.IsUnknown() {
		_ = m.OnExisting.ElementsAs(ctx, &rules, false)
	}
	if str(m.Write) != "add" {
		if len(rules) > 0 {
			return nil, errors.New("on_existing is used only with write = \"add\"")
		}
		return p, nil
	}
	p["write"] = "add"
	var tables []any
	switch ts := p["tables"].(type) {
	case []any:
		tables = ts
	case []map[string]any:
		for _, t := range ts {
			tables = append(tables, t)
		}
	}
	seen := map[string]bool{}
	for _, t := range tables {
		if x, ok := t.(map[string]any); ok {
			if name, _ := x["table"].(string); rules[name] != "" {
				x["on_existing"] = rules[name]
				seen[name] = true
			}
		}
	}
	keys := make([]string, 0, len(rules))
	for k, v := range rules {
		if v != "skip" && v != "append" && v != "upsert" {
			return nil, fmt.Errorf("on_existing[%q]: skip, append or upsert", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !seen[k] {
			tables = append(tables, map[string]any{"table": k, "on_existing": rules[k]})
		}
	}
	if len(tables) > 0 {
		p["tables"] = tables
	}
	return p, nil
}

// writeMode sets a selection's write mode, per-table rules and keeping in sync.
func (r *databaseImportResource) writeMode(ctx context.Context, m *databaseImportModel, p map[string]any) (map[string]any, error) {
	p, err := r.adding(ctx, m, p)
	if err != nil || !m.Sync.ValueBool() {
		return p, err
	}
	if str(m.Write) == "add" {
		return nil, errors.New("sync replaces the database when it goes live; it does not go with write = \"add\"")
	}
	p["sync"] = true
	return p, nil
}

// selection is the plan the resource asks for (nil: the server's default, every schema but the provider's own).
func (r *databaseImportResource) selection(ctx context.Context, m *databaseImportModel) (map[string]any, error) {
	p, err := r.baseSelection(ctx, m)
	if p == nil || err != nil {
		if err == nil && (str(m.Write) == "add" || m.Sync.ValueBool() || (!m.OnExisting.IsNull() && len(m.OnExisting.Elements()) > 0)) {
			_, err = r.writeMode(ctx, m, map[string]any{}) // checked now; applied to the default selection after the checks
		}
		return p, err
	}
	return r.writeMode(ctx, m, p)
}

func (r *databaseImportResource) baseSelection(ctx context.Context, m *databaseImportModel) (map[string]any, error) {
	if k, x := listStrings(ctx, m.Keys), listStrings(ctx, m.ExcludeKeys); len(k)+len(x) > 0 {
		if str(m.PlanJSON) != "" || len(listStrings(ctx, m.Schemas))+len(listStrings(ctx, m.Tables))+len(listStrings(ctx, m.Exclude)) > 0 {
			return nil, errors.New("keys and exclude_keys (a Redis source) go without plan_json, schemas, tables and exclude")
		}
		if len(k) == 0 {
			k = []string{"*"}
		}
		p := map[string]any{"keys": k}
		if len(x) > 0 {
			p["exclude_keys"] = x
		}
		return p, nil
	}
	if s := str(m.PlanJSON); s != "" {
		if len(listStrings(ctx, m.Schemas))+len(listStrings(ctx, m.Tables))+len(listStrings(ctx, m.Exclude)) > 0 {
			return nil, errors.New("plan_json or schemas/tables/exclude, not both")
		}
		var p map[string]any
		if err := json.Unmarshal([]byte(s), &p); err != nil {
			return nil, fmt.Errorf("plan_json: %w", err)
		}
		if m.SkipPolicies.ValueBool() {
			p["policies"] = "skip"
		}
		return p, nil
	}
	p := map[string]any{}
	if s := listStrings(ctx, m.Schemas); len(s) > 0 {
		p["schemas"] = s
	}
	if t := listStrings(ctx, m.Tables); len(t) > 0 {
		ts := make([]map[string]any, 0, len(t))
		for _, x := range t {
			ts = append(ts, map[string]any{"table": x})
		}
		p["tables"] = ts
	}
	if e := listStrings(ctx, m.Exclude); len(e) > 0 {
		p["exclude"] = e
	}
	if len(p) == 0 {
		return nil, nil
	}
	if m.SkipPolicies.ValueBool() {
		p["policies"] = "skip"
	}
	return p, nil
}

// wait follows the import until the server is done with the step in flight.
func (r *databaseImportResource) wait(ctx context.Context, m *databaseImportModel, id string) (*importAPI, error) {
	p := r.params(m)
	p["import"] = id
	for i := 0; ; i++ {
		var v importAPI
		if err := r.c.Get(ctx, client.OpGetSourceImport, p, nil, &v); err != nil {
			return nil, err
		}
		switch {
		case v.State == "checking", v.State == "copying", v.State == "rehearsing", v.State == "going_live", v.State == "rolling_back",
			v.State == "copied" && str(m.Write) == "add": // the rehearsal starts by itself
			if err := r.c.Tick(ctx, i); err != nil {
				return nil, err
			}
			continue
		}
		return &v, nil
	}
}

func importProblem(v *importAPI) error {
	var lines []string
	for _, c := range v.Checks {
		if c.Status == "fail" {
			lines = append(lines, c.Title+": "+c.Remedy)
		}
	}
	for _, i := range v.Issues {
		if i.Blocking {
			lines = append(lines, i.Message)
		}
	}
	if len(lines) == 0 && v.Error != "" {
		lines = append(lines, v.Error)
	}
	return fmt.Errorf("the import %s is %s:\n- %s\nNothing changed in the database.", v.ImportID, strings.ReplaceAll(v.State, "_", " "), strings.Join(lines, "\n- "))
}

func (r *databaseImportResource) set(m *databaseImportModel, v *importAPI) {
	m.ID = types.StringValue(v.ImportID)
	m.State = types.StringValue(v.State)
	if v.SSH != nil && v.SSH.PublicKey != "" {
		m.SSHPublicKey = types.StringValue(v.SSH.PublicKey)
	} else if m.SSHPublicKey.IsUnknown() {
		m.SSHPublicKey = types.StringNull()
	}
	if v.SSH != nil && v.SSH.HostKey != "" {
		m.SSHHostKey = types.StringValue(v.SSH.HostKey)
	} else if m.SSHHostKey.IsUnknown() {
		m.SSHHostKey = types.StringNull()
	}
	m.Rows = types.Int64Null()
	m.TableCount = types.Int64Null()
	if v.Copy != nil {
		m.Rows = types.Int64Value(v.Copy.Rows)
		if v.Copy.TableCount != nil {
			m.TableCount = types.Int64Value(*v.Copy.TableCount)
		}
	}
	m.Inserted, m.Updated, m.Kept = types.Int64Null(), types.Int64Null(), types.Int64Null()
	mg := v.Merge
	if mg == nil {
		mg = v.Rehearsal
	}
	if mg != nil && v.Mode == "add" {
		m.Inserted, m.Updated, m.Kept = types.Int64Value(mg.Inserted), types.Int64Value(mg.Updated), types.Int64Value(mg.Kept)
	}
}

func (r *databaseImportResource) goLive(ctx context.Context, m *databaseImportModel) (*importAPI, error) {
	p := r.params(m)
	p["import"] = m.ID.ValueString()
	var v importAPI
	if _, err := r.c.Do(ctx, client.OpMakeSourceImportLive, p, map[string]any{"confirm": m.Database.ValueString()}, &v); err != nil {
		return nil, err
	}
	if v.Jobs.Live != nil && v.Jobs.Live.State == "pending_approval" {
		tflog.Info(ctx, fmt.Sprintf("making %s/%s live waits for an approver's passkey: open the Approvals page in the Unrent console", m.Environment.ValueString(), m.Database.ValueString()))
	}
	w, err := r.wait(ctx, m, m.ID.ValueString())
	if err != nil {
		return nil, err
	}
	if w.State != "live" {
		return w, importProblem(w)
	}
	return w, nil
}

func (r *databaseImportResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m databaseImportModel
	var pw types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo"), &pw)...)
	if resp.Diagnostics.HasError() {
		return
	}
	sel, err := r.selection(ctx, &m)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("plan_json"), "Invalid selection", err.Error())
		return
	}
	var l struct {
		SourceEngine string        `json:"source_engine"`
		Server       *serverKeyAPI `json:"server"`
	}
	if err := r.c.Get(ctx, client.OpListSourceImports, r.params(&m), nil, &l); err != nil {
		fail(&resp.Diagnostics, "Reading the database's imports failed", err)
		return
	}
	if l.Server == nil || l.Server.recipient() == "" {
		resp.Diagnostics.AddError("The database's server cannot receive a sealed password", "It was removed, or its join is not confirmed.")
		return
	}
	trust := newSealTrust(ctx, r.c, nil)
	err = trust.recipients([]recipientClaim{l.Server.claim()})
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Sealing the source's password failed", err)
		return
	}
	engine := l.SourceEngine
	if engine == "" {
		engine = "postgres"
	}
	host := strings.ToLower(m.Host.ValueString())
	port := m.Port.ValueInt64()
	if m.Port.IsNull() || m.Port.IsUnknown() || port == 0 {
		port = map[string]int64{"mysql": 3306, "redis": 6379}[engine]
		if port == 0 {
			port = 5432
		}
	}
	m.Port = types.Int64Value(port)
	if engine != "postgres" && str(m.CA) == "supabase" {
		resp.Diagnostics.AddAttributeError(path.Root("ca"), "supabase is Supabase's Postgres CA", "This database is not Postgres: use system, aws-rds (MySQL) or custom.")
		return
	}
	if engine == "redis" {
		if str(m.CA) == "aws-rds" {
			resp.Diagnostics.AddAttributeError(path.Root("ca"), "aws-rds is the RDS and Aurora CA", "ElastiCache uses a public CA: use system, or custom.")
			return
		}
		if sel != nil && sel["keys"] == nil {
			resp.Diagnostics.AddAttributeError(path.Root("keys"), "A Redis source is chosen by keys", "This database is Valkey or Redis: choose keys and exclude_keys patterns, not schemas, tables or plan_json.")
			return
		}
		if sel == nil {
			sel = map[string]any{"keys": []string{"*"}}
		}
	} else if sel != nil && sel["keys"] != nil {
		resp.Diagnostics.AddAttributeError(path.Root("keys"), "keys are for a Redis source", "This database takes tables: use schemas, tables or plan_json.")
		return
	}
	sealed, err := client.SealBound(l.Server.recipient(), client.Binding{Org: r.c.Org, Env: m.Environment.ValueString(), Kind: "source.import", Name: "password", Host: fmt.Sprintf("%s:%d", host, port), User: m.User.ValueString()}, str(pw)) // NV-28, F-09
	if err != nil {
		fail(&resp.Diagnostics, "Sealing the source's password failed", err)
		return
	}
	ca := str(m.CA)
	if ca == "" && engine == "redis" {
		ca = map[string]string{"redis-cloud": "custom", "gcp": "custom"}[m.SourceProvider.ValueString()]
		if ca == "" {
			ca = "system"
		}
	}
	if ca == "" {
		ca = map[string]string{"aws": "aws-rds", "supabase": "supabase", "gcp": "custom"}[m.SourceProvider.ValueString()]
		if ca == "" {
			ca = "system"
		}
	}
	src := map[string]any{"engine": engine, "host": host, "port": port, "database": m.SourceDatabase.ValueString(), "user": m.User.ValueString(), "ca": ca}
	switch net := str(m.Network); net {
	case "", "public":
		if str(m.SSHHost) != "" || str(m.SSHUser) != "" {
			resp.Diagnostics.AddAttributeError(path.Root("ssh_host"), "A bastion goes with network = \"ssh\"", "Set network = \"ssh\", or leave ssh_host and ssh_user out.")
			return
		}
	case "private":
		if str(m.SSHHost) != "" || str(m.SSHUser) != "" {
			resp.Diagnostics.AddAttributeError(path.Root("ssh_host"), "A bastion goes with network = \"ssh\"", "Set network = \"ssh\", or leave ssh_host and ssh_user out.")
			return
		}
		src["network"] = "private"
	case "ssh":
		if str(m.SSHHost) == "" || str(m.SSHUser) == "" {
			resp.Diagnostics.AddAttributeError(path.Root("ssh_host"), "The bastion is required", "With network = \"ssh\", give ssh_host and ssh_user (and ssh_port when it is not 22).")
			return
		}
		sp := m.SSHPort.ValueInt64()
		if m.SSHPort.IsNull() || m.SSHPort.IsUnknown() || sp == 0 {
			sp = 22
		}
		src["network"] = "ssh"
		src["ssh"] = map[string]any{"host": strings.TrimSuffix(strings.ToLower(str(m.SSHHost)), "."), "port": sp, "user": str(m.SSHUser)}
	}
	if ca == "custom" {
		if str(m.CustomCA) == "" {
			resp.Diagnostics.AddAttributeError(path.Root("custom_ca"), "custom_ca is required", "With ca = \"custom\" (the default for Google Cloud SQL, Memorystore and Redis Cloud), give the CA's PEM certificate.")
			return
		}
		src["custom_ca"] = str(m.CustomCA)
	}
	body := map[string]any{"provider": m.SourceProvider.ValueString(), "source": src, "sealed_password": sealed}
	if sel != nil {
		body["plan"] = sel
	}
	var created importAPI
	if _, err := r.c.Do(ctx, client.OpStartSourceImport, r.params(&m), body, &created); err != nil {
		fail(&resp.Diagnostics, "Starting the import failed", err)
		return
	}
	m.ID = types.StringValue(created.ImportID)
	m.SSHPublicKey, m.SSHHostKey = types.StringNull(), types.StringNull()
	v, err := r.wait(ctx, &m, created.ImportID)
	if err == nil && waitsForBastionKey(v) {
		r.set(&m, v)
		resp.Diagnostics.AddWarning("Add the server's key to the bastion, then apply again", bastionKeyText(&m))
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
		return
	}
	v, err = r.proceed(ctx, &m, sel != nil, v, err)
	if v != nil {
		r.set(&m, v)
	}
	if err != nil {
		// Saved as it is, so the next apply or a destroy finds it (a failed import is cancelled on destroy).
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
		fail(&resp.Diagnostics, "Importing the database failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// proceed takes a checked import on: the default selection when none was given, the copy (and its rehearsal or
// sync), then going live when asked.
func (r *databaseImportResource) proceed(ctx context.Context, m *databaseImportModel, hasSel bool, v *importAPI, err error) (*importAPI, error) {
	if err == nil && v.State == "checked" && !hasSel {
		// No selection given: check the server's default one (every schema but the provider's own) as the plan.
		v, err = r.checkDefault(ctx, m)
	}
	if err == nil && v.State != "checked" {
		err = importProblem(v)
	}
	if err == nil {
		p := r.params(m)
		p["import"] = m.ID.ValueString()
		if _, err = r.c.Do(ctx, client.OpCopySourceImport, p, map[string]any{"ttl_hours": m.TTLHours.ValueInt64()}, nil); err == nil {
			ready := "copied"
			if str(m.Write) == "add" {
				ready = "rehearsed"
			} else if m.Sync.ValueBool() {
				ready = "syncing"
			}
			if v, err = r.wait(ctx, m, m.ID.ValueString()); err == nil && v.State != ready {
				err = importProblem(v)
			}
		}
	}
	if err == nil && m.MakeLive.ValueBool() {
		v, err = r.goLive(ctx, m)
	}
	return v, err
}

// waitsForBastionKey: the checks failed only because the bastion does not know the server's key yet.
func waitsForBastionKey(v *importAPI) bool {
	if v == nil || v.State != "check_failed" || v.SSH == nil || v.SSH.PublicKey == "" {
		return false
	}
	for _, c := range v.Checks {
		if c.Reason == "ssh_auth" {
			return true
		}
	}
	return false
}

func bastionKeyText(m *databaseImportModel) string {
	return fmt.Sprintf("On %s, add this line to ~%s/.ssh/authorized_keys (it is also the ssh_public_key attribute), then run apply again; the checks run again and the import goes on:\n%s",
		str(m.SSHHost), str(m.SSHUser), m.SSHPublicKey.ValueString())
}

// ModifyPlan: an import waiting for its key on the bastion is checked again by the next apply.
func (r *databaseImportResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var prior databaseImportModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() || prior.State.ValueString() != "check_failed" || str(prior.Network) != "ssh" {
		return
	}
	// Everything the re-check and the copy set is known only after the apply.
	for _, a := range []string{"state", "ssh_host_key"} {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(a), types.StringUnknown())...)
	}
	for _, a := range []string{"rows", "table_count", "inserted", "updated", "kept"} {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(a), types.Int64Unknown())...)
	}
}

// checkDefault runs the checks again with every schema the server listed but the provider's own as the selection.
func (r *databaseImportResource) checkDefault(ctx context.Context, m *databaseImportModel) (*importAPI, error) {
	p := r.params(m)
	p["import"] = m.ID.ValueString()
	var full struct {
		SourceInfo *struct {
			Schemas []string `json:"schemas"`
		} `json:"source_info"`
		InternalSchemas map[string]string `json:"internal_schemas"`
	}
	if err := r.c.Get(ctx, client.OpGetSourceImport, p, nil, &full); err != nil {
		return nil, err
	}
	var schemas []string
	if full.SourceInfo != nil {
		for _, s := range full.SourceInfo.Schemas {
			if _, internal := full.InternalSchemas[s]; !internal {
				schemas = append(schemas, s)
			}
		}
	}
	if len(schemas) == 0 {
		return nil, errors.New("the source has no tables outside the provider's own schemas; name them with tables or plan_json")
	}
	plan := map[string]any{"schemas": schemas}
	if m.SkipPolicies.ValueBool() {
		plan["policies"] = "skip"
	}
	plan, err := r.writeMode(ctx, m, plan)
	if err != nil {
		return nil, err
	}
	if _, err := r.c.Do(ctx, client.OpCheckSourceImport, p, map[string]any{"plan": plan}, nil); err != nil {
		return nil, err
	}
	return r.wait(ctx, m, m.ID.ValueString())
}

func (r *databaseImportResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m databaseImportModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p := r.params(&m)
	p["import"] = m.ID.ValueString()
	var v importAPI
	err := r.c.Get(ctx, client.OpGetSourceImport, p, nil, &v)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the import failed", err)
		return
	}
	// An import that ended without going live is gone: the next apply starts a new one.
	if v.State == "cancelled" || v.State == "expired" || v.State == "rolled_back" {
		resp.State.RemoveResource(ctx)
		return
	}
	r.set(&m, &v)
	if v.State != "live" && v.State != "going_live" {
		m.MakeLive = types.BoolValue(false)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseImportResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior databaseImportModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m.ID, m.State, m.Rows, m.TableCount = prior.ID, prior.State, prior.Rows, prior.TableCount
	m.Inserted, m.Updated, m.Kept = prior.Inserted, prior.Updated, prior.Kept
	m.SSHPublicKey, m.SSHHostKey = prior.SSHPublicKey, prior.SSHHostKey
	if prior.State.ValueString() == "check_failed" && str(prior.Network) == "ssh" {
		// Waiting for the key on the bastion: check again with the same selection, then go on.
		p := r.params(&m)
		p["import"] = m.ID.ValueString()
		v, err := (*importAPI)(nil), error(nil)
		if _, err = r.c.Do(ctx, client.OpCheckSourceImport, p, map[string]any{}, nil); err == nil {
			v, err = r.wait(ctx, &m, m.ID.ValueString())
		}
		if err == nil && waitsForBastionKey(v) {
			r.set(&m, v)
			resp.Diagnostics.AddWarning("The bastion still refuses the server's key", bastionKeyText(&m))
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			return
		}
		var cur struct {
			Plan map[string]any `json:"plan"`
		}
		if err == nil {
			err = r.c.Get(ctx, client.OpGetSourceImport, p, nil, &cur)
		}
		v, err = r.proceed(ctx, &m, cur.Plan != nil, v, err)
		if v != nil {
			r.set(&m, v)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
		if err != nil {
			fail(&resp.Diagnostics, "Importing the database failed", err)
		}
		return
	}
	if m.MakeLive.ValueBool() && prior.State.ValueString() != "live" {
		v, err := r.goLive(ctx, &m)
		if v != nil {
			r.set(&m, v)
		}
		if err != nil {
			fail(&resp.Diagnostics, "Making the copy live failed", err)
			return
		}
	} else if !m.MakeLive.ValueBool() && prior.State.ValueString() == "live" {
		resp.Diagnostics.AddWarning("The import is already live", "Setting make_live = false does not undo it. Roll back in the console (Databases → the database → Import from a provider) within 7 days, or restore a backup.")
		m.MakeLive = types.BoolValue(true)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databaseImportResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m databaseImportModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.State.ValueString() == "live" {
		resp.Diagnostics.AddWarning("The imported data stays", "Removing unrent_database_import does not change the database; the copy is live.")
		return
	}
	p := r.params(&m)
	p["import"] = m.ID.ValueString()
	_, err := r.c.Do(ctx, client.OpCancelSourceImport, p, map[string]any{}, nil)
	var ce *client.Error
	if err != nil && !client.IsNotFound(err) && !(errors.As(err, &ce) && ce.Status == 409) {
		fail(&resp.Diagnostics, "Cancelling the import failed", err)
	}
}
