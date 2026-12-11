package provider

// docs/agent-keys.md §8.1 in the Unrent repository: before a secret is sealed to a key Unrent's API names, the server
// that holds the key must have signed it with its own signing key (a recipient attestation, internal/attest), and that
// signing key must be the one this resource pinned for the server. A control plane, or a proxy between it and this
// computer, that names a key of its own has no such signature, so it cannot receive the plaintext.
//
// The pins are the CLI's agent-keys.json kept per resource: one signing key per (API, organisation, server), pinned
// on first use, in the resource's private state (agent_pins), which lives with the state and never shows in a plan.
// The rules are the CLI's (agent/internal/cli/agentpins.go, trustEnvKeys and trustRecipients):
//
//   - an environment key (env.key) needs at least one attestation, and every one the API relayed must be for exactly
//     this organisation, environment and key, unexpired, signed by the key pinned for its server (or pinned now);
//   - a server's own key (app.secret) needs that server's attestation of exactly that recipient;
//   - a changed signing key is refused with both fingerprints unless accept_server_keys lists the new one;
//   - a key no server signed is refused unless trust_unattested, and then named in a warning.
//
// Everything is checked before anything is sealed, and a refusal names the environment, the server and the
// fingerprints only: never a value.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"unrent.dev/terraform-provider-unrent/internal/attest"
	"unrent.dev/terraform-provider-unrent/internal/client"
)

// pinsKey is the private state key of a resource's pinned server keys.
const pinsKey = "agent_pins"

var fingerprintRe = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

type agentPin struct {
	Key       string `json:"key"`
	FirstSeen string `json:"first_seen"`
}

type agentPins struct {
	V    int                 `json:"v"`
	Pins map[string]agentPin `json:"pins"`
}

func pinKey(api, org, agent string) string { return api + "|" + org + "|" + agent }

