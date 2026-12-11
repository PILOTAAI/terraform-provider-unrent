package provider

// P22 phase B (docs/terraform-v2.md §3.B): unrent_postgres_ha, a three-member Postgres cluster with Patroni, and
// unrent_postgres_ha_link, a service linked to it. Creating a cluster is a policy job (the approvers sign the exact
// servers each member's passwords and TLS key are sealed to) and dropping it one destructive job per member server:
// the provider waits for those approvals (client.go, one ceremony per run with §4) and never approves anything.

import (
	"context"
	"fmt"
	"regexp"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// haClusterRe: a cluster's name is a DNS name of each member (apps/control/src/api-v1/routes-storage.ts cluster).
var haClusterRe = regexp.MustCompile(`^[a-z][a-z0-9]{0,40}$`)

func haClusterValidator() validator.String {
	return stringvalidator.RegexMatches(haClusterRe, "lower-case letters and digits, starting with a letter (it is a DNS name of each member)")
}

// haClusterAPI is GET /ha-clusters/{env}/{db} (the fields the provider reads).
type haClusterAPI struct {
	Env         string  `json:"env"`
	Name        string  `json:"name"`
	Version     string  `json:"version"`
	MemoryMB    int64   `json:"memory_mb"`
	DiskGB      *int64  `json:"disk_gb"`
	StorageID   string  `json:"storage_id"`
	Synchronous bool    `json:"synchronous"`
	State       string  `json:"state"`
	Error       *string `json:"error"`
	Members     []struct {
		Index int    `json:"index"`
		Agent string `json:"agent"`
	} `json:"members"`
	Host      string `json:"host"`
	Port      int64  `json:"port"`
	Encrypted bool   `json:"encrypted"`
	Routers   *struct {
		Stage    string  `json:"stage"`
		JobID    *string `json:"job_id"`
		JobState *string `json:"job_state"`
	} `json:"routers"`
	MemoryExpansion *struct {
		Target int64   `json:"memory_mb"`
		Stage  string  `json:"stage"`
		JobID  *string `json:"job_id"`
	} `json:"memory_expansion"`
	StorageExpansion *struct {
		Target int64   `json:"disk_gb"`
		Stage  string  `json:"stage"`
		JobID  *string `json:"job_id"`
	} `json:"storage_expansion"`
	Links []struct {
		Service string   `json:"service"`
		AgentID string   `json:"agent_id"`
		Names   []string `json:"names"`
	} `json:"links"`
}

func getHaCluster(ctx context.Context, c *client.Client, env, name string) (*haClusterAPI, error) {
	var h haClusterAPI
	if err := c.Get(ctx, client.OpGetHaCluster, client.Params{"env": env, "db": name}, nil, &h); err != nil {
		return nil, err
	}
	return &h, nil
}

// ---------------------------------------------------------------- unrent_postgres_ha

type postgresHAResource struct{ base }

func newPostgresHAResource() resource.Resource { return &postgresHAResource{} }

type postgresHAModel struct {
	ID             types.String `tfsdk:"id"`
	Environment    types.String `tfsdk:"environment"`
	Name           types.String `tfsdk:"name"`
	ServerIDs      types.List   `tfsdk:"server_ids"`
	Version        types.String `tfsdk:"version"`
	MemoryMB       types.Int64  `tfsdk:"memory_mb"`
	DiskGB         types.Int64  `tfsdk:"disk_gb"`
	StorageID      types.String `tfsdk:"storage_id"`
	Synchronous    types.Bool   `tfsdk:"synchronous"`
	State          types.String `tfsdk:"state"`
	Host           types.String `tfsdk:"host"`
	Port           types.Int64  `tfsdk:"port"`
	Encrypted      types.Bool   `tfsdk:"encrypted"`
	RouterStage    types.String `tfsdk:"router_repair_stage"`
	RouterJobID    types.String `tfsdk:"router_repair_job_id"`
	RouterJobState types.String `tfsdk:"router_repair_job_state"`
}

func (r *postgresHAResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_postgres_ha"
}

func (r *postgresHAResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A highly available Postgres cluster: three members managed by Patroni, one on each of three servers of an environment with the mesh on, with backups in the same tested off-site bucket on all three. " +
			"**Creating it is a policy job**: an approver's passkey signs the exact servers each member's passwords and TLS key are sealed to; the provider waits for that approval, then for the three members to start. " +
			"`synchronous` changes in place. Memory and encrypted disk capacity can increase member by member. Server placement, version and archive target are fixed. " +
			"**Destroying it drops it**: one destructive job per member server, each waiting for approver passkeys; services are unlinked first and backups stay in the storage target. " +
			"Available where highly available Postgres is turned on (otherwise the API answers 409 \"coming next\").",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "`<environment>/<name>`."},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"name":        schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{haClusterValidator()}, MarkdownDescription: "Lower-case letters and digits: a DNS name of each member, and the host services connect to."},
			"server_ids": schema.ListAttribute{Required: true, ElementType: types.StringType, MarkdownDescription: "The three member servers, in member order (m1, m2, m3).",
				Validators: []validator.List{listvalidator.SizeBetween(3, 3), listvalidator.UniqueValues(), listvalidator.ValueStringsAre(agentValidator())}},
			"version": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keep, MarkdownDescription: "Postgres `17` or `18` (default: 18).", Validators: []validator.String{stringvalidator.OneOf("17", "18")}},
			"memory_mb": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, MarkdownDescription: "Memory limit of each member (default 1024 MiB). Increases are applied in place with a separate passkey approval per member. Shrinking is refused.",
				Validators: []validator.Int64{int64validator.Between(512, 262144)}},
			"disk_gb": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, MarkdownDescription: "Encrypted local disk capacity per member in GiB. Set at creation to enable encrypted storage. Increasing it requires a verified leader backup and one passkey approval per member.",
				Validators: []validator.Int64{int64validator.Between(1, 16384)}},
			"storage_id":              schema.StringAttribute{Required: true, MarkdownDescription: "An `unrent_storage_target` id set and tested on all three servers, pointing at the same bucket (not `local`).", Validators: []validator.String{stringvalidator.RegexMatches(storageRe, "a storage target id"), stringvalidator.NoneOf("local")}},
			"synchronous":             schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "Synchronous replication: a commit waits for a standby (changes in place, a job on a member)."},
			"state":                   schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"host":                    schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The host services on a member server connect to (the cluster's router there)."},
			"port":                    schema.Int64Attribute{Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"encrypted":               schema.BoolAttribute{Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Backups are encrypted with the organisation's recovery kit."},
			"router_repair_stage":     schema.StringAttribute{Computed: true, MarkdownDescription: "The most recent router repair stage, if requested."},
			"router_repair_job_id":    schema.StringAttribute{Computed: true, MarkdownDescription: "The active router repair job, if present. Request each repair through the maintenance workflow."},
			"router_repair_job_state": schema.StringAttribute{Computed: true, MarkdownDescription: "The active router repair job state, if present. A job in pending_approval waits for a passkey."},
		},
	}
}

