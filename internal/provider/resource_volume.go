package provider

// P22 phase B (docs/terraform-v2.md §3.B): unrent_volume, an app volume on a server with scheduled snapshots, optional
// Litestream for SQLite files, and replicas of its snapshots. Creating it is a volume.create job; changing its replicas
// is a policy job the provider waits for (an approver's passkey; one ceremony per run with §4). Destroy requests the
// destructive volume.drop workflow: a verified final snapshot first, then deletion of the unmounted live volume and
// its restore copies. Existing backup snapshots remain.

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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// The Org DO's volume rules (apps/control/src/data-wp29-do.ts VOL, SQLITE): single dashes, no trailing dash.
var (
	volumeRe = regexp.MustCompile(`^[a-z](-?[a-z0-9])*$`)
	sqliteRe = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+){0,7}$`)
)

// volumeAPI is GET /volumes/{env}/{vol} (the fields the provider reads).
type volumeAPI struct {
	Env           string   `json:"env"`
	Name          string   `json:"name"`
	DockerVolume  string   `json:"docker_volume"`
	AgentID       string   `json:"agent_id"`
	StorageID     string   `json:"storage_id"`
	IntervalHours int64    `json:"interval_hours"`
	SQLite        []string `json:"sqlite"`
	State         string   `json:"state"`
	Error         *string  `json:"error"`
	Replicas      []struct {
		StorageID string `json:"storage_id"`
	} `json:"replicas"`
}

type volumeResource struct{ base }

func newVolumeResource() resource.Resource { return &volumeResource{} }

type volumeModel struct {
	ID            types.String `tfsdk:"id"`
	Environment   types.String `tfsdk:"environment"`
	Name          types.String `tfsdk:"name"`
	ServerID      types.String `tfsdk:"server_id"`
	StorageID     types.String `tfsdk:"storage_id"`
	IntervalHours types.Int64  `tfsdk:"interval_hours"`
	SQLite        types.List   `tfsdk:"sqlite"`
	Replicas      types.List   `tfsdk:"replicas"`
	DockerVolume  types.String `tfsdk:"docker_volume"`
	State         types.String `tfsdk:"state"`
}

func (r *volumeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_volume"
}

func (r *volumeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An app volume (`unrent-<environment>-vol-<name>`) on one server, snapshotted every `interval_hours` to local disk or a storage target of that server, with SQLite files streamed by Litestream. " +
			"`replicas` (other targets its snapshots are copied to) change in place as a policy job that waits for an approver's passkey. " +
			"The server, storage target, interval and SQLite files are not changed through the API, so the plan refuses them. " +
			"**Destroying it deletes it**: a destructive job waits for an approver's passkey, takes and verifies a final snapshot, then deletes the unmounted live volume and its restore copies. Existing backup snapshots remain. " +
			"Services mount volumes in the console (Services → Volumes) until the service resource takes them.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "`<environment>/<name>`."},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Lower-case letters, digits and single dashes.",
				Validators: []validator.String{stringvalidator.LengthAtMost(41), stringvalidator.RegexMatches(volumeRe, "lower-case letters, digits and single dashes, starting with a letter and not ending with a dash")}},
			"server_id":  schema.StringAttribute{Required: true, Validators: []validator.String{agentValidator()}},
			"storage_id": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("local"), MarkdownDescription: "Where snapshots go: `local` (default) or an S3 `unrent_storage_target` of the same server (SFTP and WebDAV destinations are replicas only).", Validators: []validator.String{stringvalidator.RegexMatches(storageRe, "a storage target id")}},
			"interval_hours": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(24), MarkdownDescription: "Hours between snapshots (1–168, default 24).",
				Validators: []validator.Int64{int64validator.Between(1, 168)}},
			"sqlite": schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: listdefault.StaticValue(types.ListValueMust(types.StringType, nil)), MarkdownDescription: "Up to four SQLite files, relative to the volume (e.g. `app.db`), streamed with Litestream.",
				Validators: []validator.List{listvalidator.SizeAtMost(4), listvalidator.ValueStringsAre(stringvalidator.RegexMatches(sqliteRe, "a path relative to the volume"), stringvalidator.NoneOf(".", ".."))}},
			"replicas": schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Up to three other storage targets of the server its snapshots are copied to (`local`, S3, SFTP or WebDAV; not `storage_id`). Unset: not managed here. A change is a policy job that waits for an approver's passkey; `[]` stops copying.",
				Validators: []validator.List{listvalidator.SizeAtMost(3), listvalidator.UniqueValues(), listvalidator.ValueStringsAre(stringvalidator.RegexMatches(storageRe, "a storage target id"))}},
			"docker_volume": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The Docker volume on the server."},
			"state":         schema.StringAttribute{Computed: true, PlanModifiers: keep},
		},
	}
}

// ModifyPlan refuses changes the API does not make in place (a replacement would only forget the volume and then fail
// to create one of the same name).
func (r *volumeResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, st volumeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Environment.Equal(st.Environment) || !plan.Name.Equal(st.Name) {
		return // another volume: Terraform deletes this one before creating the replacement
	}
	changed := map[string]bool{
		"server_id":      !plan.ServerID.IsUnknown() && !plan.ServerID.Equal(st.ServerID),
		"storage_id":     !plan.StorageID.IsUnknown() && !plan.StorageID.Equal(st.StorageID),
		"interval_hours": !plan.IntervalHours.IsUnknown() && !plan.IntervalHours.Equal(st.IntervalHours),
		"sqlite":         !plan.SQLite.IsUnknown() && !plan.SQLite.Equal(st.SQLite),
	}
	names := make([]string, 0, len(changed))
	for n := range changed {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		if changed[name] {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Not changed through the API",
				fmt.Sprintf("Changing %s of an existing volume is not possible through the API (a new volume of the same name cannot be created while this one exists). Keep the current value, or create a volume under another name.", name))
		}
	}
}

func (r *volumeResource) params(m *volumeModel) client.Params {
	return client.Params{"env": m.Environment.ValueString(), "vol": m.Name.ValueString()}
}

func (r *volumeResource) get(ctx context.Context, m *volumeModel) (*volumeAPI, error) {
	var v volumeAPI
	if err := r.c.Get(ctx, client.OpGetVolume, r.params(m), nil, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// set copies the API's volume into the model; replicas only when the configuration manages them (not null), or right
// after an import (no state read yet), so an imported volume's replicas are what its configuration is compared with.
func (r *volumeResource) set(ctx context.Context, m *volumeModel, v *volumeAPI) {
	imported := m.State.IsNull()
	m.ID = types.StringValue(v.Env + "/" + v.Name)
	m.Environment = types.StringValue(v.Env)
	m.Name = types.StringValue(v.Name)
	m.ServerID = types.StringValue(v.AgentID)
	m.StorageID = types.StringValue(v.StorageID)
	m.IntervalHours = types.Int64Value(v.IntervalHours)
	sq := append([]string{}, v.SQLite...)
	m.SQLite, _ = types.ListValueFrom(ctx, types.StringType, sq)
	m.DockerVolume = types.StringValue(v.DockerVolume)
	m.State = types.StringValue(v.State)
	if !m.Replicas.IsNull() || imported {
		ids := make([]string, 0, len(v.Replicas))
		for _, x := range v.Replicas {
			ids = append(ids, x.StorageID)
		}
		m.Replicas, _ = types.ListValueFrom(ctx, types.StringType, ids)
	}
}

// setReplicas replaces the replicas (a policy job: waits for its approval, then for the server).
func (r *volumeResource) setReplicas(ctx context.Context, m *volumeModel) error {
	ids := []string{}
	if diags := m.Replicas.ElementsAs(ctx, &ids, false); diags.HasError() {
		return fmt.Errorf("replicas: %v", diags)
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpSetVolumeReplicas, r.params(m), map[string]any{"replicas": ids}, &out)
	if err != nil {
		return err
	}
	jobs := []string{out.JobID}
	if appr != nil {
		jobs = appr.JobIDs()
	}
	return r.c.WaitJobs(ctx, jobs)
}

func (r *volumeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m volumeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	sq := []string{}
	resp.Diagnostics.Append(m.SQLite.ElementsAs(ctx, &sq, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"env": m.Environment.ValueString(), "name": m.Name.ValueString(), "agent_id": m.ServerID.ValueString(), "storage_id": m.StorageID.ValueString(), "interval_hours": m.IntervalHours.ValueInt64()}
	if len(sq) > 0 {
		body["sqlite"] = sq
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpCreateVolume, nil, body, &out)
	if err != nil && appr == nil {
		fail(&resp.Diagnostics, "Creating the volume failed", err)
		return
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err == nil {
		err = r.c.WaitJobs(ctx, ids)
	}
	if err == nil && !m.Replicas.IsNull() && len(m.Replicas.Elements()) > 0 {
		err = r.setReplicas(ctx, &m)
	}
	// Whatever exists is in the state (tainted on an error), so the next apply finds it instead of creating it again.
	if v, gerr := r.get(ctx, &m); gerr == nil {
		r.set(ctx, &m, v)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
		if err == nil && v.State == "failed" {
			msg := "the server could not create it"
			if v.Error != nil && *v.Error != "" {
				msg = *v.Error
			}
			err = fmt.Errorf("volume %s failed: %s", v.Env+"/"+v.Name, msg)
		}
	} else if err == nil {
		err = gerr
	}
	if err != nil {
		fail(&resp.Diagnostics, "The volume was not created", err)
	}
}

func (r *volumeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m volumeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	v, err := r.get(ctx, &m)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the volume failed", err)
		return
	}
	r.set(ctx, &m, v)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update changes replicas (ModifyPlan refused everything else).
func (r *volumeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st volumeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	v, err := r.get(ctx, &m)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the volume failed", err)
		return
	}
	// Only a real change is sent (it is a policy job someone must approve): compared with what the server has.
	if !m.Replicas.IsNull() {
		want := []string{}
		resp.Diagnostics.Append(m.Replicas.ElementsAs(ctx, &want, false)...)
		have := make([]string, 0, len(v.Replicas))
		for _, x := range v.Replicas {
			have = append(have, x.StorageID)
		}
		if fmt.Sprint(want) != fmt.Sprint(have) {
			if err := r.setReplicas(ctx, &m); err != nil {
				fail(&resp.Diagnostics, "Changing the volume's replicas failed", err)
				return
			}
			if v, err = r.get(ctx, &m); err != nil {
				fail(&resp.Diagnostics, "Reading the volume failed", err)
				return
			}
		}
	}
	r.set(ctx, &m, v)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete requests volume.drop and waits for both the passkey approval and the signed agent result.
func (r *volumeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m volumeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpDeleteVolume, r.params(&m), map[string]any{"confirm": m.Name.ValueString()}, &out)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Deleting the volume failed", err)
		return
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		fail(&resp.Diagnostics, "Deleting the volume failed on its server", err)
		return
	}
	if _, err := r.get(ctx, &m); err == nil {
		resp.Diagnostics.AddError("The volume still exists", "The delete job succeeded but the volume is still listed; run destroy again.")
	}
}

func (r *volumeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<name>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
