package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// P22 B: unrent_source_connection finds one Git connection (or one GitHub App installation) by id, git_provider or
// label; none or several is an error that says what to do.
func srcFake(f *fakeAPI) {
	f.handle("listSourceConnections", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{
			"connections": []any{
				map[string]any{"id": "gitlab.com", "provider": "gitlab", "label": "GitLab.com", "web": "https://gitlab.com", "platform": true, "configured": true, "missing": []any{}, "account": map[string]any{"login": "octo"}, "used_by": []any{"production/api"}},
				map[string]any{"id": "bitbucket.org", "provider": "bitbucket", "label": "Bitbucket Cloud", "web": "https://bitbucket.org", "platform": true, "configured": false, "missing": []any{"BITBUCKET_CLIENT_ID"}, "account": nil, "used_by": []any{}},
				map[string]any{"id": "scn_00000000000000000001", "provider": "gitlab", "label": "Corp GitLab", "web": "https://git.corp.example", "platform": false, "configured": true, "missing": []any{}, "account": nil, "used_by": []any{}},
			},
			"github": map[string]any{"configured": true, "app_slug": "unrent", "installations": []any{
				map[string]any{"id": 77, "account": "acme", "account_type": "Organization", "suspended": false, "bound_at": 1},
				map[string]any{"id": 78, "account": "acme-labs", "account_type": "Organization", "suspended": true, "bound_at": 2},
			}, "user": nil},
		}
	})
}

func TestSourceConnectionDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	srcFake(f)
	ds := func(body string) string {
		return f.providerConfig() + `data "unrent_source_connection" "c" {` + "\n" + body + "\n}\n"
	}
	const d = "data.unrent_source_connection.c"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: ds(`id = "gitlab.com"`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(d, "git_provider", "gitlab"),
					resource.TestCheckResourceAttr(d, "account_login", "octo"),
					resource.TestCheckResourceAttr(d, "used_by.0", "production/api"),
					resource.TestCheckNoResourceAttr(d, "installation_id"),
				),
			},
			{
				Config: ds(`
  git_provider = "github"
  label        = "ACME"`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(d, "id", "github/77"),
					resource.TestCheckResourceAttr(d, "installation_id", "77"),
					resource.TestCheckResourceAttr(d, "configured", "true"),
					resource.TestCheckResourceAttr(d, "label", "acme"),
				),
			},
			{Config: ds(`label = "acme-labs"`), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(d, "suspended", "true"), resource.TestCheckResourceAttr(d, "configured", "false"))},
			{Config: ds(`git_provider = "gitlab"`), ExpectError: regexp.MustCompile(`2 match git_provider = "gitlab": gitlab.com, scn_00000000000000000001`)},
			{Config: ds(`git_provider = "gitea"`), ExpectError: regexp.MustCompile(`(?s)none matches git_provider = "gitea".*Settings → Git providers`)},
			{Config: ds(``), ExpectError: regexp.MustCompile(`(?s)At least one of these attributes must be configured`)},
			{Config: ds(`id = "bitbucket.org"`), Check: resource.TestCheckResourceAttr(d, "configured", "false")},
		},
	})
}
