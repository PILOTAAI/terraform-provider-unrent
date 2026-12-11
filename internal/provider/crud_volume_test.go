package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// volFake: a create is a volume.create job (creating until it is done); replicas are a held policy job (202, one poll
// pending its approval) that applies the list when it succeeds. Delete is a held destructive volume.drop job and
// removes the volume only after approval and completion.
func volFake(f *fakeAPI) {
	svcFakeJobs(f)
	f.handle("createVolume", func(f *fakeAPI, r req) (int, any) {
		key := fmt.Sprint(r.Body["env"], "/", r.Body["name"])
		if _, ok := f.coll("vol")[key]; ok {
			return 409, map[string]any{"error": "a volume with this name already exists in this environment"}
		}
		sq, ok := r.Body["sqlite"].([]any)
		if !ok {
			sq = []any{}
		}
		v := map[string]any{"env": r.Body["env"], "name": r.Body["name"], "docker_volume": fmt.Sprint("unrent-", r.Body["env"], "-vol-", r.Body["name"]), "agent_id": r.Body["agent_id"],
			"storage_id": r.Body["storage_id"], "interval_hours": r.Body["interval_hours"], "sqlite": sq, "state": "creating", "error": nil, "created_at": 1,
			"health": map[string]any{"status": "unknown"}, "litestream": nil, "mounted_by": []any{}, "replicas": []any{}, "pending": nil, "replicas_error": nil,
			"drill": nil, "restore": nil, "promote": nil}
		f.coll("vol")[key] = v
		return 201, map[string]any{"job_id": svcJob(f, "volume.create", 0, func(*fakeAPI) { v["state"] = "ready" })}
	})
	f.handle("getVolume", func(f *fakeAPI, r req) (int, any) {
		v, ok := f.coll("vol")[r.P["env"]+"/"+r.P["vol"]]
		if !ok {
			return notFound()
		}
		return 200, v
	})
	f.handle("setVolumeReplicas", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["vol"]
		v, ok := f.coll("vol")[key]
		if !ok {
			return notFound()
		}
		ids, _ := r.Body["replicas"].([]any)
		for _, id := range ids {
			if id == v["storage_id"] {
				return 409, map[string]any{"error": fmt.Sprint(id, " is the primary target already")}
			}
		}
		v["pending"] = map[string]any{"replicas": ids}
		job := svcJob(f, "volume.replicas.set", 1, func(*fakeAPI) {
			list := []any{}
			for _, id := range ids {
				list = append(list, map[string]any{"storage_id": id, "ok": nil, "status": "unknown"})
			}
			v["replicas"], v["pending"] = list, nil
		})
		a := svcApproval(job, "volume.replicas.set", key)
		a["class"] = "policy"
		return 202, a
	})
	f.handle("deleteVolume", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["vol"]
		if _, ok := f.coll("vol")[key]; !ok {
			return notFound()
		}
		if r.Body["confirm"] != r.P["vol"] {
			return 400, map[string]any{"error": "confirm_mismatch"}
		}
		job := svcJob(f, "volume.drop", 1, func(f *fakeAPI) { delete(f.coll("vol"), key) })
		return 202, svcApproval(job, "volume.drop", key)
	})
}

func volConfig(f *fakeAPI, extra string) string {
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_volume" "files" {
  environment    = "production"
  name           = "files"
  server_id      = %q
  storage_id     = "offsite"
  interval_hours = 6
  sqlite         = ["app.db"]
%s}
`, svcAgent, extra)
}

func volReplicas(f *fakeAPI) string {
	v, _ := f.get("vol", "production/files")
	return fmt.Sprint(v["replicas"])
}

func TestVolumeLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	volFake(f)
	const res, key = "unrent_volume.files", "production/files"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if v, ok := f.get("vol", key); ok {
				t.Errorf("destroy kept the volume: %v", v)
			}
			if create, drop := svcCalls(f, "createVolume"), svcCalls(f, "deleteVolume"); create != 1 || drop != 1 {
				t.Errorf("lifecycle calls: createVolume %d, deleteVolume %d; want 1 each", create, drop)
			}
			if js := svcJobsOfKind(f, "volume.drop"); len(js) != 1 || js[0]["polls"].(int) < 2 {
				t.Errorf("the destructive drop was not held for approval and completion: %v", js)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: volConfig(f, "  replicas = [\"local\"]\n"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", key),
					resource.TestCheckResourceAttr(res, "state", "ready"),
					resource.TestCheckResourceAttr(res, "docker_volume", "unrent-production-vol-files"),
					resource.TestCheckResourceAttr(res, "sqlite.0", "app.db"),
					resource.TestCheckResourceAttr(res, "replicas.0", "local"),
					func(*terraform.State) error {
						if js := svcJobsOfKind(f, "volume.create"); len(js) != 1 || js[0]["polls"].(int) < 1 {
							t.Errorf("the create job was not waited for: %v", js)
						}
						// The replicas' policy job was held, and waited for until approved.
						if js := svcJobsOfKind(f, "volume.replicas.set"); len(js) != 1 || js[0]["polls"].(int) < 2 {
							t.Errorf("the replicas job was not waited for: %v", js)
						}
						if r := volReplicas(f); r != "[map[ok:<nil> status:unknown storage_id:local]]" {
							t.Errorf("replicas: %s", r)
						}
						return nil
					},
				),
			},
			// Replicas change in place (a policy job); nothing else is sent.
			{
				Config: volConfig(f, "  replicas = []\n"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "replicas.#", "0"),
					func(*terraform.State) error {
						if c, s := svcCalls(f, "createVolume"), svcCalls(f, "setVolumeReplicas"); c != 1 || s != 2 {
							t.Errorf("replicas change: createVolume %d, setVolumeReplicas %d", c, s)
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: volConfig(f, "  replicas = []\n")},
			// Not managed here once unset: no policy job is asked for.
			{
				Config: volConfig(f, ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr(res, "replicas"),
					func(*terraform.State) error {
						if s := svcCalls(f, "setVolumeReplicas"); s != 2 {
							t.Errorf("setVolumeReplicas calls: %d, want 2", s)
						}
						return nil
					},
				),
			},
			// The server, target, interval and SQLite files are refused at plan time (a replacement could not create it).
			{Config: strings.Replace(volConfig(f, ""), "interval_hours = 6", "interval_hours = 12", 1), ExpectError: regexp.MustCompile(`Changing interval_hours of an existing volume`)},
			{Config: strings.Replace(volConfig(f, ""), `storage_id     = "offsite"`, `storage_id     = "local"`, 1), ExpectError: regexp.MustCompile(`Changing storage_id of an existing volume`)},
			{Config: strings.Replace(volConfig(f, ""), svcAgent, "agt_fake00000000000009", 1), ExpectError: regexp.MustCompile(`Changing server_id of an existing volume`)},
			{Config: strings.Replace(volConfig(f, ""), `["app.db"]`, `["app.db", "jobs.db"]`, 1), ExpectError: regexp.MustCompile(`Changing sqlite of an existing volume`)},
			// Plan-time checks of the Org DO's rules.
			{Config: strings.Replace(volConfig(f, ""), `name           = "files"`, `name           = "files--x"`, 1), ExpectError: regexp.MustCompile(`single dashes`)},
			{Config: volConfig(f, "  replicas = [\"offsite\", \"offsite\"]\n"), ExpectError: regexp.MustCompile(`Duplicate List Value`)},
			// The last step is the configuration destroy runs with.
			{Config: volConfig(f, "")},
		},
	})
}
