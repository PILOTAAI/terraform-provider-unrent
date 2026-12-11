package provider

// docs/postgres.md §13: unrent_database_pooler, a Postgres database's PgBouncer pooler on a server (the database's own
// for the write pool, its replica's for a read pool). Created and changed in place by setDatabasePooler (db.pooler.set,
// mutate; the provider waits for the job), destroyed by removeDatabasePooler (refused while a linked service uses its
// names: destroy or change the pooled unrent_database_link first, which Terraform's dependency order does when the link
// refers to this resource). Its server and pool replace it; mode and sizes change in place within the connection budget
// the API checks.

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type databasePoolersAPI struct {
	Poolers []struct {
		AgentID         string  `json:"agent_id"`
		Upstream        string  `json:"upstream"`
		Mode            string  `json:"mode"`
		MaxClientConn   int64   `json:"max_client_conn"`
		PoolSize        int64   `json:"pool_size"`
		ReservePoolSize int64   `json:"reserve_pool_size"`
		State           string  `json:"state"`
		Error           *string `json:"error"`
		Host            string  `json:"host"`
		Port            int64   `json:"port"`
	} `json:"poolers"`
}

type databasePoolerModel struct {
	ID              types.String `tfsdk:"id"`
	Environment     types.String `tfsdk:"environment"`
	Database        types.String `tfsdk:"database"`
	ServerID        types.String `tfsdk:"server_id"`
	Upstream        types.String `tfsdk:"upstream"`
	Mode            types.String `tfsdk:"mode"`
	MaxClientConn   types.Int64  `tfsdk:"max_client_conn"`
	PoolSize        types.Int64  `tfsdk:"pool_size"`
	ReservePoolSize types.Int64  `tfsdk:"reserve_pool_size"`
	Host            types.String `tfsdk:"host"`
	Port            types.Int64  `tfsdk:"port"`
}

type databasePoolerResource struct{ base }

func newDatabasePoolerResource() resource.Resource { return &databasePoolerResource{} }

func (r *databasePoolerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_pooler"
}

func (r *databasePoolerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A Postgres database's PgBouncer connection pooler on a server: `pool.<database>` on port 6432 of the environment network, " +
			"TLS required, the app role's own password (SCRAM) through it. A write pool (`upstream = \"primary\"`) runs on the database's server, a read pool " +
			"(`\"replica\"`) on its replica's. Link a service through it with `unrent_database_link.pooled`: it gets `DATABASE_POOL_URL` and `DATABASE_DIRECT_URL` " +
			"beside the direct `DATABASE_URL` (keep migrations, `LISTEN` and advisory locks on the direct one). pool_size + reserve_pool_size of every pooler, five " +
			"connections per direct link and ten reserved must fit the database's max_connections (the API refuses otherwise).",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"database":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{dbValidator()}},
			"server_id":   schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{agentValidator()}, MarkdownDescription: "The server the pooler runs on: the database's (a write pool) or its replica's (a read pool)."},
			"upstream": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("primary"), PlanModifiers: replace,
				Validators: []validator.String{stringvalidator.OneOf("primary", "replica")}},
			"mode": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("transaction"),
				Validators: []validator.String{stringvalidator.OneOf("transaction", "session")}, MarkdownDescription: "`transaction` (default) or `session`; `statement` is not offered."},
			"max_client_conn":   schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(500), Validators: []validator.Int64{int64validator.Between(10, 5000)}},
			"pool_size":         schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(20), Validators: []validator.Int64{int64validator.Between(1, 100)}},
			"reserve_pool_size": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0), Validators: []validator.Int64{int64validator.Between(0, 10)}},
			"host":              schema.StringAttribute{Computed: true, MarkdownDescription: "The pooler's host on the environment network (`pool.<database>`)."},
			"port":              schema.Int64Attribute{Computed: true},
		},
	}
}

func (r *databasePoolerResource) params(m *databasePoolerModel) client.Params {
	return client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString(), "agent": m.ServerID.ValueString()}
}

// read finds the pooler in the database's view (nil: none on that server).
func (r *databasePoolerResource) read(ctx context.Context, m *databasePoolerModel) (bool, error) {
	var v databasePoolersAPI
	if err := r.c.Get(ctx, client.OpGetDatabasePoolers, client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}, nil, &v); err != nil {
		return false, err
	}
	for _, p := range v.Poolers {
		if p.AgentID != m.ServerID.ValueString() || p.Upstream != m.Upstream.ValueString() {
			continue
		}
		if p.State == "failed" {
			msg := "failed"
			if p.Error != nil {
				msg = *p.Error
			}
			return false, fmt.Errorf("the pooler failed on its server: %s", msg)
		}
		m.Mode, m.MaxClientConn, m.PoolSize, m.ReservePoolSize = types.StringValue(p.Mode), types.Int64Value(p.MaxClientConn), types.Int64Value(p.PoolSize), types.Int64Value(p.ReservePoolSize)
		m.Host, m.Port = types.StringValue(p.Host), types.Int64Value(p.Port)
		m.ID = types.StringValue(m.Environment.ValueString() + "/" + m.Database.ValueString() + "/" + m.ServerID.ValueString() + "/" + m.Upstream.ValueString())
		return true, nil
	}
	return false, nil
}

func (r *databasePoolerResource) put(ctx context.Context, m *databasePoolerModel) error {
	body := map[string]any{"upstream": m.Upstream.ValueString(), "mode": m.Mode.ValueString(), "max_client_conn": m.MaxClientConn.ValueInt64(),
		"pool_size": m.PoolSize.ValueInt64(), "reserve_pool_size": m.ReservePoolSize.ValueInt64()}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpSetDatabasePooler, r.params(m), body, &out)
	if err != nil && appr == nil {
		return err
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		return err
	}
	// The job's result is the pooler's link: the view says ready (or why not) right after.
	deadline := time.Now().Add(time.Minute)
	for {
		found, err := r.read(ctx, m)
		if err != nil || found {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the pooler is not in the database's view")
		}
		time.Sleep(time.Second)
	}
}

func (r *databasePoolerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m databasePoolerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Making the pooler failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databasePoolerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m databasePoolerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the pooler failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databasePoolerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m databasePoolerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	found, err := r.read(ctx, &m)
	if client.IsNotFound(err) || (err == nil && !found) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the pooler failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *databasePoolerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m databasePoolerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.DoQuery(ctx, client.OpRemoveDatabasePooler, r.params(&m), url.Values{"upstream": {m.Upstream.ValueString()}}, nil, &out)
	if client.IsNotFound(err) {
		return
	}
	if err != nil && appr == nil {
		fail(&resp.Diagnostics, "Removing the pooler failed", err)
		return
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		fail(&resp.Diagnostics, "Removing the pooler failed", err)
	}
}

func (r *databasePoolerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 4, "<environment>/<database>/<server_id>/<upstream>", &resp.Diagnostics)
	if p == nil {
		return
	}
	for i, k := range []string{"environment", "database", "server_id", "upstream"} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), p[i])...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
