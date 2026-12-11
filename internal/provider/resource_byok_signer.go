package provider

// P22 D: ci-policy (docs/terraform-v2.md §3.D, docs/byok.md): unrent_byok_signer, the organisation's own job-signing
// key. The signer (tools/unrent-signer) runs on the customer's side and keeps the private key: this resource only
// registers the signer's address and the key's id and PUBLIC key (what `unrent-signer keygen` prints), and nothing here
// ever reads, takes or stores a private key. With active = true (the default) it then has the signer prove it holds the
// key and switches every server to it: a policy.jobkey.set job per server, signed with the key the server trusts now and
// held for approver passkeys, which the provider waits for and never approves. A new key_id rotates (the old key signs
// the switch, then is retired); active = false, or destroying an active signer, leaves BYOK (policy.jobkey.clear per
// server, signed by the organisation's signer, with passkeys) and retires the key. A retired key cannot come back: use
// a new key_id. Recovering a lost key (a quorum of approvers on Unrent's key) stays in the console. Needs an owner.

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	byokKeyIDRe     = regexpMust(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	byokPublicKeyRe = regexpMust(`^[A-Za-z0-9_-]{43}$`)
)

// byokKeyAPI is the ByokKey component.
type byokKeyAPI struct {
	KeyID       string `json:"key_id"`
	PublicKey   string `json:"public_key"`
	Fingerprint string `json:"fingerprint"`
	Status      string `json:"status"`
	Proved      bool   `json:"proved"`
}

// byokStateAPI is the ByokState component.
type byokStateAPI struct {
	Mode   string  `json:"mode"`
	Active *string `json:"active"`
	Signer *struct {
		URL               string `json:"url"`
		ClientKey         string `json:"client_key"`
		ClientFingerprint string `json:"client_fingerprint"`
		Status            string `json:"status"`
	} `json:"signer"`
	Keys    []byokKeyAPI `json:"keys"`
	Servers []struct {
		AgentID string `json:"agent_id"`
		InStep  bool   `json:"in_step"`
	} `json:"servers"`
	Results []struct {
		KeyID  string `json:"key_id"`
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Detail string `json:"detail"`
	} `json:"results"`
}

func (s *byokStateAPI) key(id string) *byokKeyAPI {
	for i := range s.Keys {
		if s.Keys[i].KeyID == id {
			return &s.Keys[i]
		}
	}
	return nil
}

type byokSignerResource struct{ base }

func newByokSignerResource() resource.Resource { return &byokSignerResource{} }

type byokSignerModel struct {
	ID                types.String `tfsdk:"id"`
	URL               types.String `tfsdk:"url"`
	KeyID             types.String `tfsdk:"key_id"`
	PublicKey         types.String `tfsdk:"public_key"`
	Active            types.Bool   `tfsdk:"active"`
	ClientKey         types.String `tfsdk:"client_key"`
	ClientFingerprint types.String `tfsdk:"client_fingerprint"`
	Fingerprint       types.String `tfsdk:"fingerprint"`
	KeyStatus         types.String `tfsdk:"key_status"`
	SignerStatus      types.String `tfsdk:"signer_status"`
	ServersBehind     types.Set    `tfsdk:"servers_behind"`
}

func (r *byokSignerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_byok_signer"
}

