package provider

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// svcFakeDatabaseSettings: a database's backup replicas, retention, drill schedule and external access, as the API
// answers them: the policy ones held for a passkey (202), the drill schedule a plain job; each change shows as
// pending until its job is done, and the server's answer (canonical, sorted) is what a read returns.
func svcFakeDatabaseSettings(f *fakeAPI) {
	setting := func(f *fakeAPI, key string) map[string]any {
		s := f.coll("svc_db_settings")[key]
		if s == nil {
			s = map[string]any{
				"replicas":  []any{},
				"retention": map[string]any{"mode": nil, "source": nil, "keep_days": nil, "keep_full": nil},
				"drills":    map[string]any{"schedule": "weekly", "source": "default", "weekday": 0, "hour": 3},
				"external":  map[string]any{"enabled": false, "port": nil, "allow_from": []any{}, "access": nil},
				"pending":   map[string]any{},
			}
			f.coll("svc_db_settings")[key] = s
		}
		return s
	}
	pending := func(s map[string]any, k string) any {
		if id, ok := s["pending"].(map[string]any)[k]; ok {
			return map[string]any{"job_id": id}
		}
		return nil
	}
	held := func(f *fakeAPI, s map[string]any, k, key string, approvals int, apply func()) (int, any) {
		id := svcJob(f, "database."+k, approvals, func(*fakeAPI) { apply(); delete(s["pending"].(map[string]any), k) })
		s["pending"].(map[string]any)[k] = id
		f.coll("svc_db_puts")[fmt.Sprint(len(f.coll("svc_db_puts"))+1)] = map[string]any{"setting": k}
		if approvals == 0 {
			return 201, map[string]any{"job_id": id, "state": "queued"}
		}
		return 202, svcApproval(id, "db."+k+".set", key)
	}
	exists := func(f *fakeAPI, r req) (string, bool) {
		key := r.P["env"] + "/" + r.P["db"]
		_, ok := f.coll("svc_databases")[key]
		return key, ok
	}
	f.handle("getDatabaseBackupReplicas", func(f *fakeAPI, r req) (int, any) {
		key, ok := exists(f, r)
		if !ok {
			return notFound()
		}
		s := setting(f, key)
		list := []any{}
		for _, id := range s["replicas"].([]any) {
			list = append(list, map[string]any{"storage_id": id, "status": "ok"})
		}
		return 200, map[string]any{"replicas": list, "pending": pending(s, "replicas"), "replicas_error": nil}
	})
	f.handle("setDatabaseBackupReplicas", func(f *fakeAPI, r req) (int, any) {
		key, ok := exists(f, r)
		if !ok {
			return notFound()
		}
		s := setting(f, key)
		want := r.Body["replicas"].([]any)
		return held(f, s, "replicas", key, 1, func() { s["replicas"] = want })
	})
	f.handle("getDatabaseRetention", func(f *fakeAPI, r req) (int, any) {
		key, ok := exists(f, r)
		if !ok {
			return notFound()
		}
		s := setting(f, key)
		out := map[string]any{"pending": pending(s, "retention"), "pitr": true, "capable": true}
		for k, v := range s["retention"].(map[string]any) {
			out[k] = v
		}
		return 200, out
	})
	f.handle("setDatabaseRetention", func(f *fakeAPI, r req) (int, any) {
		key, ok := exists(f, r)
		if !ok {
			return notFound()
		}
		s := setting(f, key)
		b := r.Body
		return held(f, s, "retention", key, 1, func() {
			switch b["mode"] {
			case "default":
				s["retention"] = map[string]any{"mode": "custom", "source": "default", "keep_days": 14, "keep_full": 7}
			case "off":
				s["retention"] = map[string]any{"mode": "off", "source": "set", "keep_days": nil, "keep_full": nil}
			default:
				s["retention"] = map[string]any{"mode": "custom", "source": "set", "keep_days": b["keep_days"], "keep_full": b["keep_full"]}
			}
		})
	})
	f.handle("getDrillSchedule", func(f *fakeAPI, r req) (int, any) {
		key, ok := exists(f, r)
		if !ok {
			return notFound()
		}
		s := setting(f, key)
		out := map[string]any{"pending": pending(s, "drills"), "minute": 17}
		for k, v := range s["drills"].(map[string]any) {
			out[k] = v
		}
		return 200, out
	})
	f.handle("setDrillSchedule", func(f *fakeAPI, r req) (int, any) {
		key, ok := exists(f, r)
		if !ok {
			return notFound()
		}
		s := setting(f, key)
		b := r.Body
		return held(f, s, "drills", key, 0, func() {
			switch b["schedule"] {
			case "default":
				s["drills"] = map[string]any{"schedule": "weekly", "source": "default", "weekday": 0, "hour": 3}
			case "off":
				s["drills"] = map[string]any{"schedule": "off", "source": "set", "weekday": nil, "hour": nil}
			default:
				s["drills"] = map[string]any{"schedule": "weekly", "source": "set", "weekday": b["weekday"], "hour": b["hour"]}
			}
		})
	})
	f.handle("getDatabaseExternal", func(f *fakeAPI, r req) (int, any) {
		key, ok := exists(f, r)
		if !ok {
			return notFound()
		}
		s := setting(f, key)
		out := map[string]any{"pending": pending(s, "external"), "supported": true, "capable": true, "user": "main_ext"}
		for k, v := range s["external"].(map[string]any) {
			out[k] = v
		}
		return 200, out
	})
	f.handle("setDatabaseExternal", func(f *fakeAPI, r req) (int, any) {
		key, ok := exists(f, r)
		if !ok {
			return notFound()
		}
		s := setting(f, key)
		b := r.Body
		if b["enabled"] == true && b["acknowledged"] != true {
			return 400, map[string]any{"error": "not_acknowledged"}
		}
		f.coll("svc_db_external_bodies")[fmt.Sprint(len(f.coll("svc_db_external_bodies"))+1)] = b
		return held(f, s, "external", key, 1, func() {
			if b["enabled"] != true {
				s["external"] = map[string]any{"enabled": false, "port": nil, "allow_from": []any{}, "access": nil}
				return
			}
			from := []string{}
			for _, c := range b["allow_from"].([]any) {
				from = append(from, c.(string))
			}
			sort.Strings(from) // the server's own order
			list := []any{}
			for _, c := range from {
				list = append(list, c)
			}
			s["external"] = map[string]any{"enabled": true, "port": b["port"], "allow_from": list, "access": b["access"]}
		})
	})
}

