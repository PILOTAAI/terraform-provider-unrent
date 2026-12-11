package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// M4: the schedule resource creates from the v1 config, pauses and resumes in place, and deletes on destroy.
func TestRehearsalScheduleResourceLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const id = "rsc_0123456789abcdef0123"
	var stored map[string]any
	state, reason := "active", any(nil)
	view := func() map[string]any {
		return map[string]any{"schedule": map[string]any{"id": id, "state": state, "pause_reason": reason, "config": stored,
			"config_revision": 1, "policy_revision": 4, "next_slot_at": "2026-12-07T03:00:00.000Z", "retry_at": nil, "in_flight": nil,
			"missed": 0, "last_result": nil, "created_by": "usr_1"}}
	}
	f.handle("createRehearsalSchedule", func(_ *fakeAPI, r req) (int, any) {
		cadence, _ := r.Body["cadence"].(map[string]any)
		retry, _ := r.Body["retry"].(map[string]any)
		if r.P["env"] != "production" || r.Body["type"] != "unrent.release-rehearsal-schedule/v1" || r.Body["environment"] != "production" ||
			r.Body["service"] != "api" || r.Body["target_agent"] != "agt_aaaaaaaaaaaaaaaa" || r.Body["platform"] != "linux/amd64" ||
			cadence["every"] != "week" || cadence["weekday_utc"] != float64(1) || cadence["hour_utc"] != float64(3) ||
			retry["max_attempts"] != float64(2) || retry["backoff_minutes"] != float64(60) || r.Body["image"] != nil {
			return 400, map[string]any{"error": "invalid_rehearsal_schedule"}
		}
		stored = r.Body
		return 201, view()
	})
	scoped := func(r req) bool { return r.P["env"] == "production" && r.P["schedule"] == id && stored != nil }
	f.handle("getRehearsalSchedule", func(_ *fakeAPI, r req) (int, any) {
		if !scoped(r) {
			return notFound()
		}
		out := view()
		out["history"] = []any{}
		return 200, out
	})
	f.handle("pauseRehearsalSchedule", func(_ *fakeAPI, r req) (int, any) {
		if !scoped(r) {
			return notFound()
		}
		state, reason = "paused", "owner"
		return 200, view()
	})
	f.handle("resumeRehearsalSchedule", func(_ *fakeAPI, r req) (int, any) {
		if !scoped(r) {
			return notFound()
		}
		state, reason = "active", nil
		return 200, view()
	})
	f.handle("deleteRehearsalSchedule", func(_ *fakeAPI, r req) (int, any) {
		if !scoped(r) {
			return notFound()
		}
		state = "deleted"
		return 200, view()
	})
	cfg := func(extra string) string {
		return f.providerConfig() + `resource "unrent_release_rehearsal_schedule" "weekly" {
  environment  = "production"
  service      = "api"
  target_agent = "agt_aaaaaaaaaaaaaaaa"
  platform     = "linux/amd64"
  every        = "week"
  weekday_utc  = 1
  hour_utc     = 3
` + extra + `}`
	}
	const r = "unrent_release_rehearsal_schedule.weekly"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `resource "unrent_release_rehearsal_schedule" "bad" {
  environment  = "production"
  service      = "api"
  target_agent = "agt_aaaaaaaaaaaaaaaa"
  platform     = "linux/amd64"
  every        = "week"
  hour_utc     = 3
}`,
			ExpectError: regexp.MustCompile(`weekly schedule needs weekday_utc`),
		}, {
			Config: cfg(""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(r, "id", id),
				resource.TestCheckResourceAttr(r, "state", "active"),
				resource.TestCheckResourceAttr(r, "paused", "false"),
				resource.TestCheckResourceAttr(r, "policy_revision", "4"),
				resource.TestCheckResourceAttr(r, "next_slot_at", "2026-12-07T03:00:00.000Z"),
				resource.TestCheckNoResourceAttr(r, "pause_reason"),
			),
		}, {
			Config: cfg("  paused = true\n"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(r, "id", id),
				resource.TestCheckResourceAttr(r, "state", "paused"),
				resource.TestCheckResourceAttr(r, "pause_reason", "owner"),
			),
		}, {
			Config: cfg(""),
			Check:  resource.TestCheckResourceAttr(r, "state", "active"),
		}, {
			ResourceName: r, ImportState: true, ImportStateId: "production/" + id, ImportStateVerify: true,
		}},
	})
	count := map[string]int{}
	for _, call := range f.calls {
		count[call]++
	}
	if count["createRehearsalSchedule"] != 1 || count["pauseRehearsalSchedule"] != 1 || count["resumeRehearsalSchedule"] != 1 || count["deleteRehearsalSchedule"] != 1 {
		t.Fatalf("expected one create, pause, resume and delete, got %v", f.calls)
	}
}