func (r *byokSignerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation's own job-signing key (BYOK, one per organisation): after the switch every server accepts only jobs your signer signed, so neither Unrent nor a compromised control plane can have a job run without it. The signer (`tools/unrent-signer`) runs on your side and keeps the private key; this resource registers only its address and the key's id and **public** key (what `unrent-signer keygen` prints) and never handles a private key. With `active = true` (the default) the signer must prove it holds the key (put `client_key` in its `control_plane_keys` first: apply with `active = false` to read it), then every server gets a `policy.jobkey.set` job held for approver passkeys, which the provider waits for and never approves. A new `key_id` rotates to it (the old key signs the switch and is retired). `active = false`, or destroying an active signer, goes back to Unrent's key (`policy.jobkey.clear` per server, signed by your signer, with passkeys) and retires the key; a retired key cannot be activated again. Recovering a lost key stays in the console. Needs an owner.",
		Attributes: map[string]schema.Attribute{
			"id":  schema.StringAttribute{Computed: true, MarkdownDescription: "`<org>/byok`: one per organisation (stays the same across rotations).", PlanModifiers: keep},
			"url": schema.StringAttribute{Required: true, MarkdownDescription: "The signer: `https://…` on port 443 with a public DNS name (put it behind your TLS proxy).", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^https://`), "an https:// URL")}},
			"key_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The key's id, as in the signer's `keys` (e.g. `acme-1`). A new id rotates every server to the new key.",
				Validators: []validator.String{stringvalidator.RegexMatches(byokKeyIDRe, "letters, digits, _ . - (at most 64)")},
			},
			"public_key": schema.StringAttribute{
				Required: true, MarkdownDescription: "The key's base64url Ed25519 **public** key, as `unrent-signer keygen` prints it. Never the private key (a PEM file): it stays with the signer.",
				Validators: []validator.String{stringvalidator.RegexMatches(byokPublicKeyRe, "the 43-character base64url Ed25519 public key `unrent-signer keygen` printed")},
			},
			"active": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Whether every server should verify jobs under this key (default true). False registers it only (to read `client_key` first), or leaves BYOK when it was active.",
			},
			"client_key":         schema.StringAttribute{Computed: true, MarkdownDescription: "The control plane's request key (public): put it in the signer's `control_plane_keys`.", PlanModifiers: keep},
			"client_fingerprint": schema.StringAttribute{Computed: true, MarkdownDescription: "Its fingerprint, to compare with the signer's.", PlanModifiers: keep},
			"fingerprint":        schema.StringAttribute{Computed: true, MarkdownDescription: "The key's fingerprint: compare it with `unrent-signer serve` and `sudo unrent status` (`job_signing`) on a server."},
			"key_status":         schema.StringAttribute{Computed: true, MarkdownDescription: "registered, active, retired or lost."},
			"signer_status":      schema.StringAttribute{Computed: true, MarkdownDescription: "untested, ok, unreachable or invalid (jobs fail closed while the signer cannot sign)."},
			"servers_behind": schema.SetAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Servers (`agt_…`) not on the key the organisation wants yet (a switch waiting for a passkey, or an agent too old for BYOK).",
			},
		},
	}
}