func svcDatabaseSettingsConfig(f *fakeAPI, settings string) string {
	return f.providerConfig() + fmt.Sprintf("resource \"unrent_database\" \"main\" {\n  environment = \"production\"\n  name = \"main\"\n  server_id = %q\n  version = \"17\"\n%s}\n", svcAgent, settings)
}

func svcPuts(f *fakeAPI, setting string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.coll("svc_db_puts") {
		if p["setting"] == setting {
			n++
		}
	}
	return n
}

func TestDatabaseSettingsLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeDatabases(f)
	svcFakeDatabaseUpdate(f)
	svcFakeDatabaseSettings(f)
	const res, key = "unrent_database.main", "production/main"
	all := `  backup_replicas = ["offsite", "box"]
  retention       = { mode = "custom", keep_days = 30, keep_full = 10 }
  drill_schedule  = { schedule = "weekly", weekday = 2, hour = 4 }
  external_access = { enabled = true, port = 15432, allow_from = ["203.0.113.0/24", "198.51.100.7/32"], access = "read_only" }
`
	changed := `  backup_replicas = []
  retention       = { mode = "off" }
  drill_schedule  = { schedule = "default" }
  external_access = { enabled = false }
`
	puts := func(want map[string]int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			for k, n := range want {
				if got := svcPuts(f, k); got != n {
					t.Errorf("%s changes sent: %d, want %d", k, got, n)
				}
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			// What the API would refuse is said at plan time.
			{Config: svcDatabaseSettingsConfig(f, `  retention = { mode = "custom" }`+"\n"), ExpectError: regexp.MustCompile(`needs keep_days and keep_full`)},
			{Config: svcDatabaseSettingsConfig(f, `  drill_schedule = { schedule = "off", hour = 3 }`+"\n"), ExpectError: regexp.MustCompile(`belong to schedule = "weekly" only`)},
			{Config: svcDatabaseSettingsConfig(f, `  external_access = { enabled = true, port = 15432, allow_from = ["203.0.113.9/24"], access = "read_only" }`+"\n"), ExpectError: regexp.MustCompile(`write 203.0.113.0/24`)},
			{Config: svcDatabaseSettingsConfig(f, `  external_access = { enabled = false, port = 15432 }`+"\n"), ExpectError: regexp.MustCompile(`enabled = false closes it`)},
			// Created with every setting: each sent once after the database exists, the held ones waited for.
			{
				Config: svcDatabaseSettingsConfig(f, all),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "backup_replicas.#", "2"),
					resource.TestCheckResourceAttr(res, "retention.mode", "custom"),
					resource.TestCheckResourceAttr(res, "retention.keep_days", "30"),
					resource.TestCheckResourceAttr(res, "drill_schedule.weekday", "2"),
					resource.TestCheckResourceAttr(res, "external_access.port", "15432"),
					resource.TestCheckResourceAttr(res, "external_access.allow_from.#", "2"),
					puts(map[string]int{"replicas": 1, "retention": 1, "drills": 1, "external": 1}),
					func(s *terraform.State) error {
						b, _ := f.get("svc_db_external_bodies", "1")
						if b["acknowledged"] != true || b["everyone_acknowledged"] != nil {
							t.Errorf("external access body: %v", b)
						}
						for _, j := range svcJobsOfKind(f, "database.retention") {
							if j["polls"].(int) < 2 {
								t.Errorf("the held retention change was not waited for: %v", j)
							}
						}
						for k, v := range s.RootModule().Resources[res].Primary.Attributes {
							if strings.Contains(strings.ToLower(k), "password") || strings.Contains(v, "BEGIN") {
								t.Errorf("state holds %s = %q", k, v)
							}
						}
						return nil
					},
				),
			},
			// Unchanged: nothing is sent again (the plan was empty after the create too).
			{Config: svcDatabaseSettingsConfig(f, all), Check: puts(map[string]int{"replicas": 1, "retention": 1, "drills": 1, "external": 1})},
			// Changed in the console: the next plan puts it back.
			{
				PreConfig: func() {
					f.mu.Lock()
					f.coll("svc_db_settings")[key]["retention"] = map[string]any{"mode": "off", "source": "set", "keep_days": nil, "keep_full": nil}
					f.mu.Unlock()
				},
				Config: svcDatabaseSettingsConfig(f, all),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "retention.mode", "custom"),
					puts(map[string]int{"replicas": 1, "retention": 2, "drills": 1, "external": 1}),
				),
			},
			// A change already waiting (asked in the console, or by an earlier run whose approval timed out) is waited
			// for, not asked again.
			{
				PreConfig: func() {
					f.mu.Lock()
					s := f.coll("svc_db_settings")[key]
					id := svcJob(f, "database.drills", 1, func(*fakeAPI) {
						s["drills"] = map[string]any{"schedule": "weekly", "source": "set", "weekday": 5, "hour": 1}
						delete(s["pending"].(map[string]any), "drills")
					})
					s["pending"].(map[string]any)["drills"] = id
					f.mu.Unlock()
				},
				Config: svcDatabaseSettingsConfig(f, strings.Replace(all, "weekday = 2, hour = 4", "weekday = 5, hour = 1", 1)),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "drill_schedule.weekday", "5"),
					puts(map[string]int{"drills": 1}),
				),
			},
			// Changed in place: replicas off, keep every backup, the default drill slot, external access closed.
			{
				Config: svcDatabaseSettingsConfig(f, changed),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "backup_replicas.#", "0"),
					resource.TestCheckResourceAttr(res, "retention.mode", "off"),
					resource.TestCheckNoResourceAttr(res, "retention.keep_days"),
					resource.TestCheckResourceAttr(res, "drill_schedule.schedule", "default"),
					resource.TestCheckResourceAttr(res, "external_access.enabled", "false"),
					puts(map[string]int{"replicas": 2, "retention": 3, "drills": 2, "external": 2}),
					func(*terraform.State) error {
						if b, _ := f.get("svc_db_external_bodies", "2"); len(b) != 1 || b["enabled"] != false {
							t.Errorf("closing sends enabled: false only: %v", b)
						}
						if c, d := svcCalls(f, "createDatabase"), svcCalls(f, "dropDatabase"); c != 1 || d != 0 {
							t.Errorf("settings changes replaced the database: createDatabase %d, dropDatabase %d", c, d)
						}
						return nil
					},
				),
			},
			// Left out of the configuration: no longer managed, nothing is sent.
			{
				Config: svcDatabaseSettingsConfig(f, ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr(res, "retention.mode"),
					puts(map[string]int{"replicas": 2, "retention": 3, "drills": 2, "external": 2}),
				),
			},
			{ResourceName: res, ImportState: true, ImportStateId: key, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"final_backup", "keep_days"}, Config: svcDatabaseSettingsConfig(f, "")},
		},
	})
}
