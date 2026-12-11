package provider

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/attest"
	"unrent.dev/terraform-provider-unrent/internal/client"
)

// docs/agent-keys.md §8.1: what the provider checks before it seals to a key Unrent's API names (agent_trust.go).

// fakeServer is a server's agent as the tests need it: its id and its Ed25519 signing key.
type fakeServer struct {
	id  string
	key ed25519.PrivateKey
}

var (
	// envsKeyServer holds every environment key of the variables fake and signs each (envsFakeVariables).
	envsKeyServer = newFakeServer("agt_fakekeys000000000001", 0x21)
	// svcServer is svcAgent's agent: it signs its own recipient in the service view (svcService).
	svcServer = newFakeServer(svcAgent, 0x31)
)

func newFakeServer(id string, seed byte) fakeServer {
	return fakeServer{id: id, key: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))}
}

// withKey is the same server with another signing key (a rotation, a new enrollment, or a forger).
func (s fakeServer) withKey(seed byte) fakeServer { return newFakeServer(s.id, seed) }

// serverOf is agent's own fake agent, its signing key derived from its id: every fake view that names the server's
// recipient for sealing relays its signature beside it (attested), as Unrent's API does (docs/agent-keys.md §8.1).
func serverOf(agent string) fakeServer {
	seed := sha256.Sum256([]byte("fake agent signing key\n" + agent))
	return fakeServer{id: agent, key: ed25519.NewKeyFromSeed(seed[:])}
}

// attested is agent's own app.secret attestation of recipient, as a view relays it in recipient_attestation.
func attested(agent, recipient string) map[string]any { return serverOf(agent).secret(recipient) }

func (s fakeServer) agentKey() string {
	return base64.RawURLEncoding.EncodeToString(s.key.Public().(ed25519.PublicKey))
}

func (s fakeServer) fingerprint() string { return attest.Fingerprint(s.agentKey()) }

// sign completes a as this server's agent does (agent/internal/attest Sign) and returns it as the API relays it;
// without a window it is valid from a minute ago for 30 days.
func (s fakeServer) sign(a attest.Attestation) map[string]any {
	a.V, a.AgentKey, a.Sig = 1, s.agentKey(), ""
	if a.Agent == "" {
		a.Agent = s.id
	}
	if a.Org == "" {
		a.Org = fakeOrg
	}
	if a.Hosts == nil {
		a.Hosts = []string{}
	}
	now := time.Now().UTC()
	if a.IssuedAt == "" {
		a.IssuedAt = now.Add(-time.Minute).Format(time.RFC3339)
	}
	if a.ExpiresAt == "" {
		a.ExpiresAt = now.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	}
	st, err := attest.Statement(a)
	if err != nil {
		panic(err)
	}
	a.Sig = base64.RawURLEncoding.EncodeToString(ed25519.Sign(s.key, st))
	return a.Map()
}

// envKey is this server's env.key attestation of environment env's key recipient.
func (s fakeServer) envKey(env, recipient string) map[string]any {
	return s.sign(attest.Attestation{Purpose: attest.PurposeEnvKey, Env: env, Recipient: recipient})
}

// secret is this server's app.secret attestation of its own recipient.
func (s fakeServer) secret(recipient string) map[string]any {
	return s.sign(attest.Attestation{Purpose: attest.PurposeSecret, Recipient: recipient})
}

func raw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// memPrivate is a resource's private state in memory.
type memPrivate map[string][]byte

func (m memPrivate) GetKey(_ context.Context, k string) ([]byte, diag.Diagnostics) { return m[k], nil }
func (m memPrivate) SetKey(_ context.Context, k string, v []byte) diag.Diagnostics {
	m[k] = v
	return nil
}

const (
	trustRcpt   = "age1lggyhqrw2nlhcxprm67z43rta597azn8gknawjehu9d9dl0jq3yqqvfafg"
	trustOther  = "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"
	trustAgentA = "agt_trustaaaaaaaaaaaaa1"
	trustAgentB = "agt_trustbbbbbbbbbbbbb2"
)

func trustClient() *client.Client {
	return &client.Client{API: "https://api.unrent.test", Org: fakeOrg}
}

// run checks claims for one operation as a resource does (prior: its private state, nil when it is being created)
// and writes back what it would write; it returns the refusal and the warnings.
func run(t *testing.T, c *client.Client, prior memPrivate, check func(*sealTrust) error) ([]string, error) {
	t.Helper()
	var p privateState
	if prior != nil {
		p = prior
	}
	tr := newSealTrust(context.Background(), c, p)
	err := check(tr)
	var d diag.Diagnostics
	to := prior
	if to == nil {
		to = memPrivate{}
	}
	tr.finish(context.Background(), to, &d)
	var warnings []string
	for _, x := range d {
		if x.Severity() == diag.SeverityWarning {
			warnings = append(warnings, x.Detail())
		} else {
			t.Fatalf("finish: %s: %s", x.Summary(), x.Detail())
		}
	}
	return warnings, err
}