func (r *byokSignerResource) view(ctx context.Context) (*byokStateAPI, error) {
	var s byokStateAPI
	if err := r.c.Get(ctx, client.OpGetByok, nil, nil, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// set copies the organisation's job-signing state for the model's key; false: the key (or the signer) is gone.
func (r *byokSignerResource) set(m *byokSignerModel, s *byokStateAPI) bool {
	id := str(m.KeyID)
	if id == "" { // imported: the key in force, else the newest one still usable
		if s.Active != nil {
			id = *s.Active
		} else {
			for _, k := range s.Keys {
				if k.Status == "registered" {
					id = k.KeyID
				}
			}
		}
	}
	k := s.key(id)
	if k == nil || s.Signer == nil {
		return false
	}
	m.ID = types.StringValue(r.c.Org + "/byok")
	m.KeyID = types.StringValue(k.KeyID)
	m.URL = types.StringValue(s.Signer.URL)
	m.PublicKey = types.StringValue(k.PublicKey)
	m.Active = types.BoolValue(s.Active != nil && *s.Active == k.KeyID)
	m.ClientKey = types.StringValue(s.Signer.ClientKey)
	m.ClientFingerprint = types.StringValue(s.Signer.ClientFingerprint)
	m.Fingerprint = types.StringValue(k.Fingerprint)
	m.KeyStatus = types.StringValue(k.Status)
	m.SignerStatus = types.StringValue(s.Signer.Status)
	behind := []string{}
	for _, sv := range s.Servers {
		if !sv.InStep {
			behind = append(behind, sv.AgentID)
		}
	}
	sort.Strings(behind)
	m.ServersBehind = stringsToSet(behind)
	return true
}

// prove has the signer prove it holds the key (POST /byok/test): it must be reachable, trust this control plane's
// request key and hold exactly the registered key.
func (r *byokSignerResource) prove(ctx context.Context, keyID string) error {
	var s byokStateAPI
	if _, err := r.c.Do(ctx, client.OpTestByokSigner, nil, nil, &s); err != nil {
		return err
	}
	for _, x := range s.Results {
		if x.KeyID != keyID {
			continue
		}
		if x.OK {
			return nil
		}
		hint := ""
		if s.Signer != nil {
			hint = fmt.Sprintf(" Put the control-plane key %s in the signer's control_plane_keys, list %s in its keys, start it at %s, then apply again (or apply with active = false first).", s.Signer.ClientKey, keyID, s.Signer.URL)
		}
		return fmt.Errorf("the signer did not prove it holds %s (%s: %s).%s", keyID, x.Error, x.Detail, hint)
	}
	return fmt.Errorf("the signer was not asked for %s: the key is not registered or not in use", keyID)
}

// wait waits for every server's held policy job of a switch.
func (r *byokSignerResource) wait(ctx context.Context, appr *client.Approval) error {
	if appr == nil {
		return nil
	}
	return r.c.WaitJobs(ctx, appr.JobIDs())
}

func (r *byokSignerResource) activate(ctx context.Context, keyID string) error {
	gone := fmt.Errorf("key %s was retired or lost: a key the organisation left or rotated away from cannot be activated again; generate a new one with `unrent-signer keygen` and set key_id and public_key", keyID)
	v, err := r.view(ctx)
	if err != nil {
		return err
	}
	if k := v.key(keyID); k != nil && (k.Status == "retired" || k.Status == "lost") {
		return gone
	}
	if err := r.prove(ctx, keyID); err != nil {
		return err
	}
	var s byokStateAPI
	appr, err := r.c.Do(ctx, client.OpActivateByokKey, client.Params{"byokkey": keyID}, nil, &s)
	if client.IsNotFound(err) {
		return gone
	}
	if err != nil {
		return err
	}
	return r.wait(ctx, appr)
}

func (r *byokSignerResource) leave(ctx context.Context) error {
	var s byokStateAPI
	appr, err := r.c.Do(ctx, client.OpLeaveByok, nil, nil, &s)
	if err != nil {
		return err
	}
	return r.wait(ctx, appr)
}

func (r *byokSignerResource) register(ctx context.Context, m *byokSignerModel, url, key bool) error {
	var s byokStateAPI
	if url {
		if _, err := r.c.Do(ctx, client.OpSetByokSigner, nil, map[string]any{"url": m.URL.ValueString()}, &s); err != nil {
			return err
		}
	}
	if key {
		if _, err := r.c.Do(ctx, client.OpAddByokKey, nil, map[string]any{"key_id": m.KeyID.ValueString(), "public_key": m.PublicKey.ValueString()}, &s); err != nil {
			return err
		}
	}
	return nil
}

func (r *byokSignerResource) refresh(ctx context.Context, m *byokSignerModel) error {
	s, err := r.view(ctx)
	if err != nil {
		return err
	}
	if !r.set(m, s) {
		return errors.New("the key or the signer is not registered any more")
	}
	return nil
}

func (r *byokSignerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m byokSignerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.register(ctx, &m, true, true); err != nil {
		fail(&resp.Diagnostics, "Registering the signer failed", err)
		return
	}
	if m.Active.ValueBool() {
		if err := r.activate(ctx, m.KeyID.ValueString()); err != nil {
			fail(&resp.Diagnostics, "Switching the servers to the organisation's key failed", err)
			return
		}
	}
	if err := r.refresh(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Reading the job-signing state failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *byokSignerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m byokSignerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.view(ctx)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the job-signing state failed", err)
		return
	}
	if !r.set(&m, s) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *byokSignerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st byokSignerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	urlChanged := !m.URL.Equal(st.URL)
	keyChanged := !m.KeyID.Equal(st.KeyID) || !m.PublicKey.Equal(st.PublicKey)
	if err := r.register(ctx, &m, urlChanged, keyChanged); err != nil {
		fail(&resp.Diagnostics, "Registering the signer failed", err)
		return
	}
	switch {
	case m.Active.ValueBool() && (urlChanged || keyChanged || !st.Active.ValueBool()):
		if err := r.activate(ctx, m.KeyID.ValueString()); err != nil {
			fail(&resp.Diagnostics, "Switching the servers to the organisation's key failed", err)
			return
		}
	case !m.Active.ValueBool() && st.Active.ValueBool():
		if err := r.leave(ctx); err != nil {
			fail(&resp.Diagnostics, "Going back to Unrent's key failed", err)
			return
		}
	}
	if err := r.refresh(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Reading the job-signing state failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete goes back to Unrent's key when this key is the active one; the signer and the (retired) key stay listed.
func (r *byokSignerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m byokSignerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.view(ctx)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the job-signing state failed", err)
		return
	}
	if s.Active == nil || *s.Active != m.KeyID.ValueString() {
		return
	}
	if err := r.leave(ctx); err != nil {
		fail(&resp.Diagnostics, "Going back to Unrent's key failed", err)
	}
}

func (r *byokSignerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "byok" && req.ID != r.c.Org+"/byok" {
		resp.Diagnostics.AddError("Invalid import id", "expected byok (the organisation's signer and the key in force), got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), r.c.Org+"/byok")...)
}
