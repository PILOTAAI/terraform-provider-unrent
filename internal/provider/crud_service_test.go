package provider

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Shared helpers of the service group (crud_service*_test.go, crud_cron_test.go, crud_database*_test.go,
// crud_domain_test.go, crud_releases_test.go). Every name starts with svc.

const svcAgent = "agt_fake00000000000001"

// svcFakeJobs replaces the harness's getJob: a job made with svcJob answers pending_approval for its first
// `pending` polls, then succeeded (finished), running its done step once; any other job id is succeeded at once.
func svcFakeJobs(f *fakeAPI) {
	f.handle("getJob", func(f *fakeAPI, r req) (int, any) {
		j, ok := f.coll("svc_jobs")[r.P["job"]]
		if !ok {
			return 200, map[string]any{"job_id": r.P["job"], "state": "succeeded", "finished": true}
		}
		j["polls"] = j["polls"].(int) + 1
		if j["pending"].(int) > 0 {
			j["pending"] = j["pending"].(int) - 1
			return 200, map[string]any{"job_id": r.P["job"], "kind": j["kind"], "state": "pending_approval", "finished": false, "approve_url": "https://console.unrent.test/approve/" + r.P["job"]}
		}
		if done, ok := j["done"].(func(*fakeAPI)); ok {
			done(f)
			delete(j, "done")
		}
		return 200, map[string]any{"job_id": r.P["job"], "kind": j["kind"], "state": "succeeded", "finished": true}
	})
}

// svcJob registers a job (call it from a handler, under the fake's lock).
func svcJob(f *fakeAPI, kind string, pending int, done func(*fakeAPI)) string {
	id := f.id("job")
	j := map[string]any{"job_id": id, "kind": kind, "pending": pending, "polls": 0}
	if done != nil {
		j["done"] = done
	}
	f.coll("svc_jobs")[id] = j
	return id
}

// svcApproval is a 202 approval_required body for job id.
func svcApproval(id, kind, res string) map[string]any {
	return map[string]any{
		"status": "approval_required", "job_id": id, "kind": kind, "class": "destructive", "resource": res,
		"digest": "sha256:" + strings.Repeat("ab", 32), "approve_url": "https://console.unrent.test/approve/" + id,
		"expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "approvals": map[string]any{"required": 1},
		"jobs": []any{map[string]any{"job_id": id, "agent_id": svcAgent, "kind": kind}},
	}
}

// svcFakeDeployments: getDeployment of deployments made with svcDeployment (all succeeded).
func svcFakeDeployments(f *fakeAPI) {
	f.handle("getDeployment", func(f *fakeAPI, r req) (int, any) {
		d, ok := f.coll("svc_deployments")[r.P["deployment"]]
		if !ok {
			return notFound()
		}
		return 200, d
	})
}

func svcDeployment(f *fakeAPI) map[string]any {
	d := map[string]any{"id": f.id("dep"), "state": "succeeded", "steps": []any{}}
	f.coll("svc_deployments")[d["id"].(string)] = d
	return d
}

func svcDigest(image string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(image)))
}

// svcRelease makes image the live release of service s (newest first).
func svcRelease(s map[string]any, image string) {
	rels, _ := s["releases"].([]any)
	for _, x := range rels {
		x.(map[string]any)["live"] = false
	}
	rel := map[string]any{"digest": svcDigest(image), "release": fmt.Sprintf("r%d", len(rels)+1), "config_version": len(rels) + 1, "deployed_at": int64(1767225600000) + int64(len(rels)), "live": true}
	s["releases"] = append([]any{rel}, rels...)
	s["image"] = image
	s["live"] = map[string]any{"digest": svcDigest(image)}
}

// svcService is a service object as getService answers it (for tests that need one without creating it), with the
// server's own signature over its recipient (recipient_attestation, docs/agent-keys.md §8; svcServer signs it).
func svcService(env, name, image, recipient string) map[string]any {
	s := map[string]any{"env": env, "name": name, "agent_id": svcAgent, "port": 8080, "memory_mb": nil, "state": "running", "recipient": recipient,
		"recipient_attestation": nil, "health": map[string]any{"type": "tcp", "path": ""}, "source": map[string]any{"type": "image"}}
	if recipient != "" {
		s["recipient_attestation"] = svcServer.secret(recipient)
	}
	svcRelease(s, image)
	return s
}

