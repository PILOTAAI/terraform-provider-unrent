package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

var haAgents = []string{"agt_fake00000000000001", "agt_fake00000000000002", "agt_fake00000000000003"}

// haFake: a cluster's create is a held policy grant (202, waits one poll for its approval) after which the members
// run; synchronous mode is a job; links set variables; the drop is held with one job per member server and the cluster
// is gone once the last one is done. applyEnv answers a finished deployment.
func haFake(f *fakeAPI) {
	svcFakeJobs(f)
	svcFakeDeployments(f)
	f.handle("applyEnv", func(f *fakeAPI, r req) (int, any) {
		return 201, map[string]any{"deployment": svcDeployment(f)}
	})
	f.handle("createHaCluster", func(f *fakeAPI, r req) (int, any) {
		key := fmt.Sprint(r.Body["env"], "/", r.Body["name"])
		if _, ok := f.coll("ha")[key]; ok {
			return 409, map[string]any{"error": "a database of that name exists"}
		}
		agents, _ := r.Body["agents"].([]any)
		if len(agents) != 3 || r.Body["storage_id"] == "local" {
			return 400, map[string]any{"error": "agents: three different servers"}
		}
		members := []any{}
		for i, a := range agents {
			members = append(members, map[string]any{"index": i + 1, "agent": a})
		}
		version, memory := "18", any(1024)
		if v, ok := r.Body["version"]; ok {
			version = v.(string)
		}
		if v, ok := r.Body["memory_mb"]; ok {
			memory = v
		}
		c := map[string]any{"env": r.Body["env"], "name": r.Body["name"], "version": version, "memory_mb": memory, "storage_id": r.Body["storage_id"], "synchronous": r.Body["synchronous"] == true,
			"state": "granting", "error": nil, "members": members, "status": map[string]any{}, "host": r.Body["name"], "port": 5432, "encrypted": false, "leader": nil, "timeline": nil,
			"member_status": []any{}, "connection": map[string]any{}, "links": []any{}, "history": []any{}, "operation": nil, "lag_alert_bytes": 16777216}
		if disk, ok := r.Body["disk_gb"]; ok {
			c["disk_gb"] = disk
		}
		f.coll("ha")[key] = c
		job := svcJob(f, "policy.db.ha.grant", 1, func(*fakeAPI) { c["state"] = "running"; c["leader"] = "m1" })
		a := svcApproval(job, "policy.db.ha.grant", key)
		a["class"] = "policy"
		return 202, a
	})
	f.handle("getHaCluster", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("ha")[r.P["env"]+"/"+r.P["db"]]
		if !ok {
			return notFound()
		}
		return 200, c
	})
	f.handle("setHaSync", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("ha")[r.P["env"]+"/"+r.P["db"]]
		if !ok {
			return notFound()
		}
		want := r.Body["synchronous"]
		return 201, map[string]any{"job_id": svcJob(f, "db.ha.sync", 0, func(*fakeAPI) { c["synchronous"] = want }), "state": "queued"}
	})
	f.handle("growHaMemory", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		c, ok := f.coll("ha")[key]
		if !ok {
			return notFound()
		}
		if r.Body["confirm"] != r.P["db"] {
			return 400, map[string]any{"error": "confirm the cluster name"}
		}
		store := f.coll("ha_growth")
		if store[key] == nil {
			store[key] = map[string]any{"steps": 0}
		}
		state := store[key]
		job := svcJob(f, "db.ha.memory.grow", 1, func(*fakeAPI) {
			steps := state["steps"].(int) + 1
			state["steps"] = steps
			if steps == len(haAgents) {
				c["memory_mb"] = r.Body["memory_mb"]
			}
		})
		return 202, svcApproval(job, "db.ha.memory.grow", key)
	})
	f.handle("growHaStorage", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		c, ok := f.coll("ha")[key]
		if !ok {
			return notFound()
		}
		if r.Body["confirm"] != r.P["db"] {
			return 400, map[string]any{"error": "confirm the cluster name"}
		}
		store := f.coll("ha_disk_growth")
		if store[key] == nil {
			store[key] = map[string]any{"steps": 0}
		}
		state := store[key]
		job := svcJob(f, "db.ha.storage.grow", 1, func(*fakeAPI) {
			steps := state["steps"].(int) + 1
			state["steps"] = steps
			if steps == len(haAgents) {
				c["disk_gb"] = r.Body["disk_gb"]
			}
		})
		return 202, svcApproval(job, "db.ha.storage.grow", key)
	})
	f.handle("dropHaCluster", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["db"]
		c, ok := f.coll("ha")[key]
		if !ok {
			return notFound()
		}
		if r.Body["confirm"] != r.P["db"] {
			return 400, map[string]any{"error": "type the database name to confirm"}
		}
		c["links"], c["state"] = []any{}, "dropping"
		jobs := []any{}
		ids := []string{}
		for i, ag := range haAgents {
			last := i == len(haAgents)-1
			id := svcJob(f, "db.ha.drop", 0, func(f *fakeAPI) {
				if last {
					delete(f.coll("ha"), key)
				}
			})
			ids = append(ids, id)
			jobs = append(jobs, map[string]any{"job_id": id, "agent_id": ag, "kind": "db.ha.drop", "state": "pending_approval"})
		}
		f.coll("ha_drops")[key] = map[string]any{"jobs": strings.Join(ids, ",")}
		a := svcApproval(ids[0], "db.ha.drop", key)
		a["jobs"] = jobs
		return 202, a
	})
	f.handle("linkHaCluster", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("ha")[r.P["env"]+"/"+r.P["db"]]
		if !ok {
			return notFound()
		}
		if c["state"] != "running" {
			return 409, map[string]any{"error": "the cluster is not running"}
		}
		names := []any{"DATABASE_URL", "PGDATABASE", "PGHOST", "PGPASSWORD", "PGPORT", "PGUSER"}
		c["links"] = append(c["links"].([]any), map[string]any{"service": r.Body["service"], "agent_id": haAgents[1], "names": names, "created_at": 1})
		return 201, map[string]any{"linked": map[string]any{"database": r.P["db"], "service": r.Body["service"], "names": names}}
	})
	f.handle("unlinkHaCluster", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("ha")[r.P["env"]+"/"+r.P["db"]]
		if !ok {
			return notFound()
		}
		links, found := []any{}, false
		for _, l := range c["links"].([]any) {
			if l.(map[string]any)["service"] == r.P["name"] {
				found = true
				continue
			}
			links = append(links, l)
		}
		if !found {
			return 404, map[string]any{"error": "not linked"}
		}
		c["links"] = links
		return 200, map[string]any{"unlinked": map[string]any{"database": r.P["db"], "service": r.P["name"]}}
	})
}

