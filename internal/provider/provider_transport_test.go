package provider

import "testing"

func TestProviderAPIOriginFailsClosedBeforeCredentials(t *testing.T) {
	for _, raw := range []string{"http://api.example.com", "http://localhost:8787", "http://10.0.0.2", "https://user@example.com", "https://api.example.com/path"} {
		if err := secureAPIOrigin(raw, true); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
	for _, raw := range []string{"https://api.unrent.dev", "https://api.example.com:8443", "http://127.0.0.1:8787", "http://[::1]:8787"} {
		allow := raw[:5] == "http:"
		if err := secureAPIOrigin(raw, allow); err != nil {
			t.Errorf("%q: %v", raw, err)
		}
	}
	if err := secureAPIOrigin("http://127.0.0.1:8787", false); err == nil {
		t.Fatal("loopback HTTP was accepted without the explicit development switch")
	}
}
