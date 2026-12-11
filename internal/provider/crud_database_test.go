package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// svcDatabase is a database as getDatabase answers it.
func svcDatabase(env, name, engine, version string, memory any, storage string) map[string]any {
	return map[string]any{"env": env, "name": name, "agent_id": svcAgent, "engine": engine, "version": version, "memory_mb": memory, "state": "running", "error": nil,
		"storage": map[string]any{"id": storage},
		"connection": map[string]any{
			"plain":        map[string]any{"DB_HOST": name + ".internal", "DB_PORT": "5432", "DB_NAME": name, "DB_USER": name},
			"secret_names": []any{"DB_PASSWORD"},
		},
		"links": []any{}}
}

// svcFakeDatabases: create (a job; the database is creating until it is done), get, link/unlink, and a drop that
// is held for approval (202, two jobs: final backup and drop); the database goes once the drop job is done.
func svcFakeDatabases(f *fakeAPI) {
	svcFakeJobs(f)
	f.handle("createDatabase", func(f *fakeAPI, r req) (int, any) {
		key := fmt.Sprint(r.Body["env"], "/", r.Body["name"])
		if _, ok := f.coll("svc_databases")[key]; ok {
			return 409, map[string]any{"error": "conflict"}
		}
		version, memory := "17", any(1024)
		if v, ok := r.Body["version"]; ok {
			version = v.(string)
		}
		if v, ok := r.Body["memory_mb"]; ok {
			memory = v
		}
		d := svcDatabase(r.Body["env"].(string), r.Body["name"].(string), r.Body["engine"].(string), version, memory, r.Body["storage_id"].(string))
		d["agent_id"] = r.Body["agent_id"]
		d["state"] = "creating"
		f.coll("svc_databases")[key] = d
		return 202, map[string]any{"job_id": svcJob(f, "database.create", 0, func(*fakeAPI) { d["state"] = "running" })}
	})
	f.handle("getDatabase", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("svc_databases")[r.P["env"]+"/"+r.P["db"]]
		if !ok {
			return notFound()
		}
		return 200, d
	})
	f.handle("dropDatabase", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		if _, ok := f.coll("svc_databases")[key]; !ok {
			return notFound()
		}
		if r.Body["confirm"] != r.P["db"] {
			return 400, map[string]any{"error": "confirm_mismatch"}
		}
		f.coll("svc_drops")[key] = r.Body
		backup := svcJob(f, "database.backup", 0, nil)
		drop := svcJob(f, "database.drop", 0, func(f *fakeAPI) { delete(f.coll("svc_databases"), key) })
		a := svcApproval(backup, "database.drop", key)
		a["jobs"] = []any{map[string]any{"job_id": backup, "agent_id": svcAgent}, map[string]any{"job_id": drop, "agent_id": svcAgent}}
		return 202, a
	})
	f.handle("linkDatabase", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("svc_databases")[r.P["env"]+"/"+r.P["db"]]
		if !ok {
			return notFound()
		}
		d["links"] = append(d["links"].([]any), r.Body["service"])
		return 201, map[string]any{"linked": map[string]any{"names": []any{"DB_HOST", "DB_NAME", "DB_PASSWORD", "DB_PORT", "DB_USER"}}}
	})
	f.handle("unlinkDatabase", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("svc_databases")[r.P["env"]+"/"+r.P["db"]]
		if !ok {
			return notFound()
		}
		links := []any{}
		found := false
		for _, l := range d["links"].([]any) {
			if l == r.P["name"] {
				found = true
				continue
			}
			links = append(links, l)
		}
		if !found {
			return notFound()
		}
		d["links"] = links
		return 200, map[string]any{"unlinked": r.P["name"]}
	})
	// docs/postgres.md §12.1, docs/data-engines.md §8.1: GET/PUT …/options (src/db-options/do.ts): requested from the
	// create's body, installed once its job ran (a drop or add job completes at once here).
	f.handle("getDatabaseOptions", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		d, ok := f.coll("svc_databases")[key]
		if !ok {
			return notFound()
		}
		return 200, svcOptions(f, key, d)
	})
	f.handle("setDatabaseOptions", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		d, ok := f.coll("svc_databases")[key]
		if !ok {
			return notFound()
		}
		f.coll("svc_option_puts")[fmt.Sprint(len(f.coll("svc_option_puts")))] = r.Body
		// The raw options (extensions, cache), never the view svcOptions answers with.
		o := svcRawOptions(f, key, d)
		f.coll("svc_options")[key] = o
		if v, ok := r.Body["extensions"]; ok {
			o["extensions"] = v
		}
		if v, ok := r.Body["cache"].(map[string]any); ok {
			c, _ := o["cache"].(map[string]any)
			for k, x := range v {
				c[k] = x
			}
		}
		return 201, map[string]any{"jobs": []any{map[string]any{"kind": "db.extension.add", "job_id": svcJob(f, "database.options", 0, nil)}}}
	})
}

