package client

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
)

func sealKeyedOpen(t *testing.T, id age.Identity, sealed string) string {
	t.Helper()
	r, err := age.Decrypt(armor.NewReader(strings.NewReader(sealed)), id)
	if err != nil {
		t.Fatalf("age cannot open it: %v\n%s", err, sealed)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// P22 F: provider::unrent::seal is standard age (age.Decrypt opens it), the same for the same key, recipient and
// value (Terraform's function-result check), and different for any other key: a ciphertext says nothing about the
// value to someone without the key.
func TestSealKeyed(t *testing.T) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	other, _ := age.GenerateX25519Identity()
	rcp := id.Recipient().String()
	key := bytes.Repeat([]byte("k"), 32)
	key2 := bytes.Repeat([]byte("j"), 32)
	for _, v := range []string{"", "hunter2", strings.Repeat("x", 65535), "ünïcode\nlines"} {
		a, err := SealKeyed(rcp, v, key)
		if err != nil {
			t.Fatal(err)
		}
		if got := sealKeyedOpen(t, id, a); got != v {
			t.Fatalf("opened %q, sealed %q", got, v)
		}
		b, _ := SealKeyed(rcp, v, key)
		if a != b {
			t.Fatal("not deterministic under one key")
		}
		c, _ := SealKeyed(rcp, v, key2)
		if c == a {
			t.Fatal("another key gave the same ciphertext")
		}
		if v != "" && strings.Contains(a, v) {
			t.Fatal("plaintext in the ciphertext")
		}
		if _, err := age.Decrypt(armor.NewReader(strings.NewReader(a)), other); err == nil {
			t.Fatal("another identity opened it")
		}
		d, _ := SealKeyed(other.Recipient().String(), v, key)
		if d == a {
			t.Fatal("another recipient gave the same ciphertext")
		}
	}
	x, _ := SealKeyed(rcp, "a", key)
	y, _ := SealKeyed(rcp, "b", key)
	if x[:120] == y[:120] {
		t.Fatal("two values share a header: the ephemeral key must depend on the value")
	}
	for _, bad := range []struct {
		rcp, v string
		key    []byte
		want   string
	}{
		{rcp, "v", key[:31], "at least 32 bytes"},
		{"age1nope", "v", key, "not an age X25519 recipient"},
		{"AGE-SECRET-KEY-1" + strings.Repeat("Q", 58), "v", key, "not an age X25519 recipient"},
		{rcp, strings.Repeat("x", 65536), key, "at most 65535"},
	} {
		if _, err := SealKeyed(bad.rcp, bad.v, bad.key); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("SealKeyed(%q, %d bytes, %d-byte key): %v, want %q", bad.rcp, len(bad.v), len(bad.key), err, bad.want)
		}
	}
}