// ModifyPlan refuses changes the API does not make in place, instead of replacing (dropping) the cluster.
func (r *postgresHAResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, st postgresHAModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Environment.Equal(st.Environment) || !plan.Name.Equal(st.Name) {
		return // a different cluster: replaced
	}
	if !plan.MemoryMB.IsUnknown() && !plan.MemoryMB.IsNull() && plan.MemoryMB.ValueInt64() < st.MemoryMB.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("memory_mb"), "HA memory can only increase", "Keep the current memory limit or request a larger limit.")
	}
	if !plan.DiskGB.IsUnknown() && !plan.DiskGB.IsNull() {
		if st.DiskGB.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("disk_gb"), "Encrypted disks are selected at creation", "Create a cluster with encrypted storage and migrate into it.")
		} else if plan.DiskGB.ValueInt64() < st.DiskGB.ValueInt64() {
			resp.Diagnostics.AddAttributeError(path.Root("disk_gb"), "Encrypted storage can only grow", "Choose a limit at least as large as the current disk.")
		}
	}
	changed := map[string]bool{
		"server_ids": !plan.ServerIDs.IsUnknown() && !plan.ServerIDs.Equal(st.ServerIDs),
		"version":    !plan.Version.IsUnknown() && !plan.Version.Equal(st.Version),
		"storage_id": !plan.StorageID.IsUnknown() && !plan.StorageID.Equal(st.StorageID),
	}
	names := make([]string, 0, len(changed))
	for n := range changed {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		if changed[name] {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Not changed through the API",
				fmt.Sprintf("Changing %s of an existing cluster would mean dropping it and its data; the API does not change it in place. Keep the current value, or create a new cluster and move the data.", name))
		}
	}
}