func pinnedKey(t *testing.T, p memPrivate, c *client.Client, agent string) string {
	t.Helper()
	if p[pinsKey] == nil {
		return ""
	}
	var pins agentPins
	if err := json.Unmarshal(p[pinsKey], &pins); err != nil {
		t.Fatal(err)
	}
	return pins.Pins[pinKey(c.API, c.Org, agent)].Key
}

// An environment key: pinned on first use, the same key passes silently, a changed key is refused with both
// fingerprints until accept_server_keys lists the new one, and the pins change only when every check passed.
func TestSealTrustPinsEnvironmentKeysOnFirstUse(t *testing.T) {
	c := trustClient()
	a := newFakeServer(trustAgentA, 1)
	envKeys := func(atts ...map[string]any) func(*sealTrust) error {
		var l []json.RawMessage
		for _, x := range atts {
			l = append(l, raw(t, x))
		}
		return func(tr *sealTrust) error {
			return tr.envKeys([]envKeyClaim{{Env: "production", Recipient: trustRcpt, Attestations: l}})
		}
	}
	p := memPrivate{}
	if w, err := run(t, c, p, envKeys(a.envKey("production", trustRcpt))); err != nil || len(w) != 0 {
		t.Fatalf("first use: %v %v", err, w)
	}
	if pinnedKey(t, p, c, a.id) != a.agentKey() {
		t.Fatalf("first use did not pin %s: %s", a.id, p[pinsKey])
	}
	before := string(p[pinsKey])
	if _, err := run(t, c, p, envKeys(a.envKey("production", trustRcpt))); err != nil || string(p[pinsKey]) != before {
		t.Fatalf("the pinned key again: %v, pins %s", err, p[pinsKey])
	}
	rotated := a.withKey(2)
	_, err := run(t, c, p, envKeys(rotated.envKey("production", trustRcpt)))
	if err == nil || !strings.Contains(err.Error(), "signing key of server "+a.id+" changed") || !strings.Contains(err.Error(), a.fingerprint()) ||
		!strings.Contains(err.Error(), rotated.fingerprint()) || !strings.Contains(err.Error(), "accept_server_keys") {
		t.Fatalf("a changed key: %v", err)
	}
	if pinnedKey(t, p, c, a.id) != a.agentKey() {
		t.Fatal("a refused key replaced the pin")
	}
	c.AcceptServerKeys = []string{newFakeServer(trustAgentB, 9).fingerprint()} // another key's fingerprint accepts nothing
	if _, err := run(t, c, p, envKeys(rotated.envKey("production", trustRcpt))); err == nil {
		t.Fatal("a changed key passed with another key's fingerprint")
	}
	c.AcceptServerKeys = append(c.AcceptServerKeys, rotated.fingerprint())
	w, err := run(t, c, p, envKeys(rotated.envKey("production", trustRcpt)))
	if err != nil || len(w) != 1 || !strings.Contains(w[0], rotated.fingerprint()) {
		t.Fatalf("an accepted key: %v %v", err, w)
	}
	if pinnedKey(t, p, c, a.id) != rotated.agentKey() {
		t.Fatal("the accepted key is not pinned")
	}
	// Pinned per (API, organisation, server): the same server under another API starts from first use.
	other := trustClient()
	other.API = "https://api.other.test"
	if _, err := run(t, other, p, envKeys(a.envKey("production", trustRcpt))); err != nil {
		t.Fatalf("another API: %v", err)
	}
	if pinnedKey(t, p, c, a.id) != rotated.agentKey() || pinnedKey(t, p, other, a.id) != a.agentKey() {
		t.Fatalf("pins: %s", p[pinsKey])
	}
	// Two servers: both pinned in one operation; a later check that fails keeps neither of a new operation's pins.
	b := newFakeServer(trustAgentB, 3)
	q := memPrivate{}
	_, err = run(t, c, q, func(tr *sealTrust) error {
		return tr.envKeys([]envKeyClaim{
			{Env: "production", Recipient: trustRcpt, Attestations: []json.RawMessage{raw(t, a.envKey("production", trustRcpt))}},
			{Env: "staging", Recipient: trustOther, Attestations: nil},
		})
	})
	if err == nil || q[pinsKey] != nil {
		t.Fatalf("a refused operation: %v, pins %s", err, q[pinsKey])
	}
	if _, err := run(t, c, q, envKeys(a.envKey("production", trustRcpt), b.envKey("production", trustRcpt))); err != nil ||
		pinnedKey(t, q, c, a.id) != a.agentKey() || pinnedKey(t, q, c, b.id) != b.agentKey() {
		t.Fatalf("two servers: %v, pins %s", err, q[pinsKey])
	}
}

