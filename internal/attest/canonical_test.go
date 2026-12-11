package attest

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

// The shared canonical JSON vectors (packages/schemas/vectors/canonical.json): this copy writes the bytes the control
// plane and the agent write, and each vector's signature verifies over them.
func TestCanonicalVectors(t *testing.T) {
	b, err := os.ReadFile("../../../packages/schemas/vectors/canonical.json")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("not in the Unrent monorepo (the published provider repository has no vectors)")
	}
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Seed    string `json:"seed_hex"`
		Vectors []struct {
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			Canonical string          `json:"canonical"`
			Sig       string          `json:"signature_b64url"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	seed, err := hex.DecodeString(v.Seed)
	if err != nil {
		t.Fatal(err)
	}
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if len(v.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	for _, x := range v.Vectors {
		dec := json.NewDecoder(bytes.NewReader(x.Input))
		dec.UseNumber()
		var in any
		if err := dec.Decode(&in); err != nil {
			t.Fatal(err)
		}
		got, err := canonical(in)
		if err != nil {
			t.Fatalf("%s: %v", x.Name, err)
		}
		if string(got) != x.Canonical {
			t.Errorf("%s:\n got %s\nwant %s", x.Name, got, x.Canonical)
		}
		sig, _ := base64.RawURLEncoding.DecodeString(x.Sig)
		if !ed25519.Verify(pub, got, sig) {
			t.Errorf("%s: the vector's signature does not verify over these bytes", x.Name)
		}
	}
}

// Only integers in JavaScript's safe range are canonical; a fraction, an exponent, negative zero or anything that is
// not JSON is refused rather than written in a form another implementation would write differently.
func TestCanonicalRefusesWhatItCannotWriteExactly(t *testing.T) {
	for _, v := range []any{json.Number("1.5"), json.Number("1e3"), json.Number("-0"), json.Number("9007199254740992"), int64(1 << 60), 1.5, struct{}{}, "\xff"} {
		if b, err := canonical(map[string]any{"x": v}); err == nil {
			t.Errorf("%#v written as %s", v, b)
		}
	}
}