// svcFakeServices: create (deploys), get, deploy, source changes, deploy rules, and a delete that is always held
// for approval (202 approval_required) and approved after one poll; the service goes once its job is done.
func svcFakeServices(f *fakeAPI) *age.X25519Identity {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		f.t.Fatal(err)
	}
	recipient := id.Recipient().String()
	svcFakeJobs(f)
	svcFakeDeployments(f)
	f.handle("createService", func(f *fakeAPI, r req) (int, any) {
		key := fmt.Sprint(r.Body["env"], "/", r.Body["name"])
		if _, ok := f.coll("svc_services")[key]; ok {
			return 409, map[string]any{"error": "conflict"}
		}
		s := svcService(r.Body["env"].(string), r.Body["name"].(string), "", recipient)
		merge(s, r.Body, "agent_id", "port", "memory_mb", "health", "source")
		if src, ok := r.Body["source"].(map[string]any); ok && src["type"] != "image" {
			s["image"], s["live"], s["releases"] = "", nil, []any{}
			if src["branch"] == nil {
				src["branch"] = "main"
			}
		} else {
			s["releases"] = []any{}
			svcRelease(s, r.Body["image"].(string))
		}
		f.coll("svc_services")[key] = s
		return 201, map[string]any{"service": s, "deployment": svcDeployment(f)}
	})
	// P22 A3: port, memory and health in place (a new config version), applied by env/apply.
	f.handle("setServiceSpec", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("svc_services")[r.P["env"]+"/"+r.P["name"]]
		if !ok {
			return notFound()
		}
		merge(s, r.Body, "port", "memory_mb", "health")
		return 200, map[string]any{"env": r.P["env"], "service": r.P["name"]}
	})
	f.handle("applyEnv", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("svc_services")[r.P["env"]+"/"+r.P["name"]]; !ok {
			return notFound()
		}
		return 201, map[string]any{"deployment": svcDeployment(f)}
	})
	f.handle("getService", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("svc_services")[r.P["env"]+"/"+r.P["name"]]
		if !ok {
			return notFound()
		}
		return 200, s
	})
	f.handle("deploy", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("svc_services")[r.P["env"]+"/"+r.P["name"]]
		if !ok {
			return notFound()
		}
		svcRelease(s, r.Body["image"].(string))
		return 201, map[string]any{"deployment": svcDeployment(f)}
	})
	f.handle("updateServiceSource", func(f *fakeAPI, r req) (int, any) {
		s, ok := f.coll("svc_services")[r.P["env"]+"/"+r.P["name"]]
		if !ok {
			return notFound()
		}
		src := s["source"].(map[string]any)
		for k, v := range r.Body {
			src[k] = v
		}
		return 200, s
	})
	f.handle("setDeployRule", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		if _, ok := f.coll("svc_services")[key]; !ok {
			return notFound()
		}
		f.coll("svc_rules")[key] = r.Body["rule"].(map[string]any)
		return 200, map[string]any{"rule": r.Body["rule"], "stored": true}
	})
	f.handle("getDeployRule", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		s, ok := f.coll("svc_services")[key]
		if !ok {
			return notFound()
		}
		if rule, ok := f.coll("svc_rules")[key]; ok {
			return 200, map[string]any{"rule": rule, "stored": true}
		}
		src := s["source"].(map[string]any)
		trigger := "push"
		if src["auto_deploy"] == false {
			trigger = "manual"
		}
		return 200, map[string]any{"rule": map[string]any{"trigger": trigger, "branches": map[string]any{"include": []any{src["branch"]}}}, "stored": false}
	})
	f.handle("deleteService", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		if _, ok := f.coll("svc_services")[key]; !ok {
			return notFound()
		}
		if r.Body["confirm"] != r.P["name"] {
			return 400, map[string]any{"error": "confirm_mismatch"}
		}
		job := svcJob(f, "service.delete", 1, func(f *fakeAPI) {
			delete(f.coll("svc_services"), key)
			delete(f.coll("svc_rules"), key)
		})
		return 202, svcApproval(job, "service.delete", key)
	})
	svcExtras(f) // P22 B: spec extras, scale and builder
	return id
}