// svcOptions is the fake's GET …/options for database key (the create body's options until a PUT changes them).
func svcOptions(f *fakeAPI, key string, d map[string]any) map[string]any {
	o := svcRawOptions(f, key, d)
	engine := fmt.Sprint(d["engine"])
	installed := []any{}
	for _, e := range o["extensions"].([]any) {
		installed = append(installed, map[string]any{"name": e, "version": "1.0"})
	}
	var cache any
	if engine == "valkey" || engine == "redis" {
		cache = o["cache"]
	}
	return map[string]any{"engine": engine, "requested": map[string]any{"extensions": o["extensions"], "cache": cache},
		"installed": map[string]any{"extensions": installed, "cache": cache}, "pending": []any{}, "capable": true}
}

// svcRawOptions is what the fake keeps for database key: {extensions, cache}, from the create's body until a PUT
// changes them.
func svcRawOptions(f *fakeAPI, key string, d map[string]any) map[string]any {
	o := f.coll("svc_options")[key]
	if o == nil {
		body, _ := f.coll("db_bodies")[fmt.Sprint(d["name"])]
		ext := []any{}
		if v, ok := body["extensions"].([]any); ok {
			ext = v
		}
		cache := map[string]any{"persistence": "aof+rdb", "maxmemory_policy": "noeviction"}
		if v, ok := body["cache"].(map[string]any); ok {
			for k, x := range v {
				cache[k] = x
			}
		}
		o = map[string]any{"extensions": ext, "cache": cache}
	}
	return o
}