// An environment key needs at least one valid attestation, and every one relayed must be valid: for exactly this
// organisation, environment and key, of a purpose the provider knows, signed by the key it names, unexpired.
func TestSealTrustRefusesWhatNoServerVouchedFor(t *testing.T) {
	a := newFakeServer(trustAgentA, 1)
	good := a.envKey("production", trustRcpt)
	forged := a.envKey("production", trustRcpt)
	forged["sig"] = a.envKey("staging", trustRcpt)["sig"]
	unknown := a.envKey("production", trustRcpt)
	unknown["purpose"] = "env.keys"
	extra := a.envKey("production", trustRcpt)
	extra["servers"] = []any{a.id}
	now := time.Now().UTC()
	for name, tc := range map[string]struct {
		atts []map[string]any
		want string
	}{
		"none":                 {nil, "no server of it signed its key"},
		"another environment":  {[]map[string]any{a.envKey("staging", trustRcpt)}, "another environment"},
		"another key":          {[]map[string]any{a.envKey("production", trustOther)}, "another recipient"},
		"another org":          {[]map[string]any{a.sign(attest.Attestation{Purpose: attest.PurposeEnvKey, Org: "org_someoneelse00000", Env: "production", Recipient: trustRcpt})}, "another organisation"},
		"a server's own key":   {[]map[string]any{a.secret(trustRcpt)}, "another purpose"},
		"an unknown purpose":   {[]map[string]any{unknown}, "unknown purpose"},
		"an unknown field":     {[]map[string]any{extra}, "unknown field"},
		"forged":               {[]map[string]any{forged}, "does not verify"},
		"one good, one forged": {[]map[string]any{good, forged}, "does not verify"},
		"expired": {[]map[string]any{a.sign(attest.Attestation{Purpose: attest.PurposeEnvKey, Env: "production", Recipient: trustRcpt,
			IssuedAt: now.Add(-31 * 24 * time.Hour).Format(time.RFC3339), ExpiresAt: now.Add(-time.Hour).Format(time.RFC3339)})}, "expired"},
		"dated ahead": {[]map[string]any{a.sign(attest.Attestation{Purpose: attest.PurposeEnvKey, Env: "production", Recipient: trustRcpt,
			IssuedAt: now.Add(time.Hour).Format(time.RFC3339), ExpiresAt: now.Add(48 * time.Hour).Format(time.RFC3339)})}, "future"},
	} {
		t.Run(name, func(t *testing.T) {
			var l []json.RawMessage
			for _, x := range tc.atts {
				l = append(l, raw(t, x))
			}
			p := memPrivate{}
			_, err := run(t, trustClient(), p, func(tr *sealTrust) error {
				return tr.envKeys([]envKeyClaim{{Env: "production", Recipient: trustRcpt, Attestations: l}})
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "Nothing was sealed or sent") {
				t.Fatalf("got %v, want a refusal naming %q", err, tc.want)
			}
			if p[pinsKey] != nil {
				t.Fatalf("a refusal pinned a key: %s", p[pinsKey])
			}
		})
	}
	// trust_unattested lets an environment none of whose servers signed through, with a warning; never a bad signature.
	c := trustClient()
	c.TrustUnattested = true
	w, err := run(t, c, memPrivate{}, func(tr *sealTrust) error {
		return tr.envKeys([]envKeyClaim{{Env: "production", Recipient: trustRcpt}})
	})
	if err != nil || len(w) != 1 || !strings.Contains(w[0], "trust_unattested") {
		t.Fatalf("trust_unattested: %v %v", err, w)
	}
	if _, err := run(t, c, memPrivate{}, func(tr *sealTrust) error {
		return tr.envKeys([]envKeyClaim{{Env: "production", Recipient: trustRcpt, Attestations: []json.RawMessage{raw(t, forged)}}})
	}); err == nil {
		t.Fatal("trust_unattested let a forged attestation through")
	}
	// Damaged pins are refused, not silently replaced.
	if _, err := run(t, trustClient(), memPrivate{pinsKey: []byte(`{"v":2}`)}, func(tr *sealTrust) error {
		return tr.envKeys([]envKeyClaim{{Env: "production", Recipient: trustRcpt, Attestations: []json.RawMessage{raw(t, good)}}})
	}); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("damaged pins: %v", err)
	}
}

