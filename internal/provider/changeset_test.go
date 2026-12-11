package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// docs/terraform-v2.md §4: one change set per run. Every write of one apply carries the same Unrent-Change-Set, so
// the jobs that apply holds are approved on one page with one passkey; the next run has a new one.
func TestOneApplySendsOneChangeSet(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a3FakeServices(f)
	sets := map[string][]string{}
	for _, op := range []string{"createService", "deleteService"} {
		inner := f.handlers[op]
		f.handle(op, func(f *fakeAPI, r req) (int, any) {
			cs := r.H.Get("Unrent-Change-Set")
			sets[op] = append(sets[op], cs)
			st, body := inner(f, r)
			if op != "deleteService" {
				return st, body
			}
			// Held as the API holds a delete: the approval page is the change set's.
			job := f.id("job")
			return 202, map[string]any{"status": "approval_required", "job_id": job, "kind": "app.delete", "class": "destructive", "resource": "app:production/" + r.P["name"],
				"digest": "ZGlnZXN0", "approvals": map[string]any{"required": 1}, "approve_url": "https://app.unrent.dev/" + fakeOrg + "/approvals/" + cs, "change_set": cs,
				"jobs": []any{map[string]any{"job_id": job, "state": "pending_approval"}}}
		})
	}
	services := f.providerConfig()
	for _, name := range []string{"web", "api"} {
		services += fmt.Sprintf(`
resource "unrent_service" %q {
  environment = "production"
  name        = %q
  server_id   = "agt_0123456789abcdefgh"
  image       = "nginx:1.27"
  port        = 8080
}
`, name, name)
	}
	id := regexp.MustCompile(`^cs_[0-9A-HJKMNP-TV-Z]{26}$`)
	same := func(op string, want int) (string, error) {
		f.mu.Lock()
		got := append([]string(nil), sets[op]...)
		f.mu.Unlock()
		if len(got) != want {
			return "", fmt.Errorf("%s: %d calls, want %d", op, len(got), want)
		}
		for _, cs := range got {
			if !id.MatchString(cs) || cs != got[0] {
				return "", fmt.Errorf("%s: change sets %q: want one cs_<ulid> for the whole apply", op, got)
			}
		}
		return got[0], nil
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: services, Check: func(*terraform.State) error { _, err := same("createService", 2); return err }},
			// Both services removed in one apply: both deletes carry the same change set, and not the first run's.
			{
				Config: f.providerConfig(),
				Check: func(*terraform.State) error {
					created, err := same("createService", 2)
					if err != nil {
						return err
					}
					deleted, err := same("deleteService", 2)
					if err != nil {
						return err
					}
					if deleted == created {
						return fmt.Errorf("two runs shared change set %s", deleted)
					}
					if f.count("services") != 0 {
						return fmt.Errorf("%d services left", f.count("services"))
					}
					return nil
				},
			},
		},
	})
}
