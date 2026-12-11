package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/querycheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// P22 F: list resources and actions through Terraform itself (1.14 or later; OpenTofu has neither yet, so this is
// skipped under tofu: TestListResourcesForQuery and TestActions* cover the same over the plugin protocol). An action
// triggered after a resource is created runs a backup and waits for its job; `terraform query` lists services.
func TestQueryAndActionsOnTerraform(t *testing.T) {
	acceptanceBinary(t)
	if strings.Contains(filepath.Base(os.Getenv("TF_ACC_TERRAFORM_PATH")), "tofu") || os.Getenv("TF_ACC_PROVIDER_HOST") == "registry.opentofu.org" {
		t.Skip("OpenTofu has no list resources or actions yet (opentofu/opentofu#3787)")
	}
	f := newFakeAPI(t)
	exportFakeOrg(f)
	exportFakeActions(f)
	// The registry examples of the actions (examples/actions/, not validated by tofu) plan with Terraform.
	ex, err := Examples("../..")
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for p, body := range ex {
		if strings.HasPrefix(p, "examples/actions/") {
			actions = append(actions, body)
		}
	}
	if len(actions) != 7 {
		t.Fatalf("%d action examples", len(actions))
	}
	resource.UnitTest(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)},
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `
action "unrent_database_backup" "now" {
  config {
    environment = "production"
    database    = "shop"
  }
}
resource "terraform_data" "release" {
  input = "1"
  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.unrent_database_backup.now]
    }
  }
}
`,
				Check: func(*terraform.State) error {
					if j := svcJobsOfKind(f, "database.backup"); len(j) != 1 || j[0]["polls"].(int) < 1 {
						return fmt.Errorf("the backup action did not run and follow its job: %v", j)
					}
					return nil
				},
			},
			{Config: f.providerConfig() + strings.Join(actions, "\n"), PlanOnly: true, ExpectNonEmptyPlan: true},
			{
				Query: true,
				// The provider block stays in the step's .tf file; a .tfquery.hcl holds only the list blocks.
				Config: `
list "unrent_service" "production" {
  provider = unrent
  config {
    environment = "production"
  }
}
list "unrent_domain" "all" {
  provider = unrent
}
`,
				QueryResultChecks: []querycheck.QueryResultCheck{
					querycheck.ExpectLength("unrent_service.production", 2),
					querycheck.ExpectIdentity("unrent_service.production", map[string]knownvalue.Check{"environment": knownvalue.StringExact("production"), "name": knownvalue.StringExact("worker")}),
					querycheck.ExpectLength("unrent_domain.all", 2),
					querycheck.ExpectIdentity("unrent_domain.all", map[string]knownvalue.Check{"host": knownvalue.StringExact("app.example.com")}),
				},
			},
		},
	})
}
