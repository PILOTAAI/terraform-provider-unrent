package provider

import (
	"strings"
	"testing"

	"filippo.io/age"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// docs/agent-keys.md §8.1: serverRecipient (agent_trust.go) returns a server's key from the storage targets view only
// once trust has checked the server's signature over it.

// The views a resource reads the storage targets' servers from relay each one's signature; a server whose
// attestation is for another server is refused like any signature that does not hold.
func TestServerRecipientChecksTheStorageTargetsView(t *testing.T) {
	f := newFakeAPI(t)
	id, _ := age.GenerateX25519Identity()
	rc := id.Recipient().String()
	att := attested("agt_00000000000000000042", rc)
	f.handle("listStorageTargets", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"servers": []map[string]any{{"agent_id": "agt_00000000000000000042", "recipient": rc, "recipient_attestation": att}}, "targets": []any{}}
	})
	c := &client.Client{API: f.srv.URL, Org: fakeOrg, HTTP: f.srv.Client()}
	got, err := serverRecipient(t.Context(), c, newSealTrust(t.Context(), c, nil), "agt_00000000000000000042")
	if err != nil || got != rc {
		t.Fatalf("signed: got %q, %v", got, err)
	}
	att = attested("agt_00000000000000000043", rc)
	if _, err := serverRecipient(t.Context(), c, newSealTrust(t.Context(), c, nil), "agt_00000000000000000042"); err == nil || !strings.Contains(err.Error(), "another server") || !strings.Contains(err.Error(), "Nothing was sealed or sent") {
		t.Fatalf("another server's signature: %v", err)
	}
	att = nil
	if _, err := serverRecipient(t.Context(), c, newSealTrust(t.Context(), c, nil), "agt_00000000000000000042"); err == nil || !strings.Contains(err.Error(), "did not sign its key") {
		t.Fatalf("no signature: %v", err)
	}
	if _, err := serverRecipient(t.Context(), c, nil, "agt_00000000000000000042"); err == nil || !strings.Contains(err.Error(), "provider bug") {
		t.Fatalf("no trust: %v", err)
	}
}