func svcDatabaseConfig(f *fakeAPI, extra string) string {
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_database" "main" {
  environment = "production"
  name        = "main"
  server_id   = %q
  version     = "17"
%s}
`, svcAgent, extra)
}

func TestDatabaseLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeDatabases(f)
	svcFakeDatabaseUpdate(f)
	const res, key = "unrent_database.main", "production/main"
	waive := "  final_backup = \"waive\"\n  keep_days    = 14\n"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if d, ok := f.get("svc_databases", key); ok {
				t.Errorf("destroy left the database: %v", d)
			}
			// Destroy drops with what the configuration said last (waive, 14 days), after the approval.
			b, _ := f.get("svc_drops", key)
			if b["final_backup"] != "waive" || b["keep_days"] != float64(14) || b["waiver"] != "drop main without a final backup" || b["confirm"] != "main" {
				t.Errorf("dropDatabase body: %v", b)
			}
			for _, j := range append(svcJobsOfKind(f, "database.backup"), svcJobsOfKind(f, "database.drop")...) {
				if j["polls"].(int) < 1 {
					t.Errorf("job %v of the drop was not waited for", j["job_id"])
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: svcDatabaseConfig(f, ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", key),
					resource.TestCheckResourceAttr(res, "engine", "postgres"),
					resource.TestCheckResourceAttr(res, "version", "17"),
					resource.TestCheckResourceAttr(res, "memory_mb", "1024"),
					resource.TestCheckResourceAttr(res, "storage_id", "local"),
					resource.TestCheckResourceAttr(res, "state", "running"),
					resource.TestCheckResourceAttr(res, "final_backup", "take"),
					resource.TestCheckResourceAttr(res, "connection_values.DB_HOST", "main.internal"),
					resource.TestCheckResourceAttr(res, "secret_names.0", "DB_PASSWORD"),
					func(*terraform.State) error {
						if js := svcJobsOfKind(f, "database.create"); len(js) != 1 || js[0]["polls"].(int) < 1 {
							t.Errorf("the create job was not waited for: %v", js)
						}
						return nil
					},
				),
			},
			// What happens on destroy changes in place (nothing is sent).
			{
				Config: svcDatabaseConfig(f, waive),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", key),
					resource.TestCheckResourceAttr(res, "final_backup", "waive"),
					resource.TestCheckResourceAttr(res, "keep_days", "14"),
					func(*terraform.State) error {
						if c, d := svcCalls(f, "createDatabase"), svcCalls(f, "dropDatabase"); c != 1 || d != 0 {
							t.Errorf("final_backup change: createDatabase %d, dropDatabase %d", c, d)
						}
						return nil
					},
				),
			},
			{
				ResourceName: res, ImportState: true, ImportStateVerify: true, Config: svcDatabaseConfig(f, waive),
				// final_backup and keep_days are the configuration's destroy options, not the API's: import gives the defaults.
				ImportStateVerifyIgnore: []string{"final_backup", "keep_days"},
			},
			// Memory changes in place through a backed-up, rollback-safe resize (never a replacement that drops data).
			{Config: svcDatabaseConfig(f, waive+"  memory_mb = 2048\n"), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(res, "memory_mb", "2048"),
				func(*terraform.State) error {
					if js := svcJobsOfKind(f, "database.resize"); len(js) != 1 || js[0]["polls"].(int) < 1 {
						t.Errorf("the resize job was not waited for: %v", js)
					}
					return nil
				},
			)},
			{Config: svcDatabaseVersion(f, "16", waive), ExpectError: regexp.MustCompile(`an upgrade goes to a newer Postgres\s+major only`)},
			// P22 B: a Postgres major upgrade in place: a rehearsal, then a promote held for a passkey (waited for).
			{
				Config: svcDatabaseVersion(f, "18", waive),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", key),
					resource.TestCheckResourceAttr(res, "version", "18"),
					func(*terraform.State) error {
						if c, d, u := svcCalls(f, "createDatabase"), svcCalls(f, "dropDatabase"), svcCalls(f, "updateDatabase"); c != 1 || d != 0 || u != 3 {
							t.Errorf("upgrade: createDatabase %d, dropDatabase %d, updateDatabase %d (want 1, 0, 3)", c, d, u)
						}
						if b, _ := f.get("svc_db_patches", "3"); b["version"] != "18" || b["keep_days"] != float64(14) {
							t.Errorf("the promote step's body: %v", b)
						}
						for _, kind := range []string{"database.rehearse", "database.promote"} {
							if js := svcJobsOfKind(f, kind); len(js) != 1 || js[0]["polls"].(int) < 1 {
								t.Errorf("%s was not waited for: %v", kind, js)
							}
						}
						return nil
					},
				),
			},
			// The backups move to another target in place: a policy job, held for passkeys.
			{
				Config: svcDatabaseVersion(f, "18", waive+"  storage_id = \"offsite\"\n"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "storage_id", "offsite"),
					func(*terraform.State) error {
						if u := svcCalls(f, "updateDatabase"); u != 4 {
							t.Errorf("updateDatabase calls: %d, want 4", u)
						}
						return nil
					},
				),
			},
			// Upgraded in the console: the pinned older version is a downgrade, refused until the configuration names it.
			{
				PreConfig: func() {
					d, _ := f.get("svc_databases", key)
					f.mu.Lock()
					d["version"] = "19"
					f.mu.Unlock()
				},
				Config:      svcDatabaseVersion(f, "18", waive+"  storage_id = \"offsite\"\n"),
				ExpectError: regexp.MustCompile(`an upgrade goes to a newer Postgres\s+major only`),
			},
			// Dropped in the console: the plan creates it again.
			{
				PreConfig: func() {
					f.mu.Lock()
					delete(f.coll("svc_databases"), key)
					f.mu.Unlock()
				},
				Config: svcDatabaseVersion(f, "18", waive),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "version", "18"),
					func(*terraform.State) error {
						if d, ok := f.get("svc_databases", key); !ok || d["version"] != "18" || d["state"] != "running" {
							t.Errorf("the dropped database was not created again: %v", d)
						}
						if c := svcCalls(f, "createDatabase"); c != 2 {
							t.Errorf("createDatabase calls: %d, want 2", c)
						}
						return nil
					},
				),
			},
		},
	})
}

func svcDatabaseVersion(f *fakeAPI, version, extra string) string {
	return f.providerConfig() + fmt.Sprintf("resource \"unrent_database\" \"main\" {\n  environment = \"production\"\n  name = \"main\"\n  server_id = %q\n  version = %q\n%s}\n", svcAgent, version, extra)
}

// svcFakeDatabaseUpdate: PATCH databases as the API answers it, one step per call: a version change rehearses (a job)
// and then promotes (held for a passkey); a storage move is held too.
func svcFakeDatabaseUpdate(f *fakeAPI) {
	f.handle("updateDatabase", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		d, ok := f.coll("svc_databases")[key]
		if !ok {
			return notFound()
		}
		f.coll("svc_db_patches")[fmt.Sprint(len(f.coll("svc_db_patches"))+1)] = r.Body
		var steps, jobs []any
		held := ""
		if v, ok := r.Body["version"].(string); ok {
			if d["engine"] != "postgres" {
				return 409, map[string]any{"error": "version_not_changeable"}
			}
			if f.coll("svc_db_upgrades")[key] == nil {
				id := svcJob(f, "database.rehearse", 0, func(f *fakeAPI) { f.coll("svc_db_upgrades")[key] = map[string]any{"to": v} })
				steps, jobs = append(steps, map[string]any{"field": "version", "step": "rehearse", "job_id": id}), append(jobs, map[string]any{"job_id": id})
			} else {
				id := svcJob(f, "database.promote", 1, func(f *fakeAPI) { d["version"] = v; delete(f.coll("svc_db_upgrades"), key) })
				steps, jobs, held = append(steps, map[string]any{"field": "version", "step": "promote", "job_id": id}), append(jobs, map[string]any{"job_id": id}), id
			}
		}
		if s, ok := r.Body["storage_id"].(string); ok {
			id := svcJob(f, "database.move", 1, func(*fakeAPI) { d["storage"] = map[string]any{"id": s} })
			steps, jobs = append(steps, map[string]any{"field": "storage_id", "step": "move", "job_id": id}), append(jobs, map[string]any{"job_id": id})
			if held == "" {
				held = id
			}
		}
		if memory, ok := r.Body["memory_mb"].(float64); ok && memory != d["memory_mb"] {
			id := svcJob(f, "database.resize", 0, func(*fakeAPI) { d["memory_mb"] = memory })
			steps, jobs = append(steps, map[string]any{"field": "memory_mb", "step": "resize", "job_id": id}), append(jobs, map[string]any{"job_id": id})
		}
		if held != "" {
			a := svcApproval(held, "db.update", key)
			a["jobs"], a["steps"] = jobs, steps
			return 202, a
		}
		return 201, map[string]any{"steps": steps, "jobs": jobs}
	})
}