func haConfig(f *fakeAPI, servers []string, extra string) string {
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_postgres_ha" "orders" {
  environment = "production"
  name        = "orders"
  server_ids  = [%q, %q, %q]
  storage_id  = "offsite"
%s}

resource "unrent_postgres_ha_link" "api" {
  environment = "production"
  cluster     = unrent_postgres_ha.orders.name
  service     = "api"
}
`, servers[0], servers[1], servers[2], extra)
}

func TestPostgresHALifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	haFake(f)
	const res, link, key = "unrent_postgres_ha.orders", "unrent_postgres_ha_link.api", "production/orders"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if c, ok := f.get("ha", key); ok {
				t.Errorf("destroy left the cluster: %v", c)
			}
			// The link went first; every member's drop job was followed after the approval.
			if u := svcCalls(f, "unlinkHaCluster"); u != 1 {
				t.Errorf("unlinkHaCluster calls: %d, want 1", u)
			}
			drops := svcJobsOfKind(f, "db.ha.drop")
			if len(drops) != 3 {
				t.Errorf("drop jobs: %d, want 3", len(drops))
			}
			for _, j := range drops {
				if j["polls"].(int) < 1 {
					t.Errorf("drop job %v was not waited for", j["job_id"])
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: haConfig(f, haAgents, ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", key),
					resource.TestCheckResourceAttr(res, "state", "running"),
					resource.TestCheckResourceAttr(res, "version", "18"),
					resource.TestCheckResourceAttr(res, "memory_mb", "1024"),
					resource.TestCheckResourceAttr(res, "synchronous", "false"),
					resource.TestCheckResourceAttr(res, "server_ids.2", haAgents[2]),
					resource.TestCheckResourceAttr(res, "host", "orders"),
					resource.TestCheckResourceAttr(res, "port", "5432"),
					resource.TestCheckResourceAttr(link, "id", "production/orders/api"),
					resource.TestCheckResourceAttr(link, "names.#", "6"),
					func(s *terraform.State) error {
						// The held grant was waited for (pending_approval once, then approved by a person).
						if js := svcJobsOfKind(f, "policy.db.ha.grant"); len(js) != 1 || js[0]["polls"].(int) < 2 {
							t.Errorf("the grant was not waited for: %v", js)
						}
						if a := svcCalls(f, "applyEnv"); a != 1 {
							t.Errorf("applyEnv calls: %d, want 1", a)
						}
						for _, r := range s.RootModule().Resources {
							for k, v := range r.Primary.Attributes {
								if strings.Contains(v, "BEGIN AGE") {
									t.Errorf("state attribute %s holds ciphertext", k)
								}
							}
						}
						return nil
					},
				),
			},
			// Synchronous mode changes in place: one job, nothing created or dropped.
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					f.coll("ha")[key]["routers"] = map[string]any{"stage": "running", "job_id": "job_01M8VPJWEQX5WNRYETT4F740T2", "job_state": "pending_approval"}
				},
				Config: haConfig(f, haAgents, "  synchronous = true\n"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "synchronous", "true"),
					resource.TestCheckResourceAttr(res, "router_repair_stage", "running"),
					resource.TestCheckResourceAttr(res, "router_repair_job_id", "job_01M8VPJWEQX5WNRYETT4F740T2"),
					resource.TestCheckResourceAttr(res, "router_repair_job_state", "pending_approval"),
					func(*terraform.State) error {
						if c, d, s := svcCalls(f, "createHaCluster"), svcCalls(f, "dropHaCluster"), svcCalls(f, "setHaSync"); c != 1 || d != 0 || s != 1 {
							t.Errorf("synchronous change: createHaCluster %d, dropHaCluster %d, setHaSync %d", c, d, s)
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: haConfig(f, haAgents, "  synchronous = true\n")},
			{ResourceName: link, ImportState: true, ImportStateVerify: true, Config: haConfig(f, haAgents, "  synchronous = true\n")},
			// A smaller limit, server changes and version changes are refused at plan time.
			{Config: haConfig(f, haAgents, "  synchronous = true\n  memory_mb = 512\n"), ExpectError: regexp.MustCompile(`HA memory can only increase`)},
			{Config: haConfig(f, haAgents, "  synchronous = true\n  version = \"17\"\n"), ExpectError: regexp.MustCompile(`Changing version of an existing cluster`)},
			{Config: haConfig(f, []string{haAgents[0], haAgents[2], haAgents[1]}, "  synchronous = true\n"), ExpectError: regexp.MustCompile(`Changing server_ids of an existing cluster`)},
			// Plan-time checks: three different servers, never local storage.
			{Config: haConfig(f, []string{haAgents[0], haAgents[0], haAgents[1]}, "  synchronous = true\n"), ExpectError: regexp.MustCompile(`Duplicate List Value`)},
			{
				Config: haConfig(f, haAgents, "  synchronous = true\n  memory_mb = 2048\n"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "memory_mb", "2048"),
					func(*terraform.State) error {
						if c, d, g := svcCalls(f, "createHaCluster"), svcCalls(f, "dropHaCluster"), svcCalls(f, "growHaMemory"); c != 1 || d != 0 || g != 3 {
							return fmt.Errorf("memory increase: create %d, drop %d, grow %d", c, d, g)
						}
						return nil
					},
				),
			},
			// Unlinked in the console: the plan links it again.
			{
				PreConfig: func() {
					c, _ := f.get("ha", key)
					f.mu.Lock()
					c["links"] = []any{}
					f.mu.Unlock()
				},
				Config: haConfig(f, haAgents, "  synchronous = true\n"),
				Check: func(*terraform.State) error {
					if l := svcCalls(f, "linkHaCluster"); l != 2 {
						t.Errorf("linkHaCluster calls: %d, want 2", l)
					}
					return nil
				},
			},
		},
	})
}

func TestPostgresHAStorageLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	haFake(f)
	const addr = "unrent_postgres_ha.orders"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: haConfig(f, haAgents, "  disk_gb = 4\n"),
				Check:  resource.TestCheckResourceAttr(addr, "disk_gb", "4"),
			},
			{
				Config: haConfig(f, haAgents, "  disk_gb = 8\n"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "disk_gb", "8"),
					func(*terraform.State) error {
						if c, d, g := svcCalls(f, "createHaCluster"), svcCalls(f, "dropHaCluster"), svcCalls(f, "growHaStorage"); c != 1 || d != 0 || g != 3 {
							return fmt.Errorf("storage increase: create %d, drop %d, grow %d", c, d, g)
						}
						return nil
					},
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, Config: haConfig(f, haAgents, "  disk_gb = 8\n")},
			{Config: haConfig(f, haAgents, "  disk_gb = 4\n"), ExpectError: regexp.MustCompile(`Encrypted storage can only grow`)},
		},
	})
}

func TestPostgresHAApprovalTimeoutKeepsTheClusterInState(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	haFake(f)
	// The grant is never approved: the apply fails with the approval page, and the cluster it asked for is tracked
	// (tainted), so the next apply does not ask for a second one.
	f.handle("createHaCluster", func(f *fakeAPI, r req) (int, any) {
		key := fmt.Sprint(r.Body["env"], "/", r.Body["name"])
		f.coll("ha")[key] = map[string]any{"env": r.Body["env"], "name": r.Body["name"], "version": "18", "memory_mb": 1024, "storage_id": r.Body["storage_id"], "synchronous": false,
			"state": "granting", "members": []any{map[string]any{"index": 1, "agent": haAgents[0]}, map[string]any{"index": 2, "agent": haAgents[1]}, map[string]any{"index": 3, "agent": haAgents[2]}}, "host": r.Body["name"], "port": 5432, "links": []any{}}
		job := svcJob(f, "policy.db.ha.grant", 1000, nil)
		a := svcApproval(job, "policy.db.ha.grant", key)
		a["class"] = "policy"
		return 202, a
	})
	res := fmt.Sprintf(`resource "unrent_postgres_ha" "orders" {
  environment = "production"
  name        = "orders"
  server_ids  = [%q, %q, %q]
  storage_id  = "offsite"
}
`, haAgents[0], haAgents[1], haAgents[2])
	noWait := strings.Replace(f.providerConfig(), `approval_timeout = "5s"`, `approval_timeout = "0s"`, 1) + res
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: noWait, ExpectError: regexp.MustCompile(`Approval required: The cluster was not created`)},
			{
				// (with the usual approval_timeout, so the destroy at the end waits for the fake's approvals)
				Config:   f.providerConfig() + res,
				PlanOnly: true,
				// Tainted: the plan replaces it (a new grant after the drop), never a second cluster beside it.
				ExpectNonEmptyPlan: true,
			},
		},
		CheckDestroy: func(*terraform.State) error { return nil },
	})
	if c := svcCalls(f, "createHaCluster"); c != 1 {
		t.Errorf("createHaCluster calls: %d, want 1", c)
	}
}
