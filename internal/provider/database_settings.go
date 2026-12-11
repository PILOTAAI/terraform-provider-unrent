package provider

// P22 phase B (docs/terraform-v2.md §3.B): what unrent_database changes after the create, through the API's own
// operations (apps/control/src/api-v1/routes-databases.ts): a version change and a backup move as jobs (PATCH, one
// step per call), and four settings each managed only when its attribute is in the configuration: the backup
// replicas, the retention policy, the drill schedule and external access. Every change that needs passkeys answers
// 202 approval_required; the client waits for the approval (approval_timeout) and never approves.

import (
	"context"
	"fmt"
	"net/netip"
	"sort"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type retentionModel struct {
	Mode     types.String `tfsdk:"mode"`
	KeepDays types.Int64  `tfsdk:"keep_days"`
	KeepFull types.Int64  `tfsdk:"keep_full"`
}

type drillScheduleModel struct {
	Schedule types.String `tfsdk:"schedule"`
	Weekday  types.Int64  `tfsdk:"weekday"`
	Hour     types.Int64  `tfsdk:"hour"`
}

type externalAccessModel struct {
	Enabled              types.Bool   `tfsdk:"enabled"`
	Port                 types.Int64  `tfsdk:"port"`
	AllowFrom            types.Set    `tfsdk:"allow_from"`
	Access               types.String `tfsdk:"access"`
	EveryoneAcknowledged types.Bool   `tfsdk:"everyone_acknowledged"`
}

// The API's answers (components DatabaseBackupReplicas, DatabaseRetention, DrillSchedule, DatabaseExternal).
type backupReplicasAPI struct {
	Replicas []struct {
		StorageID string `json:"storage_id"`
	} `json:"replicas"`
	Pending *struct {
		JobID string `json:"job_id"`
	} `json:"pending"`
}

type retentionAPI struct {
	Mode     *string `json:"mode"`
	Source   *string `json:"source"`
	KeepDays *int64  `json:"keep_days"`
	KeepFull *int64  `json:"keep_full"`
	Pending  *struct {
		JobID string `json:"job_id"`
	} `json:"pending"`
}

type drillScheduleAPI struct {
	Schedule *string `json:"schedule"`
	Source   *string `json:"source"`
	Weekday  *int64  `json:"weekday"`
	Hour     *int64  `json:"hour"`
	Pending  *struct {
		JobID string `json:"job_id"`
	} `json:"pending"`
}

type externalAPI struct {
	Enabled   bool     `json:"enabled"`
	Port      *int64   `json:"port"`
	AllowFrom []string `json:"allow_from"`
	Access    *string  `json:"access"`
	Pending   *struct {
		JobID string `json:"job_id"`
	} `json:"pending"`
}

type databaseUpdateAPI struct {
	Steps []struct {
		Field string `json:"field"`
		Step  string `json:"step"`
		JobID string `json:"job_id"`
	} `json:"steps"`
	Jobs []jobAnswer `json:"jobs"`
}

type jobAnswer struct {
	JobID string `json:"job_id"`
}

func databaseSettingsSchema() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"backup_replicas": schema.SetAttribute{
			Optional: true, ElementType: types.StringType,
			MarkdownDescription: "Up to three more storage targets of the server that receive a copy of every backup (an S3 `unrent_storage_target`, or an SFTP/WebDAV destination). Changing it is a policy job: admin, then the approvers' passkeys. An empty set stops copying; leaving the attribute out leaves the replicas as they are.",
			Validators:          []validator.Set{setvalidator.SizeAtMost(3), setvalidator.ValueStringsAre(stringvalidator.RegexMatches(storageRe, "a storage target id"))},
		},
		"retention": schema.SingleNestedAttribute{
			Optional:            true,
			MarkdownDescription: "Which backups the server keeps. A policy job (admin, then the approvers' passkeys): it decides what the server deletes. Leaving it out leaves the retention as it is.",
			Attributes: map[string]schema.Attribute{
				"mode":      schema.StringAttribute{Required: true, MarkdownDescription: "`default` (the organisation's default), `custom` (keep_days and keep_full) or `off` (keep every backup).", Validators: []validator.String{stringvalidator.OneOf("default", "custom", "off")}},
				"keep_days": schema.Int64Attribute{Optional: true, MarkdownDescription: "custom: days of backups kept (1–3650).", Validators: []validator.Int64{int64validator.Between(1, 3650)}},
				"keep_full": schema.Int64Attribute{Optional: true, MarkdownDescription: "custom: full backups kept at least (2–100).", Validators: []validator.Int64{int64validator.Between(2, 100)}},
			},
		},
		"drill_schedule": schema.SingleNestedAttribute{
			Optional:            true,
			MarkdownDescription: "The weekly restore drill the server runs on its own (a mutate job). Leaving it out leaves the schedule as it is.",
			Attributes: map[string]schema.Attribute{
				"schedule": schema.StringAttribute{Required: true, MarkdownDescription: "`default` (the server's slot), `weekly` (weekday and hour) or `off`.", Validators: []validator.String{stringvalidator.OneOf("default", "weekly", "off")}},
				"weekday":  schema.Int64Attribute{Optional: true, MarkdownDescription: "weekly: 0 (Sunday) to 6.", Validators: []validator.Int64{int64validator.Between(0, 6)}},
				"hour":     schema.Int64Attribute{Optional: true, MarkdownDescription: "weekly: 0–23, UTC.", Validators: []validator.Int64{int64validator.Between(0, 23)}},
			},
		},
		"external_access": schema.SingleNestedAttribute{
			Optional:            true,
			MarkdownDescription: "Reach the database from outside its environment, over TLS, on a port of its server, from listed networks only. A policy job (admin, then the approvers' passkeys). Writing this block with `enabled = true` is the acknowledgement the console asks for; the external user's password is revealed only in the console. `enabled = false` closes it; leaving the block out leaves it as it is.",
			Attributes: map[string]schema.Attribute{
				"enabled": schema.BoolAttribute{Required: true},
				"port":    schema.Int64Attribute{Optional: true, MarkdownDescription: "enabled: the public port (not 22, 80 or 443).", Validators: []validator.Int64{int64validator.Between(1, 65535), int64validator.NoneOf(22, 80, 443)}},
				"allow_from": schema.SetAttribute{
					Optional: true, ElementType: types.StringType,
					MarkdownDescription: "enabled: 1–20 source networks in canonical CIDR form (`203.0.113.0/24`, `2001:db8::/32`), none inside another.",
					Validators:          []validator.Set{setvalidator.SizeBetween(1, 20), setvalidator.ValueStringsAre(canonicalCIDR{})},
				},
				"access":                schema.StringAttribute{Optional: true, MarkdownDescription: "enabled: `read_only` or `read_write`.", Validators: []validator.String{stringvalidator.OneOf("read_only", "read_write")}},
				"everyone_acknowledged": schema.BoolAttribute{Optional: true, MarkdownDescription: "Required (true) when allow_from has `0.0.0.0/0` or `::/0`: every address on the internet may try to log in."},
			},
		},
	}
}

