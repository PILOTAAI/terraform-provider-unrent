package provider

// P22 phase A2 (docs/terraform-v2.md): a fake of the Unrent API in memory, so every resource can be driven through a
// real OpenTofu or Terraform run (plan, apply, refresh, import, update, destroy) by terraform-plugin-testing, with no
// control plane. Requests are routed with the generated operation table (client.AllOperations), so a path the provider
// builds wrong never matches; an operation without a handler fails the test that reached it.
//
// The fake keeps each kind of object in a collection keyed by its id (or natural key). Handlers implement only what
// the provider relies on; the real behaviour (approvals, jobs, sealing) is covered by internal/client tests and by
// scripts/e2e-terraform.sh against the real control plane.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"unrent.dev/terraform-provider-unrent/internal/client"
)

const fakeOrg = "org_fake0000000000000"

// req is one request as a handler sees it: path parameters, query, decoded JSON body, headers (§4: Unrent-Change-Set).
type req struct {
	P    map[string]string
	Q    url.Values
	Body map[string]any
	H    http.Header
}

// handler answers (status, body). A nil body writes no content.
type handler func(f *fakeAPI, r req) (int, any)

type route struct {
	op client.Operation
	re *regexp.Regexp
	ps []string
}

type fakeAPI struct {
	t        *testing.T
	mu       sync.Mutex
	srv      *httptest.Server
	routes   []route
	handlers map[string]handler
	// objects by collection, then key.
	objects map[string]map[string]map[string]any
	seq     int
	// calls lists "operationId" in order (for assertions).
	calls []string
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{t: t, handlers: map[string]handler{}, objects: map[string]map[string]map[string]any{}}
	for _, op := range client.AllOperations {
		var ps []string
		var pat strings.Builder
		for _, seg := range strings.Split(op.Path, "/")[1:] {
			pat.WriteString("/")
			if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
				ps = append(ps, seg[1:len(seg)-1])
				pat.WriteString(`([^/]+)`)
			} else {
				pat.WriteString(regexp.QuoteMeta(seg))
			}
		}
		f.routes = append(f.routes, route{op: op, re: regexp.MustCompile("^/v1" + pat.String() + "$"), ps: ps})
	}
	// Longer literal paths first, so /environments/compare wins over /environments/{env}.
	sort.SliceStable(f.routes, func(i, j int) bool {
		return strings.Count(f.routes[i].op.Path, "{") < strings.Count(f.routes[j].op.Path, "{")
	})
	f.handle("getMe", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"kind": "token", "role": "owner", "scopes": []string{"read", "deploy", "manage"}, "org": map[string]any{"id": fakeOrg, "status": "active"}}
	})
	f.handle("getJob", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"id": r.P["job"], "state": "succeeded", "finished": true}
	})
	// P22 A5: no unrent.toml governs a service unless a test says so (config_file_test.go).
	f.handle("getConfigFile", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"file": nil, "last": nil, "managed": []any{}, "drift": []any{}, "in_sync": true}
	})
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) handle(op string, h handler) { f.handlers[op] = h }

func (f *fakeAPI) serve(w http.ResponseWriter, hr *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, rt := range f.routes {
		if rt.op.Method != hr.Method {
			continue
		}
		m := rt.re.FindStringSubmatch(hr.URL.EscapedPath())
		if m == nil {
			continue
		}
		r := req{P: map[string]string{}, Q: hr.URL.Query(), H: hr.Header}
		for i, name := range rt.ps {
			v, _ := url.PathUnescape(m[i+1])
			r.P[name] = v
		}
		if org, ok := r.P["org"]; ok && org != fakeOrg {
			f.write(w, 404, map[string]any{"error": "not_found"})
			return
		}
		if b, _ := io.ReadAll(hr.Body); len(b) > 0 {
			if err := json.Unmarshal(b, &r.Body); err != nil {
				f.write(w, 400, map[string]any{"error": "bad_json"})
				return
			}
		}
		f.calls = append(f.calls, rt.op.ID)
		h, ok := f.handlers[rt.op.ID]
		if !ok {
			f.t.Errorf("fake API: no handler for %s %s (%s)", hr.Method, hr.URL.Path, rt.op.ID)
			f.write(w, 501, map[string]any{"error": "not_implemented", "detail": rt.op.ID})
			return
		}
		st, body := h(f, r)
		f.write(w, st, body)
		return
	}
	f.t.Errorf("fake API: no operation matches %s %s", hr.Method, hr.URL.Path)
	f.write(w, 404, map[string]any{"error": "no_route"})
}

