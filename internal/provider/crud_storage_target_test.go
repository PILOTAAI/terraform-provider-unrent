package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// orgRecordBodies wraps every handler registered so far so that each request body (as JSON) is kept, prefixed with
// its operation id. Call it after the last f.handle. Read the slice with orgBodies (it is written under f.mu).
func orgRecordBodies(f *fakeAPI) *[]string {
	var bodies []string
	for op, h := range f.handlers {
		f.handlers[op] = func(f *fakeAPI, r req) (int, any) {
			b, _ := json.Marshal(r.Body)
			bodies = append(bodies, op+" "+string(b))
			return h(f, r)
		}
	}
	return &bodies
}

func orgBodies(f *fakeAPI, b *[]string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(*b)
}

func orgCalls(f *fakeAPI) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// orgFakeJobs replaces the harness's getJob: a job answers succeeded with finished true (WaitJobs follows a job until
// it is finished). A job started with orgStartJob runs its effect when it succeeds; with hold set it first answers
// pending_approval once, so the provider really waits for the approval.
func orgFakeJobs(f *fakeAPI) {
	f.handle("getJob", func(f *fakeAPI, r req) (int, any) {
		j, ok := f.coll("orgJobs")[r.P["job"]]
		if !ok {
			return notFound()
		}
		j["polls"] = j["polls"].(int) + 1
		if j["hold"] == true && j["polls"] == 1 {
			return 200, map[string]any{"job_id": r.P["job"], "kind": j["kind"], "state": "pending_approval", "finished": false}
		}
		if fn, ok := j["effect"].(func()); ok {
			fn()
			delete(j, "effect")
		}
		return 200, map[string]any{"job_id": r.P["job"], "kind": j["kind"], "state": "succeeded", "finished": true}
	})
}

// orgStartJob holds a policy job for approval and answers as the API does: 202 approval_required.
func orgStartJob(f *fakeAPI, kind, resource string, hold bool, effect func()) (int, any) {
	id := f.id("job")
	f.coll("orgJobs")[id] = map[string]any{"kind": kind, "polls": 0, "hold": hold, "effect": effect}
	return 202, map[string]any{
		"status": "approval_required", "job_id": id, "kind": kind, "class": "policy", "resource": resource,
		"expires_at": "2026-11-21T00:00:00Z", "digest": "sha256:" + strings.Repeat("ab", 32),
		"approve_url": "https://console.unrent.dev/approve/" + id, "approvals": map[string]any{"required": 1},
		"jobs": []map[string]any{{"job_id": id, "kind": kind, "state": "pending_approval"}},
	}
}

