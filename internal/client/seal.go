package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"

	"filippo.io/age"
	"filippo.io/age/armor"
)

var recipientRe = regexp.MustCompile(`^age1[a-z0-9]{58}$`)

// Seal encrypts a secret value to a server's public age recipient (ASCII-armored), as `unrent env set --secret`
// and the console do: only that server can open it; the control plane stores and forwards ciphertext.
func Seal(recipient, value string) (string, error) {
	if !recipientRe.MatchString(recipient) {
		return "", fmt.Errorf("the server's public key %q is not an age X25519 recipient", recipient)
	}
	r, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return "", fmt.Errorf("server key: %w", err)
	}
	var buf bytes.Buffer
	aw := armor.NewWriter(&buf)
	w, err := age.Encrypt(aw, r)
	if err != nil {
		return "", err
	}
	if _, err := io.WriteString(w, value); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	if err := aw.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// Binding is what a value sealed to a server's or an environment's key is for (security NV-28, F-09): the agent opens
// it only for this organisation, environment ("" for a server- or org-wide purpose), kind and, for fixed names, name,
// and a credential only for its host. The kinds are packages/schemas/secrets/sealed-purposes.json in the Unrent
// repository (the agent's secrets.Bind).
type Binding struct {
	Org  string
	Env  string
	Kind string
	Name string
	Host string
	User string
}

type envelope struct {
	Format string `json:"unrent"`
	Org    string `json:"org"`
	Env    string `json:"env"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Host   string `json:"host,omitempty"`
	User   string `json:"user,omitempty"`
	Value  string `json:"value"`
}

// SealBound seals value for b to a server's public age recipient, as the console does.
func SealBound(recipient string, b Binding, value string) (string, error) {
	if b.Org == "" || b.Kind == "" || b.Name == "" {
		return "", fmt.Errorf("a sealed value names its organisation, kind and name")
	}
	e := envelope{Format: "unrent.seal/v1", Org: b.Org, Env: b.Env, Kind: b.Kind, Name: b.Name, Host: b.Host, Value: value}
	if b.Host != "" {
		e.User = b.User
	}
	plain, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	return Seal(recipient, string(plain))
}