// canonicalCIDR: the network address with its prefix length, as the API stores it (so the plan stays empty).
type canonicalCIDR struct{}

func (canonicalCIDR) Description(context.Context) string {
	return "a CIDR in canonical form"
}
func (v canonicalCIDR) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (canonicalCIDR) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	s := req.ConfigValue.ValueString()
	p, err := netip.ParsePrefix(s)
	if err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Not a network", fmt.Sprintf("%q: write an address with its prefix length, e.g. 203.0.113.7/32", s))
		return
	}
	if c := p.Masked().String(); c != s {
		resp.Diagnostics.AddAttributeError(req.Path, "Not in canonical form", fmt.Sprintf("%q: write %s (the network address), as the server stores it", s, c))
	}
}

// validateDatabaseSettings: what the API would refuse, said at plan time.
func validateDatabaseSettings(m *databaseModel, add func(path, summary, detail string)) {
	if r := m.Retention; r != nil && !r.Mode.IsUnknown() {
		custom := r.Mode.ValueString() == "custom"
		if custom && (r.KeepDays.IsNull() || r.KeepFull.IsNull()) {
			add("retention", "Incomplete retention", "mode = \"custom\" needs keep_days and keep_full.")
		}
		if !custom && (!r.KeepDays.IsNull() || !r.KeepFull.IsNull()) {
			add("retention", "Unused retention fields", "keep_days and keep_full belong to mode = \"custom\" only.")
		}
	}
	if d := m.DrillSchedule; d != nil && !d.Schedule.IsUnknown() {
		weekly := d.Schedule.ValueString() == "weekly"
		if weekly && (d.Weekday.IsNull() || d.Hour.IsNull()) {
			add("drill_schedule", "Incomplete drill schedule", "schedule = \"weekly\" needs weekday and hour.")
		}
		if !weekly && (!d.Weekday.IsNull() || !d.Hour.IsNull()) {
			add("drill_schedule", "Unused drill schedule fields", "weekday and hour belong to schedule = \"weekly\" only.")
		}
	}
	if e := m.ExternalAccess; e != nil && !e.Enabled.IsUnknown() {
		if e.Enabled.ValueBool() && (e.Port.IsNull() || e.AllowFrom.IsNull() || e.Access.IsNull()) {
			add("external_access", "Incomplete external access", "enabled = true needs port, allow_from and access.")
		}
		if !e.Enabled.ValueBool() && (!e.Port.IsNull() || !e.AllowFrom.IsNull() || !e.Access.IsNull() || !e.EveryoneAcknowledged.IsNull()) {
			add("external_access", "Unused external access fields", "enabled = false closes it: set nothing else.")
		}
	}
}