func (f *fakeAPI) write(w http.ResponseWriter, st int, body any) {
	if body == nil {
		w.WriteHeader(st)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(st)
	_ = json.NewEncoder(w).Encode(body)
}

// Collections.

func (f *fakeAPI) coll(name string) map[string]map[string]any {
	c, ok := f.objects[name]
	if !ok {
		c = map[string]map[string]any{}
		f.objects[name] = c
	}
	return c
}

func (f *fakeAPI) id(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s_%020d", prefix, f.seq)
}

func (f *fakeAPI) get(c, k string) (map[string]any, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.coll(c)[k]
	return o, ok
}

// set changes an object from outside the provider (drift, as if someone used the console).
func (f *fakeAPI) set(c, k string, o map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.coll(c)[k] = o
}

func (f *fakeAPI) count(c string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.coll(c))
}

func notFound() (int, any) { return 404, map[string]any{"error": "not_found"} }

func merge(o map[string]any, body map[string]any, keys ...string) {
	for _, k := range keys {
		if v, ok := body[k]; ok {
			o[k] = v
		}
	}
}

// providerConfig is the provider block that points at the fake.
func (f *fakeAPI) providerConfig() string {
	return fmt.Sprintf("provider \"unrent\" {\n  api_url = %q\n  allow_insecure_http = true\n  token   = \"unrent_test_token\"\n  approval_timeout = \"5s\"\n  job_timeout = \"5s\"\n}\n", f.srv.URL)
}

// Running OpenTofu or Terraform.

// acceptanceBinary selects the CLI for the loopback fake-API tests. OpenTofu's legacy test provider
// namespace belongs to registry.opentofu.org, including when it is selected by an explicit path.
func acceptanceBinary(t *testing.T) {
	t.Helper()
	path := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if path == "" {
		for _, name := range []string{"tofu", "terraform"} {
			if found, err := exec.LookPath(name); err == nil {
				path = found
				break
			}
		}
		if path == "" {
			t.Skip("no tofu or terraform: set TF_ACC_TERRAFORM_PATH to run the provider's fake-API tests")
		}
		t.Setenv("TF_ACC_TERRAFORM_PATH", path)
	}
	name := strings.TrimSuffix(filepath.Base(path), ".exe")
	if os.Getenv("TF_ACC_PROVIDER_HOST") == "" && (name == "tofu" || name == "opentofu") {
		t.Setenv("TF_ACC_PROVIDER_HOST", "registry.opentofu.org")
	}
}

func TestAcceptanceBinaryUsesTheRegistryOfTheExplicitCLI(t *testing.T) {
	for _, test := range []struct {
		binary, configured, want string
	}{
		{"tofu", "", "registry.opentofu.org"},
		{"tofu.exe", "", "registry.opentofu.org"},
		{"terraform", "", ""},
		{"tofu", "registry.terraform.io", "registry.terraform.io"},
	} {
		t.Run(test.binary+"/"+test.configured, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), test.binary)
			t.Setenv("TF_ACC_TERRAFORM_PATH", path)
			t.Setenv("TF_ACC_PROVIDER_HOST", test.configured)
			acceptanceBinary(t)
			if got := os.Getenv("TF_ACC_PROVIDER_HOST"); got != test.want {
				t.Fatalf("provider registry for %s: got %q, want %q", test.binary, got, test.want)
			}
			if got := os.Getenv("TF_ACC_TERRAFORM_PATH"); got != path {
				t.Fatalf("the explicitly selected test engine was replaced: %q", got)
			}
		})
	}
}

func protoV6Factories() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"unrent": providerserver.NewProtocol6WithError(New("test")()),
	}
}
