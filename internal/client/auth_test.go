package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSecureEndpoint(t *testing.T) {
	for _, good := range []string{"https://api.unrent.dev", "https://auth.example.test:8443/oauth/token?x=1"} {
		if _, err := secureEndpoint(good); err != nil {
			t.Errorf("secureEndpoint(%q): %v", good, err)
		}
	}
	for _, bad := range []string{
		"http://api.unrent.dev", "https://user:secret@api.unrent.dev", "https://api.unrent.dev/#fragment", "//api.unrent.dev", "https:///missing-host",
	} {
		if _, err := secureEndpoint(bad); err == nil {
			t.Errorf("secureEndpoint(%q) accepted", bad)
		}
	}
}

func TestEndpointAllowsOnlyExplicitLiteralLoopbackHTTP(t *testing.T) {
	for _, good := range []string{"http://127.0.0.1:8787/token?x=1", "http://[::1]:8787/token"} {
		if _, err := endpoint(good, true); err != nil {
			t.Errorf("endpoint(%q, true): %v", good, err)
		}
	}
	for _, bad := range []struct {
		raw   string
		allow bool
	}{
		{"http://127.0.0.1:8787/token", false}, {"http://localhost:8787/token", true}, {"http://127.0.0.2/token", true},
		{"http://user:secret@127.0.0.1/token", true}, {"http://[::1]/token#fragment", true},
	} {
		if _, err := endpoint(bad.raw, bad.allow); err == nil {
			t.Errorf("endpoint(%q, %t) accepted", bad.raw, bad.allow)
		}
	}
}

func TestGitHubActionsLoopbackNeedsExplicitOptIn(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/v1":
			_ = json.NewEncoder(w).Encode(map[string]any{"resource": server.URL + "/v1", "authorization_servers": []string{server.URL}})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": server.URL, "token_endpoint": server.URL + "/oauth/token"})
		case "/oidc":
			if r.Header.Get("Authorization") != "Bearer runner-request-token" || r.URL.Query().Get("audience") != server.URL+"/v1" {
				http.Error(w, "bad OIDC request", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"value": "github-id-token"})
		case "/oauth/token":
			if err := r.ParseForm(); err != nil || r.Form.Get("subject_token") != "github-id-token" || r.Form.Get("org") != "org_0123456789abcdef" || r.Form.Get("environment") != "ci" {
				http.Error(w, "bad exchange", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "unr_ci_token", "expires_in": 600})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	getenv := func(k string) string {
		if k == "ACTIONS_ID_TOKEN_REQUEST_URL" {
			return server.URL + "/oidc?api-version=2.0"
		}
		if k == "ACTIONS_ID_TOKEN_REQUEST_TOKEN" {
			return "runner-request-token"
		}
		return ""
	}
	if _, _, err := GitHubActions(context.Background(), server.Client(), server.URL, "org_0123456789abcdef", "ci", false, getenv); err == nil || !strings.Contains(err.Error(), "refusing insecure endpoint") {
		t.Fatalf("GitHubActions without opt-in = %v, want insecure endpoint refusal", err)
	}
	token, ttl, err := GitHubActions(context.Background(), server.Client(), server.URL, "org_0123456789abcdef", "ci", true, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if token != "unr_ci_token" || ttl != 10*time.Minute {
		t.Fatalf("GitHubActions = %q, %s; want token and 10m", token, ttl)
	}
}

func TestSameOriginRejectsTokenRedirect(t *testing.T) {
	issuer, _ := secureEndpoint("https://auth.example.test/oauth")
	same, _ := secureEndpoint("https://auth.example.test/token")
	otherHost, _ := secureEndpoint("https://attacker.example/token")
	otherPort, _ := secureEndpoint("https://auth.example.test:8443/token")
	if !sameOrigin(issuer, same) || sameOrigin(issuer, otherHost) || sameOrigin(issuer, otherPort) {
		t.Fatal("origin comparison did not bind scheme, host, and port")
	}
}
