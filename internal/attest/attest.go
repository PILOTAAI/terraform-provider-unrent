// Package attest verifies a server's recipient attestation (packages/schemas/agent/recipient-attestation.schema.json in
// the Unrent repository, docs/agent-keys.md §8): a server's agent vouching, with its own Ed25519 signing key, for the age
// recipient a client may seal to (its own key for app.secret, an environment's key it holds for env.key, an upload's
// one-time key for db.import.upload). The control plane relays it and cannot change it; the provider checks it, and
// the key that signed it against the key it pinned for that server (internal/provider agent_trust.go), before it seals
// a secret to the recipient.
//
// The agent's own package (agent/internal/attest) is internal to another module, so this is a copy of its checks with
// no dependency beyond the standard library: the schema's rules written out, then the signature over
// "unrent.attestation.v1\n" followed by the canonical JSON of the attestation without sig, then the validity window.
// The shared vectors packages/schemas/vectors/recipient-attestation.json are the contract (attest_test.go).
package attest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// The purposes (the schema's enum). Any other is refused.
const (
	PurposeImport      = "db.import.upload"
	PurposeSecret      = "app.secret"
	PurposeEnvKey      = "env.key"
	PurposeFleetHybrid = "fleet.hybrid"
	domain             = "unrent.attestation.v1\n"
	// maxBytes bounds what is read of one relayed attestation, including the longer hybrid recipient.
	maxBytes = 8 << 10
	// skew is how far ahead of this computer's clock an attestation may be dated.
	skew = 5 * time.Minute
)

// Attestation is the signed object (the schema's fields; optional ones empty when absent).
type Attestation struct {
	V         int
	Purpose   string
	Org       string
	Agent     string
	Recipient string
	Hosts     []string
	UploadID  string
	Env       string
	Database  string
	IssuedAt  string
	ExpiresAt string
	AgentKey  string
	Sig       string
}