type privateSetter interface {
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

// sealRefusal is a key the provider would not seal to: what to check is in the message, and nothing was sent.
type sealRefusal struct{ msg string }

func (e *sealRefusal) Error() string { return e.msg }

func refuse(f string, a ...any) error {
	return &sealRefusal{msg: fmt.Sprintf(f, a...) + " Nothing was sealed or sent."}
}

// envKeyClaim is one environment key the API named for sealing (the environment and the key's public half), with the
// env.key attestations it relayed beside it (key_attestations: one per server that holds the key; none from older agents).
type envKeyClaim struct {
	Env          string
	Recipient    string
	Attestations []json.RawMessage
}

// recipientClaim is one server's own key the API named for sealing, with the app.secret attestation it relayed for it
// (recipient_attestation; null or absent: none).
type recipientClaim struct {
	Agent       string
	Recipient   string
	Attestation json.RawMessage
}

// sealTrust checks claims for one operation of one resource. The pins it changes are written back (save) only by an
// operation whose every check passed.
type sealTrust struct {
	ctx      context.Context
	c        *client.Client
	prior    privateState // nil: a resource being created has no pins yet
	pins     *agentPins
	dirty    bool        // a key was pinned or replaced
	passed   bool        // the last check passed as a whole
	warnings [][2]string // summary, detail
}

func newSealTrust(ctx context.Context, c *client.Client, prior privateState) *sealTrust {
	return &sealTrust{ctx: ctx, c: c, prior: prior}
}

func (t *sealTrust) now() time.Time {
	if t.c.Now != nil {
		return t.c.Now()
	}
	return time.Now()
}

func (t *sealTrust) load() error {
	if t.pins != nil {
		return nil
	}
	p := &agentPins{V: 1, Pins: map[string]agentPin{}}
	if t.prior != nil {
		b, d := t.prior.GetKey(t.ctx, pinsKey)
		if d.HasError() {
			return refuse("The server keys this resource pinned could not be read from its state.")
		}
		if len(b) > 0 {
			if json.Unmarshal(b, p) != nil || p.V != 1 || p.Pins == nil {
				return refuse("The server keys this resource pinned in its state are damaged: replace the resource (`-replace`) to pin every server's key again on next use, after checking them with whoever runs the servers.")
			}
		}
	}
	t.pins = p
	return nil
}

// finish adds this operation's warnings (a key accepted with accept_server_keys, one trusted with trust_unattested)
// and, when every check passed and one pinned or replaced a key, writes the pins to the resource's private state.
// The keys it checked are the ones the secrets were sealed to, so they are kept even if a later call failed.
func (t *sealTrust) finish(ctx context.Context, to privateSetter, diags *diag.Diagnostics) {
	if t == nil {
		return
	}
	for _, w := range t.warnings {
		diags.AddWarning(w[0], w[1])
	}
	if !t.passed || !t.dirty || to == nil {
		return
	}
	b, err := json.Marshal(t.pins)
	if err != nil {
		diags.AddError("Saving the pinned server keys failed", err.Error())
		return
	}
	diags.Append(to.SetKey(ctx, pinsKey, b)...)
}

// attestation verifies raw (as the API relayed it) against want, then its signing key against the key pinned for its
// server, pinning it on first use.
func (t *sealTrust) attestation(raw json.RawMessage, want attest.Want) error {
	a, err := attest.Parse(raw)
	if err != nil {
		return err
	}
	if err := attest.Verify(a, t.now()); err != nil {
		return err
	}
	if err := attest.Check(a, want); err != nil {
		return err
	}
	if err := t.load(); err != nil {
		return err
	}
	k := pinKey(t.c.API, t.c.Org, a.Agent)
	fp := attest.Fingerprint(a.AgentKey)
	pin, ok := t.pins.Pins[k]
	switch {
	case ok && pin.Key == a.AgentKey:
		return nil
	case ok:
		was := attest.Fingerprint(pin.Key)
		if !contains(t.c.AcceptServerKeys, fp) {
			return &keyChanged{agent: a.Agent, was: was, firstSeen: pin.FirstSeen, now: fp}
		}
		t.warnings = append(t.warnings, [2]string{"Accepted a changed server key", fmt.Sprintf("Server %s: accepted its new signing key %s (it was %s), listed in accept_server_keys, and pinned it.", a.Agent, fp, was)})
	default:
		tflog.Info(t.ctx, "pinned a server's signing key on first use: a later change of key is refused", map[string]any{"server": a.Agent, "fingerprint": fp})
	}
	t.pins.Pins[k] = agentPin{Key: a.AgentKey, FirstSeen: t.now().UTC().Format(time.RFC3339)}
	t.dirty = true
	return nil
}

type keyChanged struct{ agent, was, firstSeen, now string }

func (e *keyChanged) Error() string {
	return fmt.Sprintf("the signing key of server %s changed: pinned %s (first seen %s), now %s. If its keys were rotated or it was enrolled again, check the new fingerprint with whoever runs the server (`unrent servers show %s` on a computer whose CLI used it prints the key it pinned), then add it to the provider's configuration: accept_server_keys = [%q]",
		e.agent, e.was, e.firstSeen, e.now, e.agent, e.now)
}

// envKeys checks every environment key before anything is sealed to any of them.
func (t *sealTrust) envKeys(claims []envKeyClaim) error {
	if t == nil {
		return refuse("No server keys to check the environment keys against (a provider bug).")
	}
	t.passed = false
	for _, c := range claims {
		if len(c.Attestations) == 0 {
			if !t.c.TrustUnattested {
				return refuse("Environment %s: no server of it signed its key, the key the secrets would be sealed to (the agents of its servers predate signed environment keys, or Unrent's API left the signatures out). Update the agents of its servers, or set trust_unattested = true in the provider's configuration to trust Unrent's API for it.", c.Env)
			}
			t.warnings = append(t.warnings, [2]string{"Sealed to a key no server signed", fmt.Sprintf("No server of environment %s signed its key; trusting Unrent's API for it (trust_unattested).", c.Env)})
			continue
		}
		for _, raw := range c.Attestations {
			if err := t.attestation(raw, attest.Want{Purpose: attest.PurposeEnvKey, Org: t.c.Org, Env: c.Env, Recipient: c.Recipient}); err != nil {
				return refusal("Environment "+c.Env, err)
			}
		}
	}
	t.passed = true
	return nil
}

// refusal says what failed for who and what to check.
func refusal(who string, err error) error {
	var done *sealRefusal
	if errors.As(err, &done) {
		return err
	}
	var kc *keyChanged
	if errors.As(err, &kc) {
		return refuse("%s: %s.", who, err)
	}
	return refuse("%s: the server's signature over the key Unrent's API named does not hold (%s). A key the server did not sign, or signed for something else, is never sealed to: check with whoever runs the server that its agent is connected and up to date (it renews its signature each time it connects), and that the key is the one it holds.", who, err)
}

// recipients checks every server's own key before anything is sealed to any of them.
func (t *sealTrust) recipients(claims []recipientClaim) error {
	if t == nil {
		return refuse("No server keys to check the servers' keys against (a provider bug).")
	}
	t.passed = false
	for _, c := range claims {
		name := c.Agent
		if name == "" {
			name = "of the service"
		}
		if len(c.Attestation) == 0 || string(c.Attestation) == "null" {
			if !t.c.TrustUnattested {
				return refuse("Server %s: it did not sign its key, the key the secrets would be sealed to (its agent predates signed attestations, or Unrent's API left the signature out). Update the server's agent, or set trust_unattested = true in the provider's configuration to trust Unrent's API for it.", name)
			}
			t.warnings = append(t.warnings, [2]string{"Sealed to a key no server signed", fmt.Sprintf("Server %s did not sign its key; trusting Unrent's API for it (trust_unattested).", name)})
			continue
		}
		if err := t.attestation(c.Attestation, attest.Want{Purpose: attest.PurposeSecret, Org: t.c.Org, Agent: c.Agent, Recipient: c.Recipient}); err != nil {
			return refusal("Server "+name, err)
		}
	}
	t.passed = true
	return nil
}

// serverKeyCheckDoc ends the description of every resource that seals to servers' own keys (docs/agent-keys.md §8.1).
const serverKeyCheckDoc = " Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it."

// serverKeyAPI is one server as the views that name its own key for sealing list it (the storage targets, the
// environment key's servers, …): its public age recipient and its own signed attestation of exactly that recipient
// (recipient_attestation, purpose app.secret; null from an agent that predates it, or when Unrent's API kept none).
type serverKeyAPI struct {
	AgentID              string          `json:"agent_id"`
	Recipient            *string         `json:"recipient"`
	RecipientAttestation json.RawMessage `json:"recipient_attestation"`
}

func (s serverKeyAPI) recipient() string {
	if s.Recipient == nil {
		return ""
	}
	return *s.Recipient
}

func (s serverKeyAPI) claim() recipientClaim {
	return recipientClaim{Agent: s.AgentID, Recipient: s.recipient(), Attestation: s.RecipientAttestation}
}

// storageServers is the storage targets view's server list: every server of the organisation, with its own key.
func storageServers(ctx context.Context, c *client.Client) ([]serverKeyAPI, error) {
	var out struct {
		Servers []serverKeyAPI `json:"servers"`
	}
	if err := c.Get(ctx, client.OpListStorageTargets, nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Servers, nil
}

// serverRecipient is a server's public age key from the storage targets view, which lists every server's with its
// signed attestation: returned only once trust has checked that the server signed it with the key pinned for it.
func serverRecipient(ctx context.Context, c *client.Client, trust *sealTrust, agentID string) (string, error) {
	servers, err := storageServers(ctx, c)
	if err != nil {
		return "", err
	}
	for _, s := range servers {
		if s.AgentID == agentID && s.recipient() != "" {
			if err := trust.recipients([]recipientClaim{s.claim()}); err != nil {
				return "", err
			}
			return s.recipient(), nil
		}
	}
	return "", errorf("server %s has no public key yet (is it enrolled?): secrets cannot be sealed to it", agentID)
}
