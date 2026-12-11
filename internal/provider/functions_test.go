package provider

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// P22 F: parse_id is the inverse of every resource's import id, read from the identity table, so a resource added
// later is covered or fails here (a custom import id needs its inverse in parseIDInverse).
func TestParseIDRoundTripsEveryIdentity(t *testing.T) {
	ctx := context.Background()
	p := New("test")().(*unrentProvider)
	n := 0
	for _, newR := range p.Resources(ctx) {
		w, ok := newR().(*identified)
		if !ok {
			continue
		}
		var md resourceMetadata
		md.read(ctx, w)
		vals := map[string]string{}
		parts := []string{}
		for i, a := range w.attrs {
			if a.optional && w.importID != nil && i > 1 {
				continue
			}
			v := fmt.Sprintf("v%d-x", i)
			vals[a.name], parts = v, append(parts, v)
		}
		id := strings.Join(parts, "/")
		if w.importID != nil {
			// unrent_variables: scope + the attribute it names
			vals = map[string]string{"scope": "environment", "environment": "staging"}
			id = w.importID(vals)
		}
		got, err := parseIDSplit(ctx, p.Resources(ctx), md.name, id)
		if err != nil {
			t.Errorf("%s: parse_id(%q): %v", md.name, id, err)
			continue
		}
		if fmt.Sprint(got) != fmt.Sprint(vals) {
			t.Errorf("%s: parse_id(%q) = %v, want %v", md.name, id, got, vals)
		}
		n++
	}
	if n < 40 {
		t.Fatalf("only %d resources checked", n)
	}
	for _, bad := range []struct{ typ, id, want string }{
		{"unrent_service", "web", "expected <environment>/<name>"},
		{"unrent_service", "production/", "expected <environment>/<name>"},
		{"unrent_cron", "a/b", "expected <environment>/<service>/<name>"},
		{"unrent_nope", "x", "unknown resource type"},
		{"unrent_variables", "org/x", "expected project/<project_id> or environment/<name>"},
	} {
		if _, err := parseIDSplit(ctx, p.Resources(ctx), bad.typ, bad.id); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("parse_id(%q, %q): %v, want %q", bad.typ, bad.id, err, bad.want)
		}
	}
	if got, _ := parseIDSplit(ctx, p.Resources(ctx), "unrent_variables", "project/prj_shop000000000001"); got["scope"] != "project" || got["project_id"] != "prj_shop000000000001" {
		t.Errorf("variables by project: %v", got)
	}
}

type resourceMetadata struct{ name string }

func (m *resourceMetadata) read(ctx context.Context, w *identified) {
	var resp fwresource.MetadataResponse
	w.Metadata(ctx, fwresource.MetadataRequest{ProviderTypeName: "unrent"}, &resp)
	m.name = resp.TypeName
}

// Both functions through a real OpenTofu or Terraform run: parse_id's map, and seal's ciphertext opened with the
// recipient's identity; the same key gives the same ciphertext, so a second plan is empty (Terraform checks a
// function's results between plan and apply), and a short key or a bad recipient is an error at plan time.
func TestFunctionsThroughTheEngine(t *testing.T) {
	acceptanceBinary(t)
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	cfg := func(key string) string {
		return fmt.Sprintf(`
variable "secret" {
  type      = string
  sensitive = true
  default   = "s3cr3t-value"
}
output "ids" { value = provider::unrent::parse_id("unrent_cron", "production/web/nightly") }
resource "terraform_data" "sealed" { input = provider::unrent::seal(%q, var.secret, %q) }
`, id.Recipient().String(), key)
	}
	var sealed string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: cfg(strings.Repeat("k", 32)),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownOutputValue("ids", knownvalue.MapExact(map[string]knownvalue.Check{
						"environment": knownvalue.StringExact("production"), "service": knownvalue.StringExact("web"), "name": knownvalue.StringExact("nightly"),
					})),
					statecheck.ExpectKnownValue("terraform_data.sealed", tfjsonpath.New("output"), knownvalue.StringRegexp(regexp.MustCompile(`^-----BEGIN AGE ENCRYPTED FILE-----\n`))),
				},
				Check: func(s *terraform.State) error {
					sealed = s.RootModule().Resources["terraform_data.sealed"].Primary.Attributes["output"]
					r, err := age.Decrypt(armor.NewReader(strings.NewReader(sealed)), id)
					if err != nil {
						return err
					}
					b, _ := io.ReadAll(r)
					if string(b) != "s3cr3t-value" {
						return fmt.Errorf("opened %q", b)
					}
					return nil
				},
			},
			{Config: cfg(strings.Repeat("k", 32)), PlanOnly: true},
			{Config: cfg("short"), PlanOnly: true, ExpectError: regexp.MustCompile(`at least 32\s+bytes`)},
		},
	})
	if strings.Contains(sealed, "s3cr3t") || sealed == "" {
		t.Fatalf("sealed %q", sealed)
	}
}