func stringSet(ctx context.Context, v types.Set) []string {
	out := []string{}
	if v.IsNull() || v.IsUnknown() {
		return out
	}
	v.ElementsAs(ctx, &out, false)
	sort.Strings(out)
	return out
}

func setOf(ctx context.Context, list []string) types.Set {
	if list == nil {
		list = []string{}
	}
	s, _ := types.SetValueFrom(ctx, types.StringType, list)
	return s
}

func int64Of(p *int64) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*p)
}

// ---------------------------------------------------------------- reads

func (r *databaseResource) readSetting(ctx context.Context, op client.Operation, m *databaseModel, out any) error {
	return r.c.Get(ctx, op, r.params(m), nil, out)
}

func (r *databaseResource) observedReplicas(ctx context.Context, m *databaseModel) (types.Set, string, error) {
	var a backupReplicasAPI
	if err := r.readSetting(ctx, client.OpGetDatabaseBackupReplicas, m, &a); err != nil {
		return types.SetNull(types.StringType), "", err
	}
	ids := make([]string, 0, len(a.Replicas))
	for _, x := range a.Replicas {
		ids = append(ids, x.StorageID)
	}
	pending := ""
	if a.Pending != nil {
		pending = a.Pending.JobID
	}
	return setOf(ctx, ids), pending, nil
}

func (r *databaseResource) observedRetention(ctx context.Context, m *databaseModel) (*retentionModel, string, error) {
	var a retentionAPI
	if err := r.readSetting(ctx, client.OpGetDatabaseRetention, m, &a); err != nil {
		return nil, "", err
	}
	o := &retentionModel{Mode: types.StringValue("default"), KeepDays: types.Int64Null(), KeepFull: types.Int64Null()}
	if a.Mode != nil && (a.Source == nil || *a.Source != "default") {
		o.Mode = types.StringValue(*a.Mode)
		if *a.Mode == "custom" {
			o.KeepDays, o.KeepFull = int64Of(a.KeepDays), int64Of(a.KeepFull)
		}
	}
	pending := ""
	if a.Pending != nil {
		pending = a.Pending.JobID
	}
	return o, pending, nil
}

func (r *databaseResource) observedDrills(ctx context.Context, m *databaseModel) (*drillScheduleModel, string, error) {
	var a drillScheduleAPI
	if err := r.readSetting(ctx, client.OpGetDrillSchedule, m, &a); err != nil {
		return nil, "", err
	}
	o := &drillScheduleModel{Schedule: types.StringValue("default"), Weekday: types.Int64Null(), Hour: types.Int64Null()}
	if a.Schedule != nil && (a.Source == nil || *a.Source != "default") {
		o.Schedule = types.StringValue(*a.Schedule)
		if *a.Schedule == "weekly" {
			o.Weekday, o.Hour = int64Of(a.Weekday), int64Of(a.Hour)
		}
	}
	pending := ""
	if a.Pending != nil {
		pending = a.Pending.JobID
	}
	return o, pending, nil
}