func (r *postgresHAResource) set(ctx context.Context, m *postgresHAModel, h *haClusterAPI) {
	m.ID = types.StringValue(h.Env + "/" + h.Name)
	m.Environment = types.StringValue(h.Env)
	m.Name = types.StringValue(h.Name)
	members := append(h.Members[:0:0], h.Members...)
	sort.SliceStable(members, func(i, j int) bool { return members[i].Index < members[j].Index })
	ids := make([]string, 0, len(members))
	for _, x := range members {
		ids = append(ids, x.Agent)
	}
	m.ServerIDs, _ = types.ListValueFrom(ctx, types.StringType, ids)
	m.Version = types.StringValue(h.Version)
	m.MemoryMB = types.Int64Value(h.MemoryMB)
	m.DiskGB = types.Int64PointerValue(h.DiskGB)
	m.StorageID = types.StringValue(h.StorageID)
	m.Synchronous = types.BoolValue(h.Synchronous)
	m.State = types.StringValue(h.State)
	m.Host = types.StringValue(h.Host)
	m.Port = types.Int64Value(h.Port)
	m.Encrypted = types.BoolValue(h.Encrypted)
	m.RouterStage, m.RouterJobID, m.RouterJobState = types.StringNull(), types.StringNull(), types.StringNull()
	if h.Routers != nil {
		m.RouterStage = types.StringValue(h.Routers.Stage)
		m.RouterJobID = types.StringPointerValue(h.Routers.JobID)
		m.RouterJobState = types.StringPointerValue(h.Routers.JobState)
	}
}

// waitRunning follows a new cluster until its three members run (or it failed), up to job_timeout.
func (r *postgresHAResource) waitRunning(ctx context.Context, env, name string) (*haClusterAPI, error) {
	for i := 0; ; i++ {
		h, err := getHaCluster(ctx, r.c, env, name)
		if err != nil {
			return nil, err
		}
		switch h.State {
		case "running":
			return h, nil
		case "failed":
			msg := "failed"
			if h.Error != nil && *h.Error != "" {
				msg += ": " + *h.Error
			}
			return h, fmt.Errorf("cluster %s/%s %s", env, name, msg)
		}
		if err := r.c.Tick(ctx, i); err != nil {
			return h, fmt.Errorf("cluster %s/%s still %s: %w", env, name, h.State, err)
		}
	}
}