// svcCalls counts the requests of an operation so far.
func svcCalls(f *fakeAPI, op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == op {
			n++
		}
	}
	return n
}

// svcRecordBodies wraps every handler registered so far: each request body (as JSON) is appended to the result.
func svcRecordBodies(f *fakeAPI) *[]string {
	bodies := &[]string{}
	for op, h := range f.handlers {
		h := h
		f.handlers[op] = func(f *fakeAPI, r req) (int, any) {
			if r.Body != nil {
				b, _ := json.Marshal(r.Body)
				*bodies = append(*bodies, string(b))
			}
			return h(f, r)
		}
	}
	return bodies
}

// svcJobsOfKind are the jobs of a kind the fake issued.
func svcJobsOfKind(f *fakeAPI, kind string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, j := range f.coll("svc_jobs") {
		if j["kind"] == kind {
			out = append(out, j)
		}
	}
	return out
}

func svcID(s *terraform.State, name string) string {
	return s.RootModule().Resources[name].Primary.ID
}

func svcImageConfig(f *fakeAPI, image string, port int) string {
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_service" "web" {
  environment = "production"
  name        = "web"
  server_id   = %q
  port        = %d
  memory_mb   = 256
  health_check_path = "/healthz"
  image       = %q
}
`, svcAgent, port, image)
}

// svcCheckDeleteApproved: every service.delete job was held, polled while pending, then approved.
func svcCheckDeleteApproved(t *testing.T, f *fakeAPI, want int) {
	t.Helper()
	jobs := svcJobsOfKind(f, "service.delete")
	if len(jobs) != want {
		t.Errorf("service.delete jobs: %d, want %d", len(jobs), want)
	}
	for _, j := range jobs {
		// awaitApproval saw pending_approval, waited, saw it approved; WaitJobs then saw it finished.
		if j["polls"].(int) < 3 || j["pending"].(int) != 0 {
			t.Errorf("job %v was not waited for through its approval: %v polls, %v pending", j["job_id"], j["polls"], j["pending"])
		}
	}
}

func TestServiceImageLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeServices(f)
	const res = "unrent_service.web"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("svc_services", "production/web"); ok {
				t.Errorf("destroy left the service in the fake")
			}
			if n := svcCalls(f, "deleteService"); n != 1 {
				t.Errorf("deleteService calls: %d, want 1 (the destroy only: the port changed in place)", n)
			}
			svcCheckDeleteApproved(t, f, 1)
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: svcImageConfig(f, "ghcr.io/acme/web:1.0", 8080),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "production/web"),
					resource.TestCheckResourceAttr(res, "image", "ghcr.io/acme/web:1.0"),
					resource.TestCheckResourceAttr(res, "live_digest", svcDigest("ghcr.io/acme/web:1.0")),
					resource.TestCheckResourceAttr(res, "state", "running"),
					resource.TestCheckResourceAttr(res, "health_check_path", "/healthz"),
					resource.TestCheckResourceAttr(res, "memory_mb", "256"),
					resource.TestMatchResourceAttr(res, "recipient", regexp.MustCompile(`^age1`)),
					func(*terraform.State) error {
						if n := svcCalls(f, "getDeployment"); n < 1 {
							t.Errorf("create did not wait for the first deployment")
						}
						return nil
					},
				),
			},
			// A new image deploys it in place (no new service).
			{
				Config: svcImageConfig(f, "ghcr.io/acme/web:1.1", 8080),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "image", "ghcr.io/acme/web:1.1"),
					resource.TestCheckResourceAttr(res, "live_digest", svcDigest("ghcr.io/acme/web:1.1")),
					func(*terraform.State) error {
						if c, d := svcCalls(f, "createService"), svcCalls(f, "deploy"); c != 1 || d != 1 {
							t.Errorf("image change: createService %d (want 1), deploy %d (want 1)", c, d)
						}
						if s, _ := f.get("svc_services", "production/web"); s["image"] != "ghcr.io/acme/web:1.1" {
							t.Errorf("the fake runs %v", s["image"])
						}
						return nil
					},
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: svcImageConfig(f, "ghcr.io/acme/web:1.1", 8080)},
			// Someone deployed another image in the console: the plan shows it and apply deploys the configured one.
			{
				PreConfig: func() {
					s, _ := f.get("svc_services", "production/web")
					svcRelease(s, "ghcr.io/acme/web:hotfix")
				},
				Config: svcImageConfig(f, "ghcr.io/acme/web:1.1", 8080),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "image", "ghcr.io/acme/web:1.1"),
					func(*terraform.State) error {
						if s, _ := f.get("svc_services", "production/web"); s["image"] != "ghcr.io/acme/web:1.1" {
							t.Errorf("the console deploy was not corrected: %v", s["image"])
						}
						if d := svcCalls(f, "deploy"); d != 2 {
							t.Errorf("deploy calls: %d, want 2", d)
						}
						return nil
					},
				),
			},
			// P22 A3: the port changes in place (spec, then the new image's deployment carries it): never replaced.
			{
				Config: svcImageConfig(f, "ghcr.io/acme/web:1.1", 8081),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "port", "8081"),
					func(*terraform.State) error {
						if c, d := svcCalls(f, "createService"), svcCalls(f, "deleteService"); c != 1 || d != 0 {
							t.Errorf("not in place: createService %d (want 1), deleteService %d (want 0)", c, d)
						}
						if s, _ := f.get("svc_services", "production/web"); fmt.Sprint(s["port"]) != "8081" {
							t.Errorf("the fake's port is %v", s["port"])
						}
						return nil
					},
				),
			},
		},
	})
}

// svcRepoConfig is a GitHub-built service; include "" leaves deploy_rule out (branch + auto_deploy shorthand).
func svcRepoConfig(f *fakeAPI, branch, include string) string {
	rule := ""
	if include != "" {
		rule = fmt.Sprintf(`
    deploy_rule = {
      trigger          = "push"
      branches_include = [%q]
      branches_exclude = ["release/old"]
      checks           = "required"
    }`, include)
	}
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_service" "api" {
  environment = "staging"
  name        = "api"
  server_id   = %q
  port        = 3000
  repository = {
    type            = "github"
    installation_id = 42
    repo_id         = "1001"
    branch          = %q
    dockerfile      = "Dockerfile"%s
  }
}
`, svcAgent, branch, rule)
}

func TestServiceRepositoryLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeServices(f)
	const res = "unrent_service.api"
	rule := func() map[string]any {
		r, _ := f.get("svc_rules", "staging/api")
		return r
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("svc_services", "staging/api"); ok {
				t.Errorf("destroy left the service in the fake")
			}
			svcCheckDeleteApproved(t, f, 1)
			return nil
		},
		Steps: []resource.TestStep{
			// Created on its branch shorthand; the rule is added in place in the next step (a rule given at create:
			// TestServiceCreatedWithDeployRule).
			{
				Config: svcRepoConfig(f, "main", ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "staging/api"),
					resource.TestCheckNoResourceAttr(res, "image"),
					resource.TestCheckResourceAttr(res, "repository.type", "github"),
					resource.TestCheckResourceAttr(res, "repository.repo_id", "1001"),
					resource.TestCheckResourceAttr(res, "repository.installation_id", "42"),
					resource.TestCheckResourceAttr(res, "repository.branch", "main"),
					resource.TestCheckResourceAttr(res, "repository.dockerfile", "Dockerfile"),
					resource.TestCheckResourceAttr(res, "repository.auto_deploy", "true"),
					resource.TestCheckNoResourceAttr(res, "repository.deploy_rule"),
					func(*terraform.State) error {
						s, _ := f.get("svc_services", "staging/api")
						src := s["source"].(map[string]any)
						// The API takes a GitHub repository id as a number.
						if src["type"] != "github" || src["repo_id"] != float64(1001) || src["installation_id"] != float64(42) || src["branch"] != "main" || src["auto_deploy"] != true {
							t.Errorf("createService source: %v", src)
						}
						if r := rule(); r != nil {
							t.Errorf("a rule was stored without deploy_rule: %v", r)
						}
						return nil
					},
				),
			},
			// Branch change and a deploy rule, in place.
			{
				Config: svcRepoConfig(f, "release", "release/*"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "repository.branch", "release"),
					resource.TestCheckResourceAttr(res, "repository.deploy_rule.trigger", "push"),
					resource.TestCheckResourceAttr(res, "repository.deploy_rule.branches_include.0", "release/*"),
					func(*terraform.State) error {
						if c := svcCalls(f, "createService"); c != 1 {
							t.Errorf("the branch change replaced the service (createService %d)", c)
						}
						if s, _ := f.get("svc_services", "staging/api"); s["source"].(map[string]any)["branch"] != "release" {
							t.Errorf("branch not changed: %v", s["source"])
						}
						if r := rule(); r["trigger"] != "push" || r["checks"] != "required" || fmt.Sprint(r["branches"]) != "map[exclude:[release/old] include:[release/*]]" {
							t.Errorf("stored rule: %v", r)
						}
						return nil
					},
				),
			},
			// The rule's branches change in place.
			{
				Config: svcRepoConfig(f, "release", "release/v*"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "repository.deploy_rule.branches_include.0", "release/v*"),
					func(*terraform.State) error {
						if r := rule(); fmt.Sprint(r["branches"]) != "map[exclude:[release/old] include:[release/v*]]" {
							t.Errorf("rule not changed: %v", r)
						}
						if c := svcCalls(f, "setDeployRule"); c != 2 {
							t.Errorf("setDeployRule calls: %d, want 2", c)
						}
						return nil
					},
				),
			},
			// Imported with its stored rule.
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: svcRepoConfig(f, "release", "release/v*")},
			// The rule was set to manual in the console: the plan shows it and apply puts it back.
			{
				PreConfig: func() {
					f.set("svc_rules", "staging/api", map[string]any{"trigger": "manual"})
				},
				Config: svcRepoConfig(f, "release", "release/v*"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "repository.deploy_rule.trigger", "push"),
					func(*terraform.State) error {
						if r := rule(); r["trigger"] != "push" || fmt.Sprint(r["branches"]) != "map[exclude:[release/old] include:[release/v*]]" {
							t.Errorf("the console rule was not corrected: %v", r)
						}
						return nil
					},
				),
			},
		},
	})
}

