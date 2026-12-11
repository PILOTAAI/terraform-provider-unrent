package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// svcFakeCrons: putCron and deleteCron each issue a job the provider waits for; a deleted schedule lists as
// "deleting" until its job is done.
func svcFakeCrons(f *fakeAPI) {
	svcFakeJobs(f)
	f.handle("putCron", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"] + "/" + r.P["cron"]
		zone, _ := r.Body["timezone"].(string)
		if zone == "" {
			zone = "UTC"
		}
		f.coll("svc_crons")[key] = map[string]any{"name": r.P["cron"], "schedule": r.Body["schedule"], "argv": r.Body["argv"], "timeout_s": r.Body["timeout_s"], "state": "active", "timezone": zone,
			"env": r.P["env"], "service": r.P["name"]}
		return 200, map[string]any{"job_id": svcJob(f, "cron.put", 0, nil)}
	})
	f.handle("listCrons", func(f *fakeAPI, r req) (int, any) {
		out := []any{}
		for _, c := range f.coll("svc_crons") {
			if c["env"] == r.P["env"] && c["service"] == r.P["name"] {
				out = append(out, c)
			}
		}
		return 200, map[string]any{"crons": out}
	})
	f.handle("deleteCron", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"] + "/" + r.P["cron"]
		c, ok := f.coll("svc_crons")[key]
		if !ok {
			return notFound()
		}
		c["state"] = "deleting"
		return 200, map[string]any{"job_id": svcJob(f, "cron.delete", 0, func(f *fakeAPI) { delete(f.coll("svc_crons"), key) })}
	})
}

func svcCronConfig(f *fakeAPI, schedule string) string {
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_cron" "cleanup" {
  environment = "production"
  service     = "web"
  name        = "cleanup"
  schedule    = %q
  command     = ["node", "cleanup.js", "--days=7"]
}
`, schedule)
}

func TestCronLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeCrons(f)
	const res, key = "unrent_cron.cleanup", "production/web/cleanup"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if c, ok := f.get("svc_crons", key); ok {
				t.Errorf("destroy left the schedule: %v", c)
			}
			if n := svcCalls(f, "deleteCron"); n != 1 {
				t.Errorf("deleteCron calls: %d, want 1", n)
			}
			for _, j := range svcJobsOfKind(f, "cron.delete") {
				if j["polls"].(int) < 1 {
					t.Errorf("the delete job was not waited for")
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: svcCronConfig(f, "0 3 * * *"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", key),
					resource.TestCheckResourceAttr(res, "schedule", "0 3 * * *"),
					resource.TestCheckResourceAttr(res, "command.#", "3"),
					resource.TestCheckResourceAttr(res, "command.2", "--days=7"),
					resource.TestCheckResourceAttr(res, "timeout_s", "3600"),
					resource.TestCheckResourceAttr(res, "state", "active"),
					func(*terraform.State) error {
						c, _ := f.get("svc_crons", key)
						if fmt.Sprint(c["argv"]) != "[node cleanup.js --days=7]" || c["timeout_s"] != float64(3600) {
							t.Errorf("putCron body: %v", c)
						}
						for _, j := range svcJobsOfKind(f, "cron.put") {
							if j["polls"].(int) < 1 {
								t.Errorf("the put job was not waited for")
							}
						}
						return nil
					},
				),
			},
			// A new schedule in place.
			{
				Config: svcCronConfig(f, "30 4 * * 1"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", key),
					resource.TestCheckResourceAttr(res, "schedule", "30 4 * * 1"),
					func(*terraform.State) error {
						if c, _ := f.get("svc_crons", key); c["schedule"] != "30 4 * * 1" {
							t.Errorf("the fake's schedule: %v", c["schedule"])
						}
						if n, d := svcCalls(f, "putCron"), svcCalls(f, "deleteCron"); n != 2 || d != 0 {
							t.Errorf("schedule change: putCron %d (want 2), deleteCron %d (want 0)", n, d)
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: svcCronConfig(f, "30 4 * * 1")},
			// Changed in the console: the plan shows it and apply puts the configuration back.
			{
				PreConfig: func() {
					c, _ := f.get("svc_crons", key)
					c["schedule"] = "* * * * *"
					c["argv"] = []any{"sh"}
				},
				Config: svcCronConfig(f, "30 4 * * 1"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "schedule", "30 4 * * 1"),
					func(*terraform.State) error {
						if c, _ := f.get("svc_crons", key); c["schedule"] != "30 4 * * 1" || fmt.Sprint(c["argv"]) != "[node cleanup.js --days=7]" {
							t.Errorf("the console change was not corrected: %v", c)
						}
						return nil
					},
				),
			},
		},
	})
}
