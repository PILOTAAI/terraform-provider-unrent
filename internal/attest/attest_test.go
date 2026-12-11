package attest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	org   = "org_0123456789abcdef"
	agent = "agt_0123456789abcdef"
	rcpt  = "age1lggyhqrw2nlhcxprm67z43rta597azn8gknawjehu9d9dl0jq3yqqvfafg"
	other = "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"
)

var now = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// sign completes a with k's key and signature, as the agent's attest.Sign does.
func sign(t *testing.T, a Attestation, k ed25519.PrivateKey) Attestation {
	t.Helper()
	a.V, a.Sig = 1, ""
	a.AgentKey = base64.RawURLEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
	if a.Hosts == nil {
		a.Hosts = []string{}
	}
	st, err := Statement(a)
	if err != nil {
		t.Fatal(err)
	}
	a.Sig = base64.RawURLEncoding.EncodeToString(ed25519.Sign(k, st))
	return a
}

func key(t *testing.T, b byte) ed25519.PrivateKey {
	t.Helper()
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{b}, ed25519.SeedSize))
}

func envKey() Attestation {
	return Attestation{Purpose: PurposeEnvKey, Org: org, Agent: agent, Recipient: rcpt, Env: "production",
		IssuedAt: now.Format(time.RFC3339), ExpiresAt: now.Add(30 * 24 * time.Hour).Format(time.RFC3339)}
}