var (
	orgRe       = regexp.MustCompile(`^org_[a-z0-9]{16,32}$`)
	agentRe     = regexp.MustCompile(`^agt_[a-z0-9]{16,32}$`)
	classicalRe = regexp.MustCompile(`^age1[02-9ac-hj-np-z]{58}$`)
	hybridRe    = regexp.MustCompile(`^age1pq1[02-9ac-hj-np-z]{976}[02-9ac-hj-np-z]{976}$`)
	hostRe      = regexp.MustCompile(`^[a-z0-9.:\[\]-]{1,261}$`)
	uploadRe    = regexp.MustCompile(`^iu_[0-9a-f]{32}$`)
	envRe       = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	databaseRe  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	dateRe      = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$`)
	agentKeyRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	sigRe       = regexp.MustCompile(`^[A-Za-z0-9_-]{86}$`)
	fingerRe    = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
)

var known = map[string]bool{"v": true, "purpose": true, "org": true, "agent": true, "recipient": true, "hosts": true, "upload_id": true,
	"env": true, "database": true, "issued_at": true, "expires_at": true, "agent_key": true, "sig": true}

var required = []string{"v", "purpose", "org", "agent", "recipient", "hosts", "issued_at", "expires_at", "agent_key", "sig"}

// Map is the attestation as a JSON object (what is signed, with sig).
func (a Attestation) Map() map[string]any {
	hosts := make([]any, 0, len(a.Hosts))
	for _, h := range a.Hosts {
		hosts = append(hosts, h)
	}
	m := map[string]any{"v": int64(a.V), "purpose": a.Purpose, "org": a.Org, "agent": a.Agent, "recipient": a.Recipient, "hosts": hosts,
		"issued_at": a.IssuedAt, "expires_at": a.ExpiresAt, "agent_key": a.AgentKey}
	for k, v := range map[string]string{"upload_id": a.UploadID, "env": a.Env, "database": a.Database, "sig": a.Sig} {
		if v != "" {
			m[k] = v
		}
	}
	return m
}

// Statement is what the signature covers: the domain line, then the canonical JSON of the attestation without sig.
func Statement(a Attestation) ([]byte, error) {
	m := a.Map()
	delete(m, "sig")
	b, err := canonical(m)
	if err != nil {
		return nil, err
	}
	return append([]byte(domain), b...), nil
}

// Parse reads one attestation as the API relayed it (a JSON object), refusing anything the schema refuses: a field it
// does not know, a purpose it does not know, a missing field, a malformed value, or a field the purpose does not have.
func Parse(raw []byte) (Attestation, error) {
	if len(raw) > maxBytes {
		return Attestation{}, errors.New("attest: not a recipient attestation (too large)")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return Attestation{}, errors.New("attest: not a recipient attestation (not a JSON object)")
	}
	if _, err := dec.Token(); err != io.EOF {
		return Attestation{}, errors.New("attest: not a recipient attestation (trailing data)")
	}
	return fromMap(m)
}

func fromMap(m map[string]any) (Attestation, error) {
	bad := func(why string) (Attestation, error) {
		return Attestation{}, fmt.Errorf("attest: not a recipient attestation (%s)", why)
	}
	for k := range m {
		if !known[k] {
			return bad("unknown field " + fmt.Sprintf("%q", k))
		}
	}
	for _, k := range required {
		if _, ok := m[k]; !ok {
			return bad("no " + k)
		}
	}
	if n, ok := m["v"].(json.Number); !ok || n.String() != "1" {
		return bad("v is not 1")
	}
	str := func(k string, re *regexp.Regexp) (string, bool) {
		v, present := m[k]
		if !present {
			return "", true
		}
		s, ok := v.(string)
		return s, ok && re.MatchString(s)
	}
	a := Attestation{V: 1}
	for _, f := range []struct {
		key string
		re  *regexp.Regexp
		to  *string
	}{
		{"org", orgRe, &a.Org}, {"agent", agentRe, &a.Agent}, {"upload_id", uploadRe, &a.UploadID},
		{"env", envRe, &a.Env}, {"database", databaseRe, &a.Database}, {"issued_at", dateRe, &a.IssuedAt}, {"expires_at", dateRe, &a.ExpiresAt},
		{"agent_key", agentKeyRe, &a.AgentKey}, {"sig", sigRe, &a.Sig},
	} {
		s, ok := str(f.key, f.re)
		if !ok {
			return bad("malformed " + f.key)
		}
		*f.to = s
	}
	purpose, _ := m["purpose"].(string)
	switch purpose {
	case PurposeImport, PurposeSecret, PurposeEnvKey, PurposeFleetHybrid:
		a.Purpose = purpose
	default:
		return bad("unknown purpose")
	}
	recipient, _ := m["recipient"].(string)
	classical, hybrid := classicalRe.MatchString(recipient), hybridRe.MatchString(recipient)
	if (purpose == PurposeFleetHybrid && !hybrid) || (purpose == PurposeEnvKey && !classical && !hybrid) ||
		((purpose == PurposeImport || purpose == PurposeSecret) && !classical) {
		return bad("malformed recipient for " + purpose)
	}
	a.Recipient = recipient
	hosts, ok := m["hosts"].([]any)
	if !ok || len(hosts) > 8 {
		return bad("malformed hosts")
	}
	seen := map[string]bool{}
	a.Hosts = []string{}
	for _, h := range hosts {
		s, ok := h.(string)
		if !ok || !hostRe.MatchString(s) || seen[s] {
			return bad("malformed hosts")
		}
		seen[s] = true
		a.Hosts = append(a.Hosts, s)
	}
	return a, check(a)
}

// check is the schema's rules for each purpose, on a well-formed attestation.
func check(a Attestation) error {
	bad := func(why string) error { return fmt.Errorf("attest: not a recipient attestation (%s)", why) }
	hybrid := strings.HasPrefix(a.Recipient, "age1pq1")
	if hybrid && (a.Purpose == PurposeImport || a.Purpose == PurposeSecret) {
		return bad(a.Purpose + " requires an age X25519 recipient")
	}
	switch a.Purpose {
	case PurposeImport:
		if a.UploadID == "" || a.Env == "" || a.Database == "" || len(a.Hosts) == 0 {
			return bad("an upload names its id, environment, database and hosts")
		}
	case PurposeSecret, PurposeEnvKey, PurposeFleetHybrid:
		if len(a.Hosts) != 0 || a.UploadID != "" || a.Database != "" {
			return bad(a.Purpose + " has no hosts, upload or database")
		}
		if a.Purpose == PurposeEnvKey && a.Env == "" {
			return bad("env.key names its environment")
		}
		if a.Purpose != PurposeEnvKey && a.Env != "" {
			return bad(a.Purpose + " names no environment")
		}
	default:
		return bad("unknown purpose")
	}
	return nil
}

// Verify checks a's shape, its signature by a.AgentKey and its validity window at now. Whether a.AgentKey is the
// server's key is the caller's to check (the provider's pin); what a.Purpose, a.Org and the rest must be, too (Check).
func Verify(a Attestation, now time.Time) error {
	if _, err := fromMap(jsonish(a.Map())); err != nil {
		return err
	}
	pub, err := base64.RawURLEncoding.DecodeString(a.AgentKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("attest: the agent key is not an Ed25519 key")
	}
	sig, err := base64.RawURLEncoding.DecodeString(a.Sig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("attest: malformed signature")
	}
	st, err := Statement(a)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, st, sig) {
		return errors.New("attest: the signature does not verify with the agent's key")
	}
	issued, err1 := time.Parse(time.RFC3339, a.IssuedAt)
	expires, err2 := time.Parse(time.RFC3339, a.ExpiresAt)
	if err1 != nil || err2 != nil || !expires.After(issued) {
		return errors.New("attest: malformed validity window")
	}
	if now.Before(issued.Add(-skew)) {
		return errors.New("attest: issued in the future (check this computer's clock)")
	}
	if !now.Before(expires) {
		return errors.New("attest: expired")
	}
	return nil
}

// jsonish is m as a JSON decoder with UseNumber gives it (v a json.Number), for fromMap.
func jsonish(m map[string]any) map[string]any {
	if v, ok := m["v"].(int64); ok {
		m["v"] = json.Number(fmt.Sprint(v))
	}
	return m
}

// Want is what an attestation must say beyond its signature: the fields the caller knows itself. Agent "" accepts any
// server (an environment key: whichever server holds it); every other field must be equal, empty included.
type Want struct {
	Purpose, Org, Agent, Recipient, Env, UploadID, Database string
}

// Check compares a (verified) with w, naming the first field that differs.
func Check(a Attestation, w Want) error {
	mismatch := func(what string) error { return fmt.Errorf("the server's attestation is for another %s", what) }
	switch {
	case a.Purpose != w.Purpose:
		return mismatch("purpose")
	case a.Org != w.Org:
		return mismatch("organisation")
	case w.Agent != "" && a.Agent != w.Agent:
		return mismatch("server")
	case a.Env != w.Env:
		return mismatch("environment")
	case a.Recipient != w.Recipient:
		return mismatch("recipient (the key Unrent's API named is not the one the server signed)")
	case a.UploadID != w.UploadID || a.Database != w.Database:
		return mismatch("upload")
	}
	return nil
}

// Fingerprint is how a person compares an agent key: SHA256:<base64> of the raw key, as `unrent servers show` and
// ssh-keygen -l print keys.
func Fingerprint(agentKey string) string {
	raw, err := base64.RawURLEncoding.DecodeString(agentKey)
	if err != nil {
		return "invalid"
	}
	sum := sha256.Sum256(raw)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// IsFingerprint reports whether s is a fingerprint as Fingerprint writes it.
func IsFingerprint(s string) bool { return fingerRe.MatchString(s) }
