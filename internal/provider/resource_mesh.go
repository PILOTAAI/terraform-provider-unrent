package provider

// P22 D: network (docs/terraform-v2.md §3.D): unrent_mesh — an environment's WireGuard mesh and its environment key
// (docs/scaling.md §4–§5), as Environments → Servers of this environment sets them.
//
//   - The mesh: on or off. Each server makes its own WireGuard key and reports only the public half (mesh.join); no
//     private key ever reaches Unrent or this provider. Everything else (peers, exports, imports) is derived by Unrent
//     from what runs where.
//   - The environment key (environment_key = true): made HERE, on this machine, as the console makes it in the
//     browser — an age identity, wrapped (sealed) to every server of the environment's public recipient, then
//     forgotten. Only the public recipient and the wraps are sent; the identity is never in the plan, the state, a log
//     or a request. A server that joined the environment since is given the key by a server that holds it
//     (policy.envkey.wrap, a policy job held for approvers' passkeys); key_rotation rotates it (policy.envkey.rotate,
//     held for passkeys), and a server that left the environment but still holds the key shows as a change of
//     key_rotation. The provider prints each approval page and waits; it never approves.
//
// Destroying it turns the mesh off. The environment key cannot be deleted: it goes with the environment.

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"filippo.io/age"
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

// meshAPI is the API's NetworkMesh.
type meshAPI struct {
	Env        string `json:"env"`
	Enabled    bool   `json:"enabled"`
	ListenPort int64  `json:"listen_port"`
	Servers    []struct {
		AgentID string  `json:"agent_id"`
		Address *string `json:"address"`
		State   string  `json:"state"`
	} `json:"servers"`
}

// meshKeyAPI is the API's NetworkEnvironmentKey.
type meshKeyAPI struct {
	Env string `json:"env"`
	Key *struct {
		Recipient string `json:"recipient"`
		Version   int64  `json:"version"`
		State     string `json:"state"`
	} `json:"key"`
	Servers []meshKeyServerAPI `json:"servers"`
}

type meshKeyServerAPI struct {
	AgentID              string          `json:"agent_id"`
	Member               bool            `json:"member"`
	Recipient            *string         `json:"recipient"`
	RecipientAttestation json.RawMessage `json:"recipient_attestation"` // docs/agent-keys.md §8.1
	State                string          `json:"state"`
}

// wrapClaims are the member servers a new environment key is wrapped to, with their signed attestations; an error
// for a member without a usable key, or an environment on no server.
func (k *meshKeyAPI) wrapClaims(env string) ([]recipientClaim, error) {
	var out []recipientClaim
	for _, s := range k.Servers {
		if !s.Member {
			continue
		}
		if s.Recipient == nil || *s.Recipient == "" {
			return nil, errorf("the server %s has no usable encryption key yet", s.AgentID)
		}
		out = append(out, recipientClaim{Agent: s.AgentID, Recipient: *s.Recipient, Attestation: s.RecipientAttestation})
	}
	if len(out) == 0 {
		return nil, errorf("the environment %s runs on no server yet: deploy a service there first (the key is wrapped to its servers)", env)
	}
	return out, nil
}

// A member server that holds the key, or is about to.
func meshKeyHeld(state string) bool {
	return state == "installed" || state == "installing" || state == "wrapping"
}

type meshResource struct{ base }

func newMeshResource() resource.Resource { return &meshResource{} }

