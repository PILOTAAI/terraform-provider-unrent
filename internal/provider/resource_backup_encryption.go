package provider

// P22 C (docs/terraform-v2.md §3.C): the organisation's backup recipient (docs/backup-encryption.md). Only the PUBLIC
// half of the recovery kit ever reaches Terraform or Unrent: the identity (AGE-SECRET-KEY-…) is made and kept where
// the customer keeps it (age-keygen on an offline machine, a password manager, a printed kit), and this resource
// refuses one at plan time. Setting or rotating the recipient is a policy job on every server (approver passkeys sign
// the exact recipient); the provider prints the approval page and waits. There is no way to turn backup encryption off,
// so destroy only forgets the resource.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var backupRecipientRe = regexpMust(`^age1[02-9ac-hj-np-z]{58}$`)

// backupEncryptionAPI is GET /backup-encryption (the BackupEncryption component).
type backupEncryptionAPI struct {
	KeyID     *string `json:"key_id"`
	Recipient *string `json:"recipient"`
	Servers   []struct {
		AgentID string  `json:"agent_id"`
		State   string  `json:"state"`
		JobID   *string `json:"job_id"`
		Error   *string `json:"error"`
	} `json:"servers"`
}

// backupRecipientValidator checks the recipient without repeating the value in its error (a pasted identity must not
// reach a log; stringvalidator.RegexMatches would print it).
type backupRecipientValidator struct{}

func (backupRecipientValidator) Description(context.Context) string {
	return "an age X25519 recipient (age1 and 58 characters): the public half only"
}
func (v backupRecipientValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (backupRecipientValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || backupRecipientRe.MatchString(req.ConfigValue.ValueString()) {
		return
	}
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(req.ConfigValue.ValueString())), "AGE-SECRET-KEY-") {
		resp.Diagnostics.AddAttributeError(req.Path, "That is the identity, not the recipient",
			"recipient takes the PUBLIC key (age1…, what `age-keygen -y` prints). The identity (AGE-SECRET-KEY-…) must never reach Terraform or Unrent: remove it from the configuration, and treat it as exposed if it was committed anywhere.")
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Not an age recipient", "recipient must be an age X25519 recipient: age1 and 58 lower-case characters (the value is not shown).")
}

type backupEncryptionResource struct{ base }

func newBackupEncryptionResource() resource.Resource { return &backupEncryptionResource{} }

type backupEncryptionModel struct {
	ID        types.String `tfsdk:"id"`
	Recipient types.String `tfsdk:"recipient"`
	KitSaved  types.Bool   `tfsdk:"kit_saved"`
	KeyID     types.String `tfsdk:"key_id"`
	SetOn     types.List   `tfsdk:"set_on"`
	Servers   types.List   `tfsdk:"servers"`
}

func (r *backupEncryptionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_backup_encryption"
}

func (r *backupEncryptionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation's backup recipient (one per organisation): every server encrypts each backup to it before it leaves the server. Only the PUBLIC half of the recovery kit: make the identity with `age-keygen` where it stays (it is what restores backups if Unrent is gone), and give its `age1…` recipient here; an `AGE-SECRET-KEY-…` is refused. Setting or changing it is a policy job on every server: the provider prints the approval page and waits for approvers' passkeys; a server enrolled later gets it on its own (its job waits for an approval too, which the next apply waits for). A recipient used before cannot come back. Off-site targets (`unrent_offsite_target`, `unrent_storage_target`) need it on their server first. Needs an org admin. Destroy only forgets it: backup encryption cannot be turned off.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"recipient": schema.StringAttribute{
				Required: true, MarkdownDescription: "The age X25519 recipient (`age1…`, the public key). A change rotates: new backups are encrypted to the new recipient, older ones still need the old identity.",
				Validators: []validator.String{backupRecipientValidator{}},
			},
			"kit_saved": schema.BoolAttribute{Required: true, MarkdownDescription: "`true`: the identity is saved where Unrent cannot read it. Unrent never sees it and cannot show it again; without it no backup can be restored once Unrent is gone."},
			"key_id":    schema.StringAttribute{Computed: true, MarkdownDescription: "The kit's id (`rk_…`), made here at each new recipient.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"set_on":    schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The servers that hold the recipient (sorted)."},
			"servers":   schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Every server of the organisation (sorted)."},
		},
	}
}

func (r *backupEncryptionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m backupEncryptionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !m.KitSaved.IsNull() && !m.KitSaved.IsUnknown() && !m.KitSaved.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("kit_saved"), "Save the identity first", "Set kit_saved = true once the identity is saved where Unrent cannot read it: Unrent cannot show it again.")
	}
}

