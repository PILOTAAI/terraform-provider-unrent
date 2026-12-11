package provider

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestEnvironmentMigrationDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	f.handle("getEnvironmentMigrationWorkflow", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || (r.P["migration"] != "move-1" && r.P["migration"] != "move-other") {
			t.Errorf("wrong migration path: %v", r.P)
		}
		return 200, map[string]any{"workflow": map[string]any{
			"migration_id": "move-1", "status": "paused", "revision": 5, "source_held": true,
			"reconciliation_required": true, "first_target_attempt_recorded": false,
		}}
	})
	const config = `
data "unrent_environment_migration" "migration" {
  environment  = "production"
  migration_id = "move-1"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: f.providerConfig() + strings.Replace(config, "move-1", "move-other", 1),
				ExpectError: regexp.MustCompile("Invalid environment migration status")},
			{Config: f.providerConfig() + config, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.unrent_environment_migration.migration", "status", "paused"),
				resource.TestCheckResourceAttr("data.unrent_environment_migration.migration", "revision", "5"),
				resource.TestCheckResourceAttr("data.unrent_environment_migration.migration", "source_held", "true"),
				resource.TestCheckResourceAttr("data.unrent_environment_migration.migration", "reconciliation_required", "true"),
			)},
		},
	})
}