type meshModel struct {
	ID             types.String `tfsdk:"id"`
	Environment    types.String `tfsdk:"environment"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	EnvironmentKey types.Bool   `tfsdk:"environment_key"`
	KeyRotation    types.String `tfsdk:"key_rotation"`
	ListenPort     types.Int64  `tfsdk:"listen_port"`
	Addresses      types.Map    `tfsdk:"addresses"`
	ServerStates   types.Map    `tfsdk:"server_states"`
	KeyRecipient   types.String `tfsdk:"key_recipient"`
	KeyVersion     types.Int64  `tfsdk:"key_version"`
	KeyServers     types.Map    `tfsdk:"key_servers"`
}

func (r *meshResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_mesh"
}

func (r *meshResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An environment's WireGuard mesh (its servers reach each other's services and databases by name, only within the environment) and its environment key (secrets sealed once to the environment instead of to each server). Each server makes its own WireGuard key; only public keys reach Unrent. The environment key is made on this machine, wrapped to every server of the environment and forgotten: only its public recipient and the wraps are sent, never the identity, and nothing secret is in the state. Giving the key to a server that joined since, and rotating it, are policy jobs: the provider prints the approval page and waits for approvers' passkeys. Needs the environment's admin. Destroying it turns the mesh off; the environment key stays until the environment is deleted." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The environment.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{envValidator()},
				MarkdownDescription: "The environment.",
			},
			"enabled": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "The mesh is on (it needs the environment to run on at least two servers).",
			},
			"environment_key": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "The environment has a key held by every one of its servers: made on this machine if there is none, and given (a policy job, approvers' passkeys) to each server that joined since. A server without it shows as a change. `false` leaves the key as it is (it cannot be deleted).",
			},
			"key_rotation": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Change it to rotate the environment key (a policy job, approvers' passkeys): a remaining server makes a new key, re-seals every secret sealed to the environment and wraps it to exactly the environment's servers. A server that left the environment but still holds the key shows as a change here.",
			},
			"listen_port":   schema.Int64Attribute{Computed: true, MarkdownDescription: "The WireGuard port on every server (UDP)."},
			"addresses":     schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Each server's mesh address (10.89.0.0/16), by server id."},
			"server_states": schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Each server's mesh state (`applied`, `joining`, `failed`, `off`, …), by server id."},
			"key_recipient": schema.StringAttribute{Computed: true, MarkdownDescription: "The environment key's public recipient (`age1…`): what secrets are sealed to."},
			"key_version":   schema.Int64Attribute{Computed: true, MarkdownDescription: "The environment key's version (1, then one more per rotation)."},
			"key_servers":   schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Each server's state of the key (`installed`, `missing`, `wrapping`, `stale`, …), by server id."},
		},
	}
}

func (r *meshResource) mesh(ctx context.Context, env string) (*meshAPI, error) {
	var m meshAPI
	return &m, r.c.Get(ctx, client.OpGetNetworkMesh, client.Params{"env": env}, nil, &m)
}

func (r *meshResource) key(ctx context.Context, env string) (*meshKeyAPI, error) {
	var k meshKeyAPI
	return &k, r.c.Get(ctx, client.OpGetNetworkEnvironmentKey, client.Params{"env": env}, nil, &k)
}

// meshKeyCreate makes the environment key on this machine and sends only its recipient and its wraps. The identity
// lives in this function only, and is wrapped only to member servers that signed their keys with the signing key
// pinned for them (docs/agent-keys.md §8.1): every one is checked before the identity is made.
func (r *meshResource) meshKeyCreate(ctx context.Context, env string, k *meshKeyAPI, trust *sealTrust) error {
	claims, err := k.wrapClaims(env)
	if err != nil {
		return err
	}
	if err := trust.recipients(claims); err != nil {
		return err
	}
	wraps := map[string]string{}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return err
	}
	for _, c := range claims {
		w, err := client.Seal(c.Recipient, id.String())
		if err != nil {
			return err
		}
		wraps[c.Agent] = w
	}
	body := map[string]any{"recipient": id.Recipient().String(), "wraps": wraps}
	_, err = r.c.Do(ctx, client.OpCreateNetworkEnvironmentKey, client.Params{"env": env}, body, nil)
	return err
}

// meshKeyJob runs a key operation that is a policy job (held for passkeys) and waits for it.
func (r *meshResource) meshKeyJob(ctx context.Context, op client.Operation, env string, body map[string]any) error {
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, op, client.Params{"env": env}, body, &out)
	if err != nil {
		return err
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	return r.c.WaitJobs(ctx, ids)
}

// apply brings the environment to the plan: the mesh on or off, then the key (made, shared or rotated). A key to be
// made here is wrapped only to servers trust checked, before anything of the change is sent.
func (r *meshResource) apply(ctx context.Context, m *meshModel, rotate bool, trust *sealTrust) error {
	env := m.Environment.ValueString()
	cur, err := r.mesh(ctx, env)
	if err != nil {
		return err
	}
	if m.EnvironmentKey.ValueBool() {
		k, err := r.key(ctx, env)
		if err != nil {
			return err
		}
		// A member without a usable key, or none at all, is reported where the key is made (below).
		if claims, err := k.wrapClaims(env); k.Key == nil && err == nil {
			if err := trust.recipients(claims); err != nil {
				return err
			}
		}
	}
	switch {
	case m.Enabled.ValueBool() && !cur.Enabled:
		_, err = r.c.Do(ctx, client.OpEnableNetworkMesh, client.Params{"env": env}, nil, nil)
	case !m.Enabled.ValueBool() && cur.Enabled:
		_, err = r.c.Do(ctx, client.OpDisableNetworkMesh, client.Params{"env": env}, nil, nil)
	}
	if err != nil {
		return err
	}
	if m.EnvironmentKey.ValueBool() {
		k, err := r.key(ctx, env)
		if err != nil {
			return err
		}
		switch {
		case k.Key == nil:
			if err := r.meshKeyCreate(ctx, env, k, trust); err != nil {
				return err
			}
		case rotate:
			// A rotation wraps the new key to exactly the environment's servers: no server needs sharing after it.
			if err := r.meshKeyJob(ctx, client.OpRotateNetworkEnvironmentKey, env, map[string]any{}); err != nil {
				return err
			}
		default:
			for _, s := range k.Servers {
				if s.Member && !meshKeyHeld(s.State) {
					if err := r.meshKeyJob(ctx, client.OpShareNetworkEnvironmentKey, env, map[string]any{"agent_id": s.AgentID}); err != nil {
						return err
					}
				}
			}
		}
	}
	return r.refresh(ctx, m, false)
}

func (r *meshResource) refresh(ctx context.Context, m *meshModel, drift bool) error {
	env := m.Environment.ValueString()
	ms, err := r.mesh(ctx, env)
	if err != nil {
		return err
	}
	k, err := r.key(ctx, env)
	if err != nil {
		return err
	}
	m.ID = types.StringValue(env)
	m.Enabled = types.BoolValue(ms.Enabled)
	m.ListenPort = types.Int64Value(ms.ListenPort)
	addr, states := map[string]string{}, map[string]string{}
	for _, s := range ms.Servers {
		if s.Address != nil {
			addr[s.AgentID] = *s.Address
		}
		states[s.AgentID] = s.State
	}
	m.Addresses, _ = types.MapValueFrom(ctx, types.StringType, addr)
	m.ServerStates, _ = types.MapValueFrom(ctx, types.StringType, states)
	keyStates := map[string]string{}
	all, imported := true, m.EnvironmentKey.IsNull()
	var left []string
	for _, s := range k.Servers {
		keyStates[s.AgentID] = s.State
		if s.Member && !meshKeyHeld(s.State) {
			all = false
		}
		if !s.Member && meshKeyHeld(s.State) {
			left = append(left, s.AgentID)
		}
	}
	m.KeyServers, _ = types.MapValueFrom(ctx, types.StringType, keyStates)
	if k.Key == nil {
		m.KeyRecipient, m.KeyVersion = types.StringNull(), types.Int64Null()
	} else {
		m.KeyRecipient, m.KeyVersion = types.StringValue(k.Key.Recipient), types.Int64Value(k.Key.Version)
	}
	// Managed (or imported): true only while every server of the environment holds the key; unmanaged stays false.
	if imported || m.EnvironmentKey.ValueBool() {
		m.EnvironmentKey = types.BoolValue(k.Key != nil && all)
		if drift && k.Key != nil && len(left) > 0 && !imported {
			sort.Strings(left)
			m.KeyRotation = types.StringValue(strings.TrimSpace(str(m.KeyRotation) + " (still held by " + strings.Join(left, ", ") + ", no longer in the environment)"))
		}
	}
	return nil
}

func (r *meshResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m meshModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new resource has pinned nothing: each server's key is pinned on first use
	err := r.apply(ctx, &m, false, trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Setting the mesh failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *meshResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m meshModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.refresh(ctx, &m, true)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the mesh failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *meshResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st meshModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A rotation only of a key that existed before this apply (a key made now is new already).
	rotate := !m.KeyRotation.Equal(st.KeyRotation) && st.KeyRecipient.ValueString() != ""
	trust := newSealTrust(ctx, r.c, req.Private)
	err := r.apply(ctx, &m, rotate, trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Changing the mesh failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *meshResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m meshModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env := m.Environment.ValueString()
	cur, err := r.mesh(ctx, env)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Reading the mesh failed", err)
		return
	}
	if err == nil && cur.Enabled {
		if _, err := r.c.Do(ctx, client.OpDisableNetworkMesh, client.Params{"env": env}, nil, nil); err != nil && !client.IsNotFound(err) {
			fail(&resp.Diagnostics, "Turning the mesh off failed", err)
			return
		}
	}
	if known(m.KeyRecipient) {
		resp.Diagnostics.AddWarning("The environment key stays", "An environment key cannot be deleted: it stays (with the secrets sealed to it) until the environment "+env+" is deleted.")
	}
}

func (r *meshResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !envRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected an environment name such as production, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