func (r *backupEncryptionResource) get(ctx context.Context) (*backupEncryptionAPI, error) {
	var out backupEncryptionAPI
	if err := r.c.Get(ctx, client.OpGetBackupEncryption, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *backupEncryptionResource) set(m *backupEncryptionModel, b *backupEncryptionAPI) {
	m.ID = types.StringValue(r.c.Org + "/backup-encryption")
	m.Recipient = nullStr(b.Recipient)
	m.KeyID = nullStr(b.KeyID)
	var all, setOn []string
	for _, s := range b.Servers {
		all = append(all, s.AgentID)
		if s.State == "set" {
			setOn = append(setOn, s.AgentID)
		}
	}
	m.Servers = sortedList(all)
	m.SetOn = sortedList(setOn)
}

func backupNewKeyID() (string, error) {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "rk_" + hex.EncodeToString(b), nil
}

// converge makes the configured recipient the active one and waits until every server holds it: a new recipient is
// sent to every server (one policy job each, approved together on the run's change set); a server whose job failed or
// expired is sent it again; one whose job still waits for its approval is waited for.
func (r *backupEncryptionResource) converge(ctx context.Context, m *backupEncryptionModel) error {
	b, err := r.get(ctx)
	if err != nil {
		return err
	}
	want := m.Recipient.ValueString()
	if b.Recipient == nil || *b.Recipient != want {
		keyID, err := backupNewKeyID()
		if err != nil {
			return err
		}
		appr, err := r.c.Do(ctx, client.OpSetBackupEncryption, nil, map[string]any{"recipient": want, "key_id": keyID, "kit_saved": true}, nil)
		if err != nil {
			return err
		}
		if appr != nil {
			if err := r.c.WaitJobs(ctx, appr.JobIDs()); err != nil {
				return err
			}
		}
		if b, err = r.get(ctx); err != nil {
			return err
		}
	}
	var wait []string
	for _, s := range b.Servers {
		switch {
		case s.State == "set":
		case slices.Contains([]string{"pending_approval", "sending", "issued"}, s.State) && s.JobID != nil:
			wait = append(wait, *s.JobID)
		default: // failed, not_sent: send it again
			var out struct {
				JobID string `json:"job_id"`
			}
			appr, err := r.c.Do(ctx, client.OpResendBackupEncryption, client.Params{"agent": s.AgentID}, map[string]any{}, &out)
			if err != nil {
				return err
			}
			if appr != nil {
				wait = append(wait, appr.JobIDs()...)
			} else {
				wait = append(wait, out.JobID)
			}
		}
	}
	if err := r.c.WaitJobs(ctx, wait); err != nil {
		return err
	}
	if b, err = r.get(ctx); err != nil {
		return err
	}
	r.set(m, b)
	return nil
}

func (r *backupEncryptionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m backupEncryptionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.converge(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the backup recipient failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *backupEncryptionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m backupEncryptionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.converge(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the backup recipient failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *backupEncryptionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m backupEncryptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b, err := r.get(ctx)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the backup recipient failed", err)
		return
	}
	if b.Recipient == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	if m.KitSaved.IsNull() {
		m.KitSaved = types.BoolValue(true) // imported: a kit the console made was saved before it was set
	}
	r.set(&m, b)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ModifyPlan: a new recipient gets a new kit id; a server that does not hold the recipient yet is sent it again.
func (r *backupEncryptionResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state backupEncryptionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Recipient.Equal(state.Recipient) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("key_id"), types.StringUnknown())...)
		resp.Diagnostics.AddWarning("The backup recipient rotates", "New backups are encrypted to the new recipient once approvers sign it on every server. Keep the old identity: backups made before still need it.")
	}
	if !state.SetOn.IsUnknown() && !state.Servers.IsUnknown() && !state.SetOn.Equal(state.Servers) {
		resp.Diagnostics.AddWarning("The backup recipient is sent again", "Not every server holds it ("+strings.Join(elems(state.SetOn), ", ")+" of "+strings.Join(elems(state.Servers), ", ")+"): the apply sends it to the others and waits for approvers' passkeys.")
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("set_on"), types.ListUnknown(types.StringType))...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("servers"), types.ListUnknown(types.StringType))...)
	}
}

// Delete forgets the resource: backup encryption cannot be turned off, and servers keep encrypting to the recipient.
func (r *backupEncryptionResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The backup recipient stays", "Unrent has no way to turn backup encryption off (by design): servers keep encrypting backups to this recipient. The resource is only removed from the state.")
}

func (r *backupEncryptionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
