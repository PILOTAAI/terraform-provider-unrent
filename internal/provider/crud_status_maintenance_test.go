package provider

import (
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// statusMaintenanceFake: windows (statusMaintenance, by id) on top of orgFakeStatus's components. The API answers
// times in UTC with Z, refuses unknown components, and refuses to cancel a window that is over or cancelled (409).
func statusMaintenanceFake(f *fakeAPI) {
	orgFakeStatus(f)
	utc := func(v any) (string, bool) {
		t, err := time.Parse(time.RFC3339Nano, fmt.Sprint(v))
		return t.UTC().Format(time.RFC3339), err == nil
	}
	f.handle("createStatusMaintenance", func(f *fakeAPI, r req) (int, any) {
		comps, _ := r.Body["components"].([]any)
		for _, c := range comps {
			if _, ok := f.coll("orgComponents")[fmt.Sprint(c)]; !ok {
				return 400, map[string]any{"error": "name at least one component"}
			}
		}
		starts, ok1 := utc(r.Body["starts_at"])
		ends, ok2 := utc(r.Body["ends_at"])
		if !ok1 || !ok2 {
			return 400, map[string]any{"error": "starts_at and ends_at must be times, ends after starts"}
		}
		id := fmt.Sprintf("mnt_%020x", f.seq+1)
		f.seq++
		m := map[string]any{"id": id, "title": r.Body["title"], "body": r.Body["body"], "components": comps, "starts_at": starts, "ends_at": ends, "state": "scheduled", "created_at": 1}
		f.coll("statusMaintenance")[id] = m
		return 201, m
	})
	f.handle("getStatusMaintenance", func(f *fakeAPI, r req) (int, any) {
		m, ok := f.coll("statusMaintenance")[r.P["maintenance"]]
		if !ok {
			return notFound()
		}
		return 200, m
	})
	f.handle("cancelStatusMaintenance", func(f *fakeAPI, r req) (int, any) {
		m, ok := f.coll("statusMaintenance")[r.P["maintenance"]]
		if !ok {
			return notFound()
		}
		if m["state"] == "completed" || m["state"] == "cancelled" {
			return 409, map[string]any{"error": "this window is over or cancelled"}
		}
		m["state"] = "cancelled"
		return 200, m
	})
}

func TestStatusMaintenanceLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	statusMaintenanceFake(f)
	cmp := f.id("cmp")
	f.set("orgComponents", cmp, map[string]any{"id": cmp, "name": "Website", "description": nil, "position": 0, "env": nil, "service": nil, "probe_host": "acme.dev", "probe_path": "/", "state": "operational"})
	starts := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Hour)
	z := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	plus1 := func(t time.Time) string { return t.In(time.FixedZone("", 3600)).Format(time.RFC3339) }
	cfg := func(title, from, to string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_status_maintenance" "m" {
  title      = %q
  body       = "Checkout may pause for five minutes."
  components = [%q]
  starts_at  = %q
  ends_at    = %q
}
`, title, cmp, from, to)
	}
	const res = "unrent_status_maintenance.m"
	windows := func() map[string]map[string]any {
		f.mu.Lock()
		defer f.mu.Unlock()
		out := map[string]map[string]any{}
		for k, v := range f.coll("statusMaintenance") {
			out[k] = v
		}
		return out
	}
	byState := func(state string) []string {
		var ids []string
		for id, m := range windows() {
			if m["state"] == state {
				ids = append(ids, id)
			}
		}
		return ids
	}
	var first string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		// The last window is over by then: destroy leaves it alone (its cancel answers 409, which is not an error).
		CheckDestroy: func(*terraform.State) error {
			if n := len(byState("scheduled")); n != 0 {
				t.Errorf("destroy left %d windows scheduled", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// A window that has ended is refused at plan time, before anything is sent.
			{
				Config:      cfg("Old", z(time.Now().Add(-3*time.Hour)), z(time.Now().Add(-2*time.Hour))),
				ExpectError: regexp.MustCompile(`The window has already ended`),
			},
			{Config: cfg("Too long", z(starts), z(starts.Add(8*24*time.Hour))), ExpectError: regexp.MustCompile(`The window is too long`)},
			// Scheduled, written with an offset: the state keeps that spelling of the API's UTC times.
			{
				Config: cfg("Database upgrade", plus1(starts), plus1(starts.Add(time.Hour))),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr(res, "id", regexp.MustCompile(`^mnt_[0-9a-f]{20}$`)),
					resource.TestCheckResourceAttr(res, "state", "scheduled"),
					resource.TestCheckResourceAttr(res, "starts_at", plus1(starts)),
					resource.TestCheckResourceAttr(res, "components.0", cmp),
					resource.TestCheckResourceAttrWith(res, "id", func(v string) error { first = v; return nil }),
					func(*terraform.State) error {
						if m := windows()[first]; m["starts_at"] != z(starts) || m["title"] != "Database upgrade" {
							t.Errorf("window: %v", m)
						}
						return nil
					},
				),
			},
			// The same instants spelled with Z: an update that sends nothing.
			{
				Config:           cfg("Database upgrade", z(starts), z(starts.Add(time.Hour))),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "starts_at", z(starts)),
					func(*terraform.State) error {
						if c := svcCalls(f, "createStatusMaintenance"); c != 1 {
							t.Errorf("createStatusMaintenance calls: %d, want 1", c)
						}
						if c := svcCalls(f, "cancelStatusMaintenance"); c != 0 {
							t.Errorf("cancelStatusMaintenance calls: %d, want 0", c)
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: cfg("Database upgrade", z(starts), z(starts.Add(time.Hour)))},
			{ResourceName: res, ImportState: true, ImportStateId: "maint-1", Config: cfg("Database upgrade", z(starts), z(starts.Add(time.Hour))), ExpectError: regexp.MustCompile(`expected a maintenance window id`)},
			// Another time (or title) replaces it: the old window is cancelled, a new one scheduled.
			{
				Config:           cfg("Database upgrade", z(starts.Add(time.Hour)), z(starts.Add(2*time.Hour))),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionReplace)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "state", "scheduled"),
					func(*terraform.State) error {
						if m := windows()[first]; m["state"] != "cancelled" {
							t.Errorf("the replaced window was not cancelled: %v", m)
						}
						if c := svcCalls(f, "createStatusMaintenance"); c != 2 {
							t.Errorf("createStatusMaintenance calls: %d, want 2", c)
						}
						return nil
					},
				),
			},
			// Cancelled in the console before it ended: the next apply schedules it again.
			{
				PreConfig: func() {
					for _, id := range byState("scheduled") {
						f.mu.Lock()
						f.coll("statusMaintenance")[id]["state"] = "cancelled"
						f.mu.Unlock()
					}
				},
				Config:           cfg("Database upgrade", z(starts.Add(time.Hour)), z(starts.Add(2*time.Hour))),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionCreate)}},
				Check: func(*terraform.State) error {
					if c, s := svcCalls(f, "createStatusMaintenance"), len(byState("scheduled")); c != 3 || s != 1 {
						t.Errorf("createStatusMaintenance calls %d (want 3), scheduled %d (want 1)", c, s)
					}
					return nil
				},
			},
			// The window ran: the plan stays empty, and it can no longer be changed.
			{
				PreConfig: func() {
					for _, id := range byState("scheduled") {
						f.mu.Lock()
						f.coll("statusMaintenance")[id]["state"] = "completed"
						f.mu.Unlock()
					}
				},
				Config: cfg("Database upgrade", z(starts.Add(time.Hour)), z(starts.Add(2*time.Hour))),
				Check:  resource.TestCheckResourceAttr(res, "state", "completed"),
			},
			{Config: cfg("Database upgrade, again", z(starts.Add(time.Hour)), z(starts.Add(2*time.Hour))), ExpectError: regexp.MustCompile(`This maintenance window is over`)},
		},
	})
	if got := svcCalls(f, "cancelStatusMaintenance"); got != 2 {
		t.Errorf("cancelStatusMaintenance calls: %d, want 2 (the replacement and the destroy's 409 for a completed window)", got)
	}
}
