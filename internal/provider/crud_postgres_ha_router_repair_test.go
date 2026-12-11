package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestPostgresHARouterRepairLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	haFake(f)
	const addr = "unrent_postgres_ha_router_repair.orders"
	const kind = "db.ha.router.refresh"
	cluster := map[string]any{"env": "production", "name": "orders", "state": "running"}
	f.set("ha", "production/orders", cluster)
	f.handle("repairHaRouters", func(f *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["db"] != "orders" || r.Body["confirm"] != "orders" {
			return 400, map[string]any{"error": "wrong cluster binding"}
		}
		if cluster["during_maintenance"] == true {
			cluster["routers"] = map[string]any{"stage": "leader"}
			return 200, map[string]any{"stage": "leader", "member": 1}
		}
		first := svcJob(f, kind, 1, func(f *fakeAPI) {
			second := svcJob(f, kind, 2, func(*fakeAPI) { cluster["routers"] = map[string]any{"stage": "done"} })
			cluster["routers"] = map[string]any{"stage": "running", "job_id": second, "job_state": "pending_approval"}
		})
		cluster["routers"] = map[string]any{"stage": "running", "job_id": first, "job_state": "pending_approval"}
		return 202, svcApproval(first, kind, "production/orders")
	})
	config := func(revision string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_postgres_ha_router_repair" "orders" {
  environment = "production"
  database = "orders"
  revision = %q
}
`, revision)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("ha", "production/orders"); !ok {
				return fmt.Errorf("removing the repair destroyed its cluster")
			}
			if count := svcCalls(f, "repairHaRouters"); count != 2 {
				return fmt.Errorf("issued %d repair requests, want two explicit revisions", count)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config("router-v3"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "production/orders"),
					func(*terraform.State) error {
						jobs := svcJobsOfKind(f, kind)
						if len(jobs) != 2 || jobs[0]["polls"].(int) < 2 || jobs[1]["polls"].(int) < 2 {
							return fmt.Errorf("both held repairs must be waited for: %v", jobs)
						}
						return nil
					},
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"revision"},
			},
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					cluster["during_maintenance"] = true
				},
				Config:      config("router-v4"),
				ExpectError: regexp.MustCompile("approve a separate switchover in Unrent"),
			},
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					job := svcJob(f, kind, 2, func(*fakeAPI) { cluster["routers"] = map[string]any{"stage": "done"} })
					cluster["routers"] = map[string]any{"stage": "running", "job_id": job, "job_state": "pending_approval"}
				},
				Config: config("router-v4"),
				Check:  resource.TestCheckResourceAttr(addr, "revision", "router-v4"),
			},
		},
	})
}