// observedExternal keeps everyone_acknowledged from want (it is a confirmation the configuration gives, not a state).
func (r *databaseResource) observedExternal(ctx context.Context, m *databaseModel, want *externalAccessModel) (*externalAccessModel, string, error) {
	var a externalAPI
	if err := r.readSetting(ctx, client.OpGetDatabaseExternal, m, &a); err != nil {
		return nil, "", err
	}
	o := &externalAccessModel{Enabled: types.BoolValue(a.Enabled), Port: types.Int64Null(), AllowFrom: types.SetNull(types.StringType), Access: types.StringNull(), EveryoneAcknowledged: types.BoolNull()}
	if want != nil {
		o.EveryoneAcknowledged = want.EveryoneAcknowledged
	}
	if a.Enabled {
		o.Port, o.AllowFrom, o.Access = int64Of(a.Port), setOf(ctx, a.AllowFrom), nullStr(a.Access)
	}
	pending := ""
	if a.Pending != nil {
		pending = a.Pending.JobID
	}
	return o, pending, nil
}

func sameRetention(a, b *retentionModel) bool {
	return a.Mode.Equal(b.Mode) && a.KeepDays.Equal(b.KeepDays) && a.KeepFull.Equal(b.KeepFull)
}

func sameDrills(a, b *drillScheduleModel) bool {
	return a.Schedule.Equal(b.Schedule) && a.Weekday.Equal(b.Weekday) && a.Hour.Equal(b.Hour)
}

func sameExternal(ctx context.Context, a, b *externalAccessModel) bool {
	if !a.Enabled.Equal(b.Enabled) {
		return false
	}
	if !a.Enabled.ValueBool() {
		return true
	}
	return a.Port.Equal(b.Port) && a.Access.Equal(b.Access) && fmt.Sprint(stringSet(ctx, a.AllowFrom)) == fmt.Sprint(stringSet(ctx, b.AllowFrom))
}

// readSettings refreshes the settings the configuration manages (the others stay null: not managed).
func (r *databaseResource) readSettings(ctx context.Context, m *databaseModel) error {
	if !m.BackupReplicas.IsNull() {
		v, _, err := r.observedReplicas(ctx, m)
		if err != nil {
			return err
		}
		m.BackupReplicas = v
	}
	if m.Retention != nil {
		v, _, err := r.observedRetention(ctx, m)
		if err != nil {
			return err
		}
		m.Retention = v
	}
	if m.DrillSchedule != nil {
		v, _, err := r.observedDrills(ctx, m)
		if err != nil {
			return err
		}
		m.DrillSchedule = v
	}
	if m.ExternalAccess != nil {
		v, _, err := r.observedExternal(ctx, m, m.ExternalAccess)
		if err != nil {
			return err
		}
		m.ExternalAccess = v
	}
	if err := r.readPreload(ctx, m); err != nil { // docs/postgres.md §15 (database_preload.go)
		return err
	}
	return r.readOptions(ctx, m) // docs/postgres.md §12.1, docs/data-engines.md §8.1 (database_options.go)
}

// ---------------------------------------------------------------- changes