// With approval_timeout = "0s" the provider does not wait: destroy fails with the approval page and the service
// stays; with a timeout it is approved and goes.
func TestServiceDeleteApprovalTimeoutZero(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeServices(f)
	noWait := strings.Replace(f.providerConfig(), `approval_timeout = "5s"`, `approval_timeout = "0s"`, 1)
	if noWait == f.providerConfig() {
		t.Fatal("the harness's provider block changed: approval_timeout not found")
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("svc_services", "production/web"); ok {
				t.Errorf("the approved delete left the service")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: svcImageConfig(f, "ghcr.io/acme/web:1.0", 8080)},
			{
				Config:      noWait,
				ExpectError: regexp.MustCompile(`(?s)Approval required: Deleting the service failed.*approval_timeout is 0.*console\.unrent\.test/approve/`),
			},
			{
				PreConfig: func() {
					if _, ok := f.get("svc_services", "production/web"); !ok {
						t.Errorf("the unapproved delete removed the service")
					}
					for _, j := range svcJobsOfKind(f, "service.delete") {
						if j["polls"].(int) != 0 {
							t.Errorf("approval_timeout 0 polled the job")
						}
					}
				},
				Config: f.providerConfig(),
			},
		},
	})
}

// A deploy_rule given when the service is created is set at create (it used to be dropped: Create's first refresh
// replaced the repository model before the rule was sent, and apply failed "inconsistent result after apply").
func TestServiceCreatedWithDeployRule(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeServices(f)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: svcRepoConfig(f, "release", "release/*"),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_service.api", "repository.deploy_rule.trigger", "push"),
				resource.TestCheckResourceAttr("unrent_service.api", "repository.deploy_rule.branches_include.0", "release/*"),
				func(*terraform.State) error {
					if r, _ := f.get("svc_rules", "staging/api"); r == nil {
						t.Errorf("the deploy rule was never set at create")
					}
					return nil
				},
			),
		}},
	})
}
