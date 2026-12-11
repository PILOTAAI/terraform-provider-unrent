package provider

// P22 F (docs/terraform-v2.md §3.F, "Console badge"): every request names the provider and the engine, so the API can
// record Terraform's writes in the audit log and the console can show "Managed by Terraform".

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestBadgeUserAgent(t *testing.T) {
	for _, c := range []struct{ version, engine, parent, want string }{
		{"0.5.0", "1.11.2", "tofu", "terraform-provider-unrent/0.5.0 (OpenTofu/1.11.2)"},
		{"0.5.0", "1.11.2", "/usr/local/bin/tofu", "terraform-provider-unrent/0.5.0 (OpenTofu/1.11.2)"},
		{"0.5.0", "1.12.1", "terraform", "terraform-provider-unrent/0.5.0 (Terraform/1.12.1)"},
		{"0.5.0", "1.12.1", "", "terraform-provider-unrent/0.5.0 (Terraform/1.12.1)"},
		{"0.5.0", "", "tofu", "terraform-provider-unrent/0.5.0"},
		{"0.5.0", "1.0 (evil)", "tofu", "terraform-provider-unrent/0.5.0"},
		{"", "1.11.0", "tofu", "terraform-provider-unrent/dev (OpenTofu/1.11.0)"},
	} {
		if got := badgeUserAgent(c.version, c.engine, c.parent); got != c.want {
			t.Errorf("badgeUserAgent(%q, %q, %q) = %q, want %q", c.version, c.engine, c.parent, got, c.want)
		}
	}
}

// Through a real OpenTofu or Terraform run: every request, reads and writes, carries the User-Agent with the
// engine's version.
func TestBadgeUserAgentReachesTheAPI(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	fakeProjects(f)
	var agents []string
	create := f.handlers["createProject"]
	f.handle("createProject", func(f *fakeAPI, r req) (int, any) {
		agents = append(agents, r.H.Get("User-Agent"))
		return create(f, r)
	})
	get := f.handlers["getProject"]
	f.handle("getProject", func(f *fakeAPI, r req) (int, any) {
		agents = append(agents, r.H.Get("User-Agent"))
		return get(f, r)
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps:                    []resource.TestStep{{Config: f.providerConfig() + `resource "unrent_project" "p" { name = "shop" }`}},
	})
	ua := regexp.MustCompile(`^terraform-provider-unrent/test \((Terraform|OpenTofu)/[0-9][0-9A-Za-z.+-]*\)$`)
	if len(agents) < 2 {
		t.Fatalf("expected a create and a read, got %d requests", len(agents))
	}
	for _, a := range agents {
		if !ua.MatchString(a) {
			t.Errorf("User-Agent %q does not name the provider and the engine", a)
		}
	}
}
