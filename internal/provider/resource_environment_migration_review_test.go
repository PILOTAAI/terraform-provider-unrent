package provider

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestEnvironmentMigrationReviewLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const id = "chr_0123456789abcdef0123"
	state := "pending"
	view := func() map[string]any {
		return map[string]any{"id": id, "environment": "production", "migration_id": "move-1",
			"action": "dispatch", "revision": 4, "idempotency_key": "migration-review-4", "state": state,
			"confirm_url": "https://console.example.test/review/" + id, "expires_at": "2026-12-02T13:00:00Z"}
	}
	check := func(r req) {
		if r.P["env"] != "production" || r.P["migration"] != "move-1" {
			t.Errorf("wrong review scope: %v", r.P)
		}
	}
	f.handle("requestEnvironmentMigrationReview", func(_ *fakeAPI, r req) (int, any) {
		check(r)
		if r.Body["action"] != "dispatch" || r.Body["revision"] != float64(4) || r.Body["idempotency_key"] != "migration-review-4" {
			t.Errorf("wrong review request: %v", r.Body)
		}
		return http.StatusCreated, view()
	})
	f.handle("getEnvironmentMigrationReview", func(_ *fakeAPI, r req) (int, any) {
		check(r)
		if r.P["migrationreview"] != id {
			t.Errorf("wrong review ID: %v", r.P)
		}
		return http.StatusOK, view()
	})
	f.handle("withdrawEnvironmentMigrationReview", func(_ *fakeAPI, r req) (int, any) {
		check(r)
		if r.P["migrationreview"] != id {
			t.Errorf("wrong review withdrawal: %v", r.P)
		}
		state = "dismissed"
		return http.StatusOK, view()
	})
	const symbol = "unrent_environment_migration_review.dispatch"
	const config = `
resource "unrent_environment_migration_review" "dispatch" {
  environment     = "production"
  migration_id    = "move-1"
  action          = "dispatch"
  revision        = 4
  idempotency_key = "migration-review-4"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: f.providerConfig() + config, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(symbol, "id", id),
				resource.TestCheckResourceAttr(symbol, "state", "pending"),
				resource.TestCheckResourceAttr(symbol, "confirm_url", "https://console.example.test/review/"+id),
			)},
			{ResourceName: symbol, ImportState: true, ImportStateId: "production/move-1/" + id, ImportStateVerify: true},
		},
	})
	if state != "dismissed" {
		t.Fatal("destroy did not withdraw the pending review")
	}
}