// orgFakeStorageTargets: one enrolled server with an age recipient; put and delete are policy jobs that take effect
// when the (held) job succeeds. The fake opens the sealed keys with the server's identity.
func orgFakeStorageTargets(f *fakeAPI, agent string, id *age.X25519Identity) {
	orgFakeJobs(f)
	f.handle("listStorageTargets", func(f *fakeAPI, r req) (int, any) {
		ts := []map[string]any{}
		for _, t := range f.coll("orgTargets") {
			if t["state"] == "testing" {
				ts = append(ts, maps.Clone(t))
				t["state"], t["usable"] = "ok", true
			} else {
				ts = append(ts, t)
			}
		}
		slices.SortFunc(ts, func(a, b map[string]any) int { return strings.Compare(a["id"].(string), b["id"].(string)) })
		return 200, map[string]any{
			"servers": []map[string]any{{"agent_id": agent, "name": "db-1", "recipient": id.Recipient().String(), "recipient_attestation": attested(agent, id.Recipient().String()), "backup_encryption": true}},
			"targets": append([]map[string]any{{"agent_id": agent, "id": "local", "kind": "local", "provider": "local", "bucket": nil, "prefix": nil, "region": nil, "endpoint": nil, "state": "ok", "usable": true, "used_by": []string{}}}, ts...),
		}
	})
	f.handle("putStorageTarget", func(f *fakeAPI, r req) (int, any) {
		if r.Body["agent_id"] != agent {
			return 404, map[string]any{"error": "not_found", "detail": "no such server"}
		}
		sealed, _ := r.Body["sealed"].(map[string]any)
		keys := map[string]any{}
		for _, k := range []string{"access_key_id", "secret_access_key"} {
			s, _ := sealed[k].(string)
			if !strings.HasPrefix(s, "-----BEGIN AGE ENCRYPTED FILE-----") {
				return 400, map[string]any{"error": "invalid_body", "detail": "sealed." + k + " is not age armor"}
			}
			rd, err := age.Decrypt(armor.NewReader(strings.NewReader(s)), id)
			if err != nil {
				return 400, map[string]any{"error": "invalid_body", "detail": "sealed." + k + ": " + err.Error()}
			}
			b, _ := io.ReadAll(rd)
			keys[k] = string(b)
		}
		key := agent + "/" + r.Body["id"].(string)
		t := map[string]any{"agent_id": agent, "id": r.Body["id"], "kind": "s3", "state": "pending_approval", "usable": false, "used_by": []string{}}
		for _, k := range []string{"provider", "bucket", "prefix", "region", "endpoint"} {
			t[k] = r.Body[k] // absent → null, as the API reports an unset field
		}
		if t["provider"] == "r2" && t["region"] == nil {
			t["region"] = "auto" // The API returns its actual default signing region.
		}
		if _, ok := f.coll("orgTargets")[key]; !ok {
			// A new target is listed as pending until its job ran.
			f.coll("orgTargets")[key] = map[string]any{"agent_id": agent, "id": r.Body["id"], "provider": r.Body["provider"], "state": "pending_approval"}
		}
		// What the server got (the rest of the body: storage_class, versioning, force_path_style).
		applied := map[string]any{}
		for k, v := range r.Body {
			if k != "sealed" {
				applied[k] = v
			}
		}
		// The first change waits once for its approval (pending_approval), the later ones are approved at once.
		hold := len(f.coll("orgStorageKeys")) == 0
		status, result := orgStartJob(f, "storage.set", key, hold, func() {
			t["state"], t["usable"] = "testing", false
			f.coll("orgTargets")[key] = t
			f.coll("orgStorageKeys")[key] = keys
			f.coll("orgStorageApplied")[key] = applied
		})
		t["jobs"] = map[string]any{"set": result.(map[string]any)["job_id"]}
		return status, result
	})
	f.handle("deleteStorageTarget", func(f *fakeAPI, r req) (int, any) {
		key := r.P["agent"] + "/" + r.P["storage"]
		if _, ok := f.coll("orgTargets")[key]; !ok {
			return notFound()
		}
		return orgStartJob(f, "storage.delete", key, false, func() { delete(f.coll("orgTargets"), key) })
	})
}

func TestOrgStorageTargetLifecycle(t *testing.T) {
	for _, storage := range []string{"aws", "r2"} {
		t.Run(storage, func(t *testing.T) {
			testOrgStorageTargetLifecycle(t, storage)
		})
	}
}