func (r *postgresHAResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m postgresHAModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var agents []string
	resp.Diagnostics.Append(m.ServerIDs.ElementsAs(ctx, &agents, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env, name := m.Environment.ValueString(), m.Name.ValueString()
	body := map[string]any{"env": env, "name": name, "agents": agents, "storage_id": m.StorageID.ValueString(), "synchronous": m.Synchronous.ValueBool()}
	if v := str(m.Version); v != "" {
		body["version"] = v
	}
	if !m.MemoryMB.IsNull() && !m.MemoryMB.IsUnknown() {
		body["memory_mb"] = m.MemoryMB.ValueInt64()
	}
	if !m.DiskGB.IsNull() && !m.DiskGB.IsUnknown() {
		body["disk_gb"] = m.DiskGB.ValueInt64()
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpCreateHaCluster, nil, body, &out)
	if err != nil && appr == nil {
		fail(&resp.Diagnostics, "Creating the cluster failed", err)
		return
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err == nil {
		err = r.c.WaitJobs(ctx, ids)
	}
	var h *haClusterAPI
	if err == nil {
		h, err = r.waitRunning(ctx, env, name)
	} else if got, gerr := getHaCluster(ctx, r.c, env, name); gerr == nil {
		h = got
	}
	// Whatever exists is in the state (tainted on an error), so the next apply finds it instead of creating it again.
	if h != nil {
		r.set(ctx, &m, h)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
	if err != nil {
		fail(&resp.Diagnostics, "The cluster was not created", err)
	}
}

func (r *postgresHAResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m postgresHAModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	h, err := getHaCluster(ctx, r.c, m.Environment.ValueString(), m.Name.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the cluster failed", err)
		return
	}
	r.set(ctx, &m, h)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update changes synchronous mode (ModifyPlan refused everything else).
func (r *postgresHAResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st postgresHAModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env, name := m.Environment.ValueString(), m.Name.ValueString()
	if !m.MemoryMB.Equal(st.MemoryMB) {
		if err := r.growCapacity(ctx, env, name, m.MemoryMB.ValueInt64(), false); err != nil {
			fail(&resp.Diagnostics, "Increasing HA memory failed", err)
			return
		}
	}
	if !m.DiskGB.Equal(st.DiskGB) && !m.DiskGB.IsNull() {
		if err := r.growCapacity(ctx, env, name, m.DiskGB.ValueInt64(), true); err != nil {
			fail(&resp.Diagnostics, "Increasing HA storage failed", err)
			return
		}
	}
	if !m.Synchronous.Equal(st.Synchronous) {
		var out struct {
			JobID string `json:"job_id"`
		}
		appr, err := r.c.Do(ctx, client.OpSetHaSync, client.Params{"env": env, "db": name}, map[string]any{"synchronous": m.Synchronous.ValueBool()}, &out)
		if err != nil {
			fail(&resp.Diagnostics, "Changing synchronous mode failed", err)
			return
		}
		ids := []string{out.JobID}
		if appr != nil {
			ids = appr.JobIDs()
		}
		if err := r.c.WaitJobs(ctx, ids); err != nil {
			fail(&resp.Diagnostics, "Changing synchronous mode failed on the cluster", err)
			return
		}
	}
	h, err := getHaCluster(ctx, r.c, env, name)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the cluster failed", err)
		return
	}
	r.set(ctx, &m, h)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *postgresHAResource) growCapacity(ctx context.Context, env, name string, target int64, storage bool) error {
	params := client.Params{"env": env, "db": name}
	op, field, unit := client.OpGrowHaMemory, "memory_mb", "MiB"
	if storage {
		op, field, unit = client.OpGrowHaStorage, "disk_gb", "GiB"
	}
	for step := 0; step <= 3; step++ {
		h, err := getHaCluster(ctx, r.c, env, name)
		if err != nil {
			return err
		}
		current := h.MemoryMB
		var pendingID *string
		var pendingStage string
		var pendingTarget int64
		if storage {
			if h.DiskGB == nil {
				return fmt.Errorf("the cluster was created without managed encrypted disks")
			}
			current = *h.DiskGB
			if p := h.StorageExpansion; p != nil {
				pendingID, pendingStage, pendingTarget = p.JobID, p.Stage, p.Target
			}
		} else if p := h.MemoryExpansion; p != nil {
			pendingID, pendingStage, pendingTarget = p.JobID, p.Stage, p.Target
		}
		if current >= target {
			if current == target {
				return nil
			}
			return fmt.Errorf("cluster now has %d %s and cannot shrink to %d %s", current, unit, target, unit)
		}
		if step == 3 {
			break
		}
		var id string
		if pendingStage == "running" && pendingID != nil {
			if pendingTarget != target {
				return fmt.Errorf("another increase is in progress at %d %s", pendingTarget, unit)
			}
			id = *pendingID
			if err := r.c.WaitApproval(ctx, id); err != nil {
				return err
			}
		} else {
			var out struct {
				JobID string `json:"job_id"`
				Stage string `json:"stage"`
			}
			approval, err := r.c.Do(ctx, op, params, map[string]any{"confirm": name, field: target}, &out)
			if err != nil {
				return err
			}
			id = out.JobID
			if approval != nil {
				id = approval.JobID
			} else if out.Stage == "done" {
				continue
			}
		}
		if id == "" {
			return fmt.Errorf("HA capacity increase returned no job to verify")
		}
		if err := r.c.WaitJobs(ctx, []string{id}); err != nil {
			return err
		}
	}
	return fmt.Errorf("cluster has not confirmed %d %s on all three members", target, unit)
}

func (r *postgresHAResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m postgresHAModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Jobs []client.JobRef `json:"jobs"`
	}
	appr, err := r.c.Do(ctx, client.OpDropHaCluster, client.Params{"env": m.Environment.ValueString(), "db": m.Name.ValueString()}, map[string]any{"confirm": m.Name.ValueString()}, &out)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Dropping the cluster failed", err)
		return
	}
	ids := jobIDs(out.Jobs)
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		fail(&resp.Diagnostics, "Dropping the cluster failed on a member server", err)
	}
}

func (r *postgresHAResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<name>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ---------------------------------------------------------------- unrent_postgres_ha_link

type postgresHALinkResource struct{ base }

func newPostgresHALinkResource() resource.Resource { return &postgresHALinkResource{} }

type postgresHALinkModel struct {
	ID          types.String `tfsdk:"id"`
	Environment types.String `tfsdk:"environment"`
	Cluster     types.String `tfsdk:"cluster"`
	Service     types.String `tfsdk:"service"`
	Apply       types.Bool   `tfsdk:"apply"`
	Names       types.List   `tfsdk:"names"`
}

func (r *postgresHALinkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_postgres_ha_link"
}

func (r *postgresHALinkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Links an `unrent_postgres_ha` cluster to a service that runs on one of its member servers: the connection that member's server sealed (the password never leaves it) becomes the service's variables (`PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`, `PGPASSWORD`, `DATABASE_URL`). With `apply` (default) the service is reconfigured at once.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "`<environment>/<cluster>/<service>`."},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"cluster":     schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{haClusterValidator()}, MarkdownDescription: "The cluster's name."},
			"service":     schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{nameValidator()}},
			"apply":       schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true)},
			"names":       schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The variables the link set.", PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()}},
		},
	}
}