// put sends one setting and waits for its job (and, while it is held, for the approval).
func (r *databaseResource) put(ctx context.Context, op client.Operation, m *databaseModel, body map[string]any) error {
	var out jobAnswer
	appr, err := r.c.Do(ctx, op, r.params(m), body, &out)
	if err != nil {
		return err
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	return r.c.WaitJobs(ctx, ids)
}

// converge brings one setting to want: a change already on its way is waited for first (a held job is never asked
// twice), then the setting is read again and sent only if it still differs.
func converge(ctx context.Context, c *client.Client, observe func() (same bool, pending string, err error), send func() error) error {
	same, pending, err := observe()
	if err != nil {
		return err
	}
	if pending != "" {
		if err := c.WaitJobs(ctx, []string{pending}); err != nil {
			return err
		}
		if same, _, err = observe(); err != nil {
			return err
		}
	}
	if same {
		return nil
	}
	return send()
}

// applySettings sends the settings the plan manages, each only when it differs from the server.
func (r *databaseResource) applySettings(ctx context.Context, m *databaseModel) error {
	if err := r.applyPreload(ctx, m); err != nil { // docs/postgres.md §15 (database_preload.go)
		return err
	}
	if !m.BackupReplicas.IsNull() && !m.BackupReplicas.IsUnknown() {
		want := stringSet(ctx, m.BackupReplicas)
		err := converge(ctx, r.c, func() (bool, string, error) {
			v, p, err := r.observedReplicas(ctx, m)
			return fmt.Sprint(stringSet(ctx, v)) == fmt.Sprint(want), p, err
		}, func() error {
			return r.put(ctx, client.OpSetDatabaseBackupReplicas, m, map[string]any{"replicas": want})
		})
		if err != nil {
			return fmt.Errorf("backup_replicas: %w", err)
		}
	}
	if w := m.Retention; w != nil {
		err := converge(ctx, r.c, func() (bool, string, error) {
			v, p, err := r.observedRetention(ctx, m)
			return err == nil && sameRetention(v, w), p, err
		}, func() error {
			body := map[string]any{"mode": w.Mode.ValueString()}
			if w.Mode.ValueString() == "custom" {
				body["keep_days"], body["keep_full"] = w.KeepDays.ValueInt64(), w.KeepFull.ValueInt64()
			}
			return r.put(ctx, client.OpSetDatabaseRetention, m, body)
		})
		if err != nil {
			return fmt.Errorf("retention: %w", err)
		}
	}
	if w := m.DrillSchedule; w != nil {
		err := converge(ctx, r.c, func() (bool, string, error) {
			v, p, err := r.observedDrills(ctx, m)
			return err == nil && sameDrills(v, w), p, err
		}, func() error {
			body := map[string]any{"schedule": w.Schedule.ValueString()}
			if w.Schedule.ValueString() == "weekly" {
				body["weekday"], body["hour"] = w.Weekday.ValueInt64(), w.Hour.ValueInt64()
			}
			return r.put(ctx, client.OpSetDrillSchedule, m, body)
		})
		if err != nil {
			return fmt.Errorf("drill_schedule: %w", err)
		}
	}
	if w := m.ExternalAccess; w != nil {
		err := converge(ctx, r.c, func() (bool, string, error) {
			v, p, err := r.observedExternal(ctx, m, w)
			return err == nil && sameExternal(ctx, v, w), p, err
		}, func() error {
			body := map[string]any{"enabled": w.Enabled.ValueBool()}
			if w.Enabled.ValueBool() {
				body["port"], body["allow_from"], body["access"], body["acknowledged"] = w.Port.ValueInt64(), stringSet(ctx, w.AllowFrom), w.Access.ValueString(), true
				if w.EveryoneAcknowledged.ValueBool() {
					body["everyone_acknowledged"] = true
				}
			}
			return r.put(ctx, client.OpSetDatabaseExternal, m, body)
		})
		if err != nil {
			return fmt.Errorf("external_access: %w", err)
		}
	}
	return nil
}

// changeInPlace makes version, storage_id and memory_mb true, one PATCH step at a time: a Postgres major upgrade is a
// rehearsal then an approved promote; a backup move is a policy job; a resize is a backed-up, rollback-safe restart.
func (r *databaseResource) changeInPlace(ctx context.Context, m *databaseModel) error {
	for i := 0; i < 4; i++ {
		d, err := r.get(ctx, m)
		if err != nil {
			return err
		}
		body := map[string]any{}
		if v := str(m.Version); v != "" && v != d.Version {
			body["version"] = v
			body["keep_days"] = m.KeepDays.ValueInt64()
			if i == 0 {
				body["retry_failed"] = true // a rehearsal that failed in an earlier run is tried again, once per run
			}
		}
		if s := str(m.StorageID); s != "" && s != d.Storage.ID {
			body["storage_id"] = s
		}
		if !m.MemoryMB.IsNull() && !m.MemoryMB.IsUnknown() && m.MemoryMB.ValueInt64() != d.MemoryMB {
			body["memory_mb"] = m.MemoryMB.ValueInt64()
		}
		if len(body) == 0 {
			return nil
		}
		var out databaseUpdateAPI
		appr, err := r.c.Do(ctx, client.OpUpdateDatabase, r.params(m), body, &out)
		if err != nil {
			return err
		}
		ids := []string{}
		for _, j := range out.Jobs {
			ids = append(ids, j.JobID)
		}
		if appr != nil {
			ids = appr.JobIDs()
		}
		if err := r.c.WaitJobs(ctx, ids); err != nil {
			return err
		}
	}
	return fmt.Errorf("version %s, storage %s and memory %d MiB are not in place after four steps: see the database in the console", str(m.Version), str(m.StorageID), m.MemoryMB.ValueInt64())
}

// newerMajor: to is a later Postgres major than from (both whole numbers).
func newerMajor(from, to string) bool {
	f, err1 := strconv.Atoi(from)
	t, err2 := strconv.Atoi(to)
	return err1 == nil && err2 == nil && t > f
}