func testOrgStorageTargetLifecycle(t *testing.T, storage string) {
	t.Helper()
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ident, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	agent := "agt_00000000000000000042"
	orgFakeStorageTargets(f, agent, ident)
	bodies := orgRecordBodies(f)
	const (
		ak1, sk1 = "AKIAORGFAKE000000001", "orgSecretKeyOne/fake+0000000000000000001"
		ak2, sk2 = "AKIAORGFAKE000000002", "orgSecretKeyTwo/fake+0000000000000000002"
	)
	providerConfig, versioning, endpoint := "  region = \"eu-central-1\"\n", "enabled", ""
	checkEndpoint := resource.TestCheckNoResourceAttr("unrent_storage_target.t", "endpoint")
	checkRegion := resource.TestCheckResourceAttr("unrent_storage_target.t", "region", "eu-central-1")
	if storage == "r2" {
		versioning = "disabled"
		endpoint = "https://aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.eu.r2.cloudflarestorage.com"
		providerConfig = fmt.Sprintf("  endpoint = %q\n", endpoint)
		checkEndpoint = resource.TestCheckResourceAttr("unrent_storage_target.t", "endpoint", endpoint)
		checkRegion = resource.TestCheckNoResourceAttr("unrent_storage_target.t", "region")
	}
	cfg := func(bucket, version, ak, sk string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_storage_target" "t" {
  server_id            = %q
  target_id            = "offsite"
  storage_provider     = %q
  bucket               = %q
%s  prefix               = "db/"
  storage_class        = "STANDARD_IA"
  versioning           = %q
  access_key_id_wo     = %q
  secret_access_key_wo = %q
  credentials_version  = %q
}
`, agent, storage, bucket, providerConfig, versioning, ak, sk, version)
	}
	key := agent + "/offsite"
	plaintextNowhere := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			for _, p := range []string{ak1, sk1, ak2, sk2} {
				if strings.Contains(b, p) {
					t.Errorf("a plaintext key was sent: %s", b)
				}
			}
		}
		for k, v := range s.RootModule().Resources["unrent_storage_target.t"].Primary.Attributes {
			for _, p := range []string{ak1, sk1, ak2, sk2} {
				if strings.Contains(v, p) {
					t.Errorf("state attribute %s holds a plaintext key", k)
				}
			}
		}
		return nil
	}
	keysAre := func(ak, sk string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			k, _ := f.get("orgStorageKeys", key)
			// NV-28: each opens bound to the organisation (an org-wide kind: no environment) and its own name.
			if k["access_key_id"] != sealedFor(fakeOrg, "", "storage.credential", "access_key_id", ak) || k["secret_access_key"] != sealedFor(fakeOrg, "", "storage.credential", "secret_access_key", sk) {
				t.Errorf("the server opened %v, want %s / %s bound to their names", k, ak, sk)
			}
			return nil
		}
	}
	woNull := []statecheck.StateCheck{
		statecheck.ExpectKnownValue("unrent_storage_target.t", tfjsonpath.New("access_key_id_wo"), knownvalue.Null()),
		statecheck.ExpectKnownValue("unrent_storage_target.t", tfjsonpath.New("secret_access_key_wo"), knownvalue.Null()),
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("orgTargets", key); ok {
				t.Errorf("destroy did not remove %s", key)
			}
			if !slices.Contains(orgCalls(f), "deleteStorageTarget") {
				t.Errorf("destroy did not call deleteStorageTarget: %v", orgCalls(f))
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Create: the put answers 202 approval_required; the job is held once (pending_approval), then approved and
			// run. The state shows the target as the server reports it after the job (ok), not pending_approval.
			{
				Config:            cfg("acme-backups", "1", ak1, sk1),
				ConfigStateChecks: woNull,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_storage_target.t", "id", key),
					resource.TestCheckResourceAttr("unrent_storage_target.t", "state", "ok"),
					resource.TestCheckResourceAttr("unrent_storage_target.t", "bucket", "acme-backups"),
					checkRegion,
					checkEndpoint,
					keysAre(ak1, sk1),
					plaintextNowhere,
					func(*terraform.State) error {
						a, _ := f.get("orgStorageApplied", key)
						if a["storage_class"] != "STANDARD_IA" || a["versioning"] != versioning || a["prefix"] != "db/" ||
							(storage == "r2" && a["endpoint"] != endpoint) {
							t.Errorf("the put did not carry the options: %v", a)
						}
						calls := strings.Join(orgCalls(f), " ")
						if !strings.Contains(calls, "putStorageTarget getJob getJob getJob listStorageTargets listStorageTargets") {
							t.Errorf("the provider did not wait for approval and the target probe: %s", calls)
						}
						return nil
					},
				),
			},
			// New bucket and new keys (credentials_version): an update in place, the same id, the new keys sealed again.
			{
				Config:            cfg("acme-backups-eu", "2", ak2, sk2),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_storage_target.t", plancheck.ResourceActionUpdate)}},
				ConfigStateChecks: woNull,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_storage_target.t", "id", key),
					resource.TestCheckResourceAttr("unrent_storage_target.t", "bucket", "acme-backups-eu"),
					keysAre(ak2, sk2),
					plaintextNowhere,
					func(*terraform.State) error {
						if tg, _ := f.get("orgTargets", key); tg["bucket"] != "acme-backups-eu" {
							t.Errorf("the fake still has %v", tg["bucket"])
						}
						return nil
					},
				),
			},
			{
				Config:            cfg("acme-backups-eu", "3", ak1, sk1),
				ConfigStateChecks: woNull,
				Check: resource.ComposeTestCheckFunc(keysAre(ak1, sk1), plaintextNowhere, func(*terraform.State) error {
					applied, _ := f.get("orgStorageApplied", key)
					if applied["credential_rotation"] != true {
						return fmt.Errorf("a credential-only update did not require staged verification")
					}
					return nil
				}),
			},
			{
				ResourceName: "unrent_storage_target.t", ImportState: true, ImportStateVerify: true, Config: cfg("acme-backups-eu", "3", ak1, sk1),
				// The keys are write-only (never in state). credentials_version is a config-only trigger, and the API's
				// StorageTarget does not return storage_class or versioning (they are only sent with the put), so an import
				// cannot know them.
				ImportStateVerifyIgnore: []string{"access_key_id_wo", "secret_access_key_wo", "credentials_version", "storage_class", "versioning"},
			},
			// Changed in the console: the next plan shows the drift and apply puts the configured bucket back.
			{
				PreConfig: func() {
					tg, _ := f.get("orgTargets", key)
					tg["bucket"] = "changed-in-console"
				},
				Config:           cfg("acme-backups-eu", "2", ak2, sk2),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_storage_target.t", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_storage_target.t", "bucket", "acme-backups-eu"),
					plaintextNowhere,
					func(*terraform.State) error {
						if tg, _ := f.get("orgTargets", key); tg["bucket"] != "acme-backups-eu" || tg["state"] != "ok" {
							t.Errorf("the console change was not corrected: %v", tg)
						}
						return nil
					},
				),
			},
		},
	})
	for _, b := range orgBodies(f, bodies) {
		for _, p := range []string{ak1, sk1, ak2, sk2} {
			if strings.Contains(b, p) {
				t.Errorf("a plaintext key was sent: %s", b)
			}
		}
	}
}

func TestStorageProvisionRequiresCurrentSuccessfulProbe(t *testing.T) {
	for _, tc := range []struct {
		name, state, setJob, want string
	}{
		{"failed probe", "failed", "job_expected", "verification failed"},
		{"superseded configuration", "ok", "job_replaced", "removed or changed"},
		{"unavailable probe", "untested", "job_expected", "verification failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const agent, target = "agt_00000000000000000042", "offsite"
			id, err := age.GenerateX25519Identity()
			if err != nil {
				t.Fatal(err)
			}
			f := newFakeAPI(t)
			f.handle("listStorageTargets", func(_ *fakeAPI, _ req) (int, any) {
				return 200, map[string]any{
					"servers": []map[string]any{{"agent_id": agent, "recipient": id.Recipient().String(), "recipient_attestation": attested(agent, id.Recipient().String())}},
					"targets": []map[string]any{{"agent_id": agent, "id": target, "state": tc.state, "jobs": map[string]any{"set": tc.setJob}}},
				}
			})
			f.handle("putStorageTarget", func(_ *fakeAPI, _ req) (int, any) {
				return 201, map[string]any{"job_id": "job_expected"}
			})
			r := storageTargetResource{base: base{c: &client.Client{API: f.srv.URL, Org: fakeOrg, HTTP: f.srv.Client(), JobTimeout: time.Second}}}
			m := storageTargetModel{ServerID: types.StringValue(agent), TargetID: types.StringValue(target)}
			if err := r.put(context.Background(), &m, "example-access-key", "example-secret", true, newSealTrust(context.Background(), r.c, nil)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
			if m.State.ValueString() != "" {
				t.Fatal("the apply should not claim that a target was verified")
			}
		})
	}
}