// apply reconfigures the service with its new variables (a config apply, waited for; held deploys wait for approval).
func (r *postgresHALinkResource) apply(ctx context.Context, m *postgresHALinkModel) error {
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

func (r *postgresHALinkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m postgresHALinkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Linked struct {
			Names []string `json:"names"`
		} `json:"linked"`
	}
	if _, err := r.c.Do(ctx, client.OpLinkHaCluster, client.Params{"env": m.Environment.ValueString(), "db": m.Cluster.ValueString()}, map[string]any{"service": m.Service.ValueString()}, &out); err != nil {
		fail(&resp.Diagnostics, "Linking the cluster failed", err)
		return
	}
	m.ID = types.StringValue(m.Environment.ValueString() + "/" + m.Cluster.ValueString() + "/" + m.Service.ValueString())
	m.Names, _ = types.ListValueFrom(ctx, types.StringType, out.Linked.Names)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Applying the link to the service failed", err)
	}
}

func (r *postgresHALinkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m postgresHALinkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	h, err := getHaCluster(ctx, r.c, m.Environment.ValueString(), m.Cluster.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the cluster failed", err)
		return
	}
	var names []string
	found := false
	for _, l := range h.Links {
		if l.Service == m.Service.ValueString() {
			found, names = true, append([]string{}, l.Names...)
		}
	}
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	sort.Strings(names)
	m.ID = types.StringValue(m.Environment.ValueString() + "/" + m.Cluster.ValueString() + "/" + m.Service.ValueString())
	m.Names, _ = types.ListValueFrom(ctx, types.StringType, names)
	if m.Apply.IsNull() || m.Apply.IsUnknown() {
		m.Apply = types.BoolValue(true)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *postgresHALinkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st postgresHALinkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	m.Names = st.Names
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *postgresHALinkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m postgresHALinkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpUnlinkHaCluster, client.Params{"env": m.Environment.ValueString(), "db": m.Cluster.ValueString(), "name": m.Service.ValueString()}, nil, nil)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Unlinking the cluster failed", err)
		return
	}
	if err := r.apply(ctx, &m); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Applying the unlink to the service failed", err)
	}
}

func (r *postgresHALinkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 3, "<environment>/<cluster>/<service>", &resp.Diagnostics)
	if p == nil {
		return
	}
	for i, k := range []string{"environment", "cluster", "service"} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), p[i])...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