func relay(t *testing.T, a Attestation) []byte {
	t.Helper()
	b, err := json.Marshal(a.Map())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The shared vectors (packages/schemas/vectors/recipient-attestation.json), which the agent, the control plane, the
// console and the schema tests read too: every valid one parses, has the vector's statement and verifies at verify_at;
// every invalid one is signed with the same key yet refused, an unknown purpose and an unknown field included.
func TestRecipientAttestationVectors(t *testing.T) {
	b, err := os.ReadFile("../../../packages/schemas/vectors/recipient-attestation.json")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("not in the Unrent monorepo (the published provider repository has no vectors)")
	}
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Seed     string `json:"seed_hex"`
		AgentKey string `json:"agent_key"`
		VerifyAt string `json:"verify_at"`
		Valid    []struct {
			Name        string          `json:"name"`
			Attestation json.RawMessage `json:"attestation"`
			Statement   string          `json:"statement"`
		} `json:"valid"`
		Invalid []struct {
			Name        string          `json:"name"`
			Attestation json.RawMessage `json:"attestation"`
		} `json:"invalid"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	seed, err := hex.DecodeString(v.Seed)
	if err != nil {
		t.Fatal(err)
	}
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if base64.RawURLEncoding.EncodeToString(pub) != v.AgentKey {
		t.Fatalf("the seed's key is not the vectors' agent_key")
	}
	at, err := time.Parse(time.RFC3339, v.VerifyAt)
	if err != nil {
		t.Fatal(err)
	}
	purposes := map[string]bool{}
	for _, x := range v.Valid {
		a, err := Parse(x.Attestation)
		if err != nil {
			t.Fatalf("%s: %v", x.Name, err)
		}
		if err := Verify(a, at); err != nil {
			t.Fatalf("%s: %v", x.Name, err)
		}
		if st, _ := Statement(a); string(st) != x.Statement {
			t.Fatalf("%s: statement\n%s\nwant\n%s", x.Name, st, x.Statement)
		}
		purposes[a.Purpose] = true
		if a.Purpose == PurposeFleetHybrid {
			if err := Check(a, Want{Purpose: PurposeSecret, Org: a.Org, Agent: a.Agent, Recipient: a.Recipient}); err == nil {
				t.Fatal("a fleet recipient attestation cannot authorize a service secret")
			}
			a.Purpose = PurposeSecret
			if _, err := Parse(relay(t, sign(t, a, ed25519.NewKeyFromSeed(seed)))); err == nil {
				t.Fatal("a conventional service secret must refuse a hybrid recipient even with a valid signature")
			}
		}
	}
	if !purposes[PurposeEnvKey] || !purposes[PurposeSecret] || !purposes[PurposeImport] || !purposes[PurposeFleetHybrid] {
		t.Fatalf("purposes covered: %v", purposes)
	}
	if len(v.Invalid) == 0 {
		t.Fatal("no invalid vectors")
	}
	for _, x := range v.Invalid {
		// Signed with the vectors' key over exactly what it says: the refusal is the schema's, not the signature's.
		var m map[string]any
		dec := json.NewDecoder(bytes.NewReader(x.Attestation))
		dec.UseNumber()
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		sig, _ := base64.RawURLEncoding.DecodeString(m["sig"].(string))
		delete(m, "sig")
		c, err := canonical(m)
		if err != nil || !ed25519.Verify(pub, append([]byte(domain), c...), sig) {
			t.Fatalf("%s: the vector is not signed by its key (%v)", x.Name, err)
		}
		if a, err := Parse(x.Attestation); err == nil {
			t.Errorf("%s: parsed as %+v", x.Name, a)
		}
	}
}

// Signed by its key it verifies; any field changed after signing, a different key, an expired one or one dated ahead
// of this clock does not.
func TestVerifyChecksTheSignatureAndTheWindow(t *testing.T) {
	k := key(t, 7)
	a := sign(t, envKey(), k)
	back, err := Parse(relay(t, a))
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(back, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Attestation){
		"env":       func(x *Attestation) { x.Env = "staging" },
		"org":       func(x *Attestation) { x.Org = "org_fedcba9876543210" },
		"agent":     func(x *Attestation) { x.Agent = "agt_fedcba9876543210" },
		"recipient": func(x *Attestation) { x.Recipient = other },
		"purpose": func(x *Attestation) {
			x.Purpose, x.Env = PurposeSecret, ""
		},
		"expiry":  func(x *Attestation) { x.ExpiresAt = now.Add(90 * 24 * time.Hour).Format(time.RFC3339) },
		"key":     func(x *Attestation) { x.AgentKey = sign(t, envKey(), key(t, 8)).AgentKey },
		"sig":     func(x *Attestation) { x.Sig = sign(t, envKey(), key(t, 8)).Sig },
		"garbled": func(x *Attestation) { x.Sig = strings.Repeat("A", 86) },
	} {
		x := back
		change(&x)
		if Verify(x, now.Add(time.Hour)) == nil {
			t.Errorf("%s changed and it still verified", name)
		}
	}
	if err := Verify(back, now.Add(30*24*time.Hour)); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Errorf("at its expiry: %v", err)
	}
	if err := Verify(back, now.Add(-6*time.Minute)); err == nil || !strings.Contains(err.Error(), "future") {
		t.Errorf("dated ahead of this clock: %v", err)
	}
	if err := Verify(back, now.Add(-4*time.Minute)); err != nil {
		t.Errorf("within the clock skew: %v", err)
	}
}

// Parse refuses what the schema refuses, whoever signed it: a purpose it does not know, a field it does not know, a
// field the purpose does not have, a missing or malformed field, and anything that is not one JSON object.
func TestParseRefusesWhatTheSchemaRefuses(t *testing.T) {
	k := key(t, 7)
	good := relay(t, sign(t, envKey(), k))
	if _, err := Parse(good); err != nil {
		t.Fatal(err)
	}
	edit := func(f func(map[string]any)) []byte {
		var m map[string]any
		dec := json.NewDecoder(bytes.NewReader(good))
		dec.UseNumber()
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		f(m)
		b, _ := json.Marshal(m)
		return b
	}
	for name, raw := range map[string][]byte{
		"unknown purpose":  edit(func(m map[string]any) { m["purpose"] = "env.keys" }),
		"purpose missing":  edit(func(m map[string]any) { delete(m, "purpose") }),
		"unknown field":    edit(func(m map[string]any) { m["servers"] = []any{agent} }),
		"hosts missing":    edit(func(m map[string]any) { delete(m, "hosts") }),
		"hosts":            edit(func(m map[string]any) { m["hosts"] = []any{"attacker.example"} }),
		"upload id":        edit(func(m map[string]any) { m["upload_id"] = "iu_" + strings.Repeat("a", 32) }),
		"database":         edit(func(m map[string]any) { m["database"] = "shop" }),
		"env missing":      edit(func(m map[string]any) { delete(m, "env") }),
		"env empty":        edit(func(m map[string]any) { m["env"] = "" }),
		"env null":         edit(func(m map[string]any) { m["env"] = nil }),
		"version":          edit(func(m map[string]any) { m["v"] = json.Number("2") }),
		"version string":   edit(func(m map[string]any) { m["v"] = "1" }),
		"recipient":        edit(func(m map[string]any) { m["recipient"] = "age1notarecipient" }),
		"org":              edit(func(m map[string]any) { m["org"] = "acme" }),
		"agent":            edit(func(m map[string]any) { m["agent"] = "agt_X" }),
		"date":             edit(func(m map[string]any) { m["issued_at"] = "yesterday" }),
		"agent key":        edit(func(m map[string]any) { m["agent_key"] = "short" }),
		"sig":              edit(func(m map[string]any) { m["sig"] = 1 }),
		"app.secret + env": edit(func(m map[string]any) { m["purpose"] = PurposeSecret }),
		"array":            []byte(`[]`),
		"null":             []byte(`null`),
		"string":           []byte(`"x"`),
		"trailing":         append(append([]byte{}, good...), []byte(` {}`)...),
		"too large":        bytes.Repeat([]byte(" "), maxBytes+1),
	} {
		if a, err := Parse(raw); err == nil {
			t.Errorf("%s: parsed as %+v", name, a)
		}
	}
}

// Check names the first field that is not what the caller knows: purpose, organisation, server (when one is named),
// environment, recipient.
func TestCheckComparesWhatTheCallerKnows(t *testing.T) {
	a := sign(t, envKey(), key(t, 7))
	want := Want{Purpose: PurposeEnvKey, Org: org, Env: "production", Recipient: rcpt}
	if err := Check(a, want); err != nil {
		t.Fatal(err)
	}
	if err := Check(a, Want{Purpose: PurposeEnvKey, Org: org, Agent: agent, Env: "production", Recipient: rcpt}); err != nil {
		t.Fatal(err)
	}
	for name, w := range map[string]Want{
		"purpose":      {Purpose: PurposeSecret, Org: org, Env: "production", Recipient: rcpt},
		"organisation": {Purpose: PurposeEnvKey, Org: "org_fedcba9876543210", Env: "production", Recipient: rcpt},
		"server":       {Purpose: PurposeEnvKey, Org: org, Agent: "agt_fedcba9876543210", Env: "production", Recipient: rcpt},
		"environment":  {Purpose: PurposeEnvKey, Org: org, Env: "staging", Recipient: rcpt},
		"recipient":    {Purpose: PurposeEnvKey, Org: org, Env: "production", Recipient: other},
	} {
		if err := Check(a, w); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The fingerprint is SHA256:<base64 of the SHA-256 of the raw key>, as `unrent servers show` prints it.
func TestFingerprint(t *testing.T) {
	k := key(t, 7)
	pub := k.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)
	want := "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
	got := Fingerprint(base64.RawURLEncoding.EncodeToString(pub))
	if got != want || !IsFingerprint(got) {
		t.Fatalf("%s, want %s", got, want)
	}
	for _, s := range []string{"", "SHA256:", "sha256:" + got[7:], got + "=", "MD5:" + got[7:]} {
		if IsFingerprint(s) {
			t.Errorf("%q taken for a fingerprint", s)
		}
	}
}