// A server's own key (app.secret): that server's attestation of exactly that recipient; another server's, or one for
// another key, is refused, and so is none unless trust_unattested.
func TestSealTrustChecksAServersOwnKey(t *testing.T) {
	a, b := newFakeServer(trustAgentA, 1), newFakeServer(trustAgentB, 2)
	check := func(c *client.Client, att any) error {
		_, err := run(t, c, memPrivate{}, func(tr *sealTrust) error {
			var r json.RawMessage
			if att != nil {
				r = raw(t, att)
			}
			return tr.recipients([]recipientClaim{{Agent: a.id, Recipient: trustRcpt, Attestation: r}})
		})
		return err
	}
	c := trustClient()
	if err := check(c, a.secret(trustRcpt)); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		att  any
		want string
	}{
		"none":             {nil, "did not sign its key"},
		"null":             {json.RawMessage("null"), "did not sign its key"},
		"another server":   {b.secret(trustRcpt), "another server"},
		"another key":      {a.secret(trustOther), "another recipient"},
		"an environment's": {a.envKey("production", trustRcpt), "another purpose"},
	} {
		if err := check(c, tc.att); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	c.TrustUnattested = true
	if err := check(c, nil); err != nil {
		t.Fatalf("trust_unattested: %v", err)
	}
	if err := check(c, b.secret(trustRcpt)); err == nil {
		t.Fatal("trust_unattested let another server's attestation through")
	}
}

// A refusal comes back as a diagnostic that says what to check, and neither it nor any request carries a secret's
// value: the keys are checked before anything is sealed or sent.
func TestARefusalSendsNothingAndNamesNoValue(t *testing.T) {
	f := newFakeAPI(t)
	const canary = "canary-refused-4d1e"
	envsFakeVariables(f, nil, nil)
	f.handle("listEnvironmentVariables", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"env": r.P["env"], "tier": "production", "recipient": trustRcpt, "key_attestations": []any{}, "vars": []any{}}
	})
	bodies := envsRecordBodies(f)
	c := &client.Client{API: f.srv.URL, Org: fakeOrg, Token: "t", HTTP: http.DefaultClient, ApprovalTimeout: time.Minute, Poll: time.Millisecond}
	r := &variablesResource{base{c: c}}
	m := &variablesModel{}
	m.Scope = types.StringValue("environment")
	m.Environment = types.StringValue("production")
	err := r.change(context.Background(), m, map[string]string{"PLAIN": "x"}, nil, map[string]string{"DB_PASSWORD": canary}, nil, newSealTrust(context.Background(), c, nil))
	if err == nil {
		t.Fatal("sealed to a key no server signed")
	}
	var d diag.Diagnostics
	fail(&d, "Setting the variables failed", err)
	if len(d) != 1 || !strings.Contains(d[0].Summary(), "not verified") || !strings.Contains(d[0].Detail(), "trust_unattested") {
		t.Fatalf("diagnostic: %v", d)
	}
	for _, x := range d {
		if strings.Contains(x.Summary()+x.Detail(), canary) {
			t.Fatalf("the diagnostic names the value: %s", x.Detail())
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(bodies.all) != 0 {
		t.Fatalf("sent before the key was checked: %v", bodies.all)
	}
	for _, call := range f.calls {
		if call != "listEnvironmentVariables" {
			t.Fatalf("called %s before the key was checked", call)
		}
	}
}

// The attestations the provider reads are where the API puts them (apps/control/openapi/v1.json): the service view's
// recipient_attestation beside agent_id and recipient, and key_attestations in both variables views.
func TestTheAPIRelaysTheAttestationsTheProviderChecks(t *testing.T) {
	b, err := os.ReadFile("../../../apps/control/openapi/v1.json")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("not in the Unrent monorepo (the published provider repository has no OpenAPI document)")
	}
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Responses   map[string]struct {
				Content map[string]struct {
					Schema struct {
						Description string `json:"description"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"responses"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"agent_id", "recipient", "recipient_attestation"} { // serviceRecipientAPI
		if _, ok := doc.Components.Schemas["Service"].Properties[f]; !ok {
			t.Errorf("the API's Service has no %s, which the provider reads before sealing a service's secret", f)
		}
	}
	found := map[string]bool{}
	for _, ops := range doc.Paths {
		for _, op := range ops {
			if op.OperationID != "listEnvironmentVariables" && op.OperationID != "listProjectVariables" {
				continue
			}
			found[op.OperationID] = true
			if d := op.Responses["200"].Content["application/json"].Schema.Description; !strings.Contains(d, "key_attestations") {
				t.Errorf("%s does not say it relays key_attestations: %s", op.OperationID, d)
			}
		}
	}
	if len(found) != 2 {
		t.Errorf("variables views found: %v", found)
	}
}
