package client

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// docs/terraform-v2.md §4: one change set per provider process (one plan/apply), sent with every request that can
// change something, so the jobs one apply holds are approved on one page with one passkey ceremony.
var changeSetID = regexp.MustCompile(`^cs_[0-9A-HJKMNP-TV-Z]{26}$`)

func TestEveryWriteOfOneClientCarriesItsChangeSet(t *testing.T) {
	f, c := newFake(t)
	c.ChangeSet = NewChangeSet()
	if !changeSetID.MatchString(c.ChangeSet) {
		t.Fatalf("change set %q is not cs_ and a ULID", c.ChangeSet)
	}
	seen := map[string][]string{}
	record := func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		seen[r.Method] = append(seen[r.Method], r.Header.Get("Unrent-Change-Set"))
		reply(200, map[string]any{})(w, r, b)
	}
	f.routes["GET "+org+"/services/production/web"] = record
	f.routes["POST "+org+"/services"] = record
	f.routes["PUT "+org+"/services/production/web/spec"] = record
	f.routes["PATCH "+org+"/environments/staging"] = record
	f.routes["DELETE "+org+"/services/production/web"] = record
	f.routes["DELETE "+org+"/environments/staging"] = record
	ctx := context.Background()
	if err := c.Get(ctx, OpGetService, Params{"env": "production", "name": "web"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, call := range []struct {
		op Operation
		p  Params
	}{
		{OpCreateService, nil},
		{OpSetServiceSpec, Params{"env": "production", "name": "web"}},
		{OpUpdateEnvironment, Params{"env": "staging"}},
		{OpDeleteService, Params{"env": "production", "name": "web"}},
		{OpDeleteEnvironment, Params{"env": "staging"}},
	} {
		if _, err := c.Do(ctx, call.op, call.p, map[string]any{}, nil); err != nil {
			t.Fatalf("%s: %v", call.op.ID, err)
		}
	}
	if got := seen["GET"]; len(got) != 1 || got[0] != "" {
		t.Fatalf("a read must not carry the change set: %q", got)
	}
	writes := 0
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		for _, h := range seen[m] {
			writes++
			if h != c.ChangeSet {
				t.Fatalf("%s carried %q, want %q", m, h, c.ChangeSet)
			}
		}
	}
	if writes != 5 {
		t.Fatalf("%d writes seen: %v", writes, seen)
	}
}

func TestEveryClientHasItsOwnChangeSet(t *testing.T) {
	ids := map[string]bool{}
	for range 1000 {
		id := NewChangeSet()
		if !changeSetID.MatchString(id) {
			t.Fatalf("change set %q is not cs_ and a ULID", id)
		}
		if ids[id] {
			t.Fatalf("change set %s issued twice", id)
		}
		ids[id] = true
	}
	// Without one, nothing is sent (a client built by hand, e.g. the CLI, opts in).
	f, c := newFake(t)
	f.routes["POST "+org+"/services"] = func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		if _, ok := r.Header["Unrent-Change-Set"]; ok {
			t.Errorf("an empty change set was sent")
		}
		reply(200, map[string]any{})(w, r, b)
	}
	if _, err := c.Do(context.Background(), OpCreateService, nil, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
}

// A held job of a change set points at the set's page: the log says one passkey there approves this run's jobs.
func TestApprovalOfAChangeSetNamesTheSetsPage(t *testing.T) {
	f, c := newFake(t)
	c.ChangeSet = NewChangeSet()
	var logs []string
	c.Log = func(_ context.Context, m string) { logs = append(logs, m) }
	page := "https://app.unrent.dev/org_aaaaaaaaaaaaaaaa/approvals/" + c.ChangeSet
	a := approval()
	a["approve_url"], a["change_set"] = page, c.ChangeSet
	f.routes["DELETE "+org+"/services/production/web"] = reply(202, a)
	f.routes["GET "+org+"/jobs/"+job] = reply(200, map[string]any{"job_id": job, "state": "expired"})
	_, err := c.Do(context.Background(), OpDeleteService, Params{"env": "production", "name": "web"}, map[string]any{"confirm": "web"}, nil)
	if err == nil || !strings.Contains(err.Error(), page) || !strings.Contains(err.Error(), "one passkey") {
		t.Fatalf("%v", err)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], page) || !strings.Contains(logs[0], "one passkey") || !strings.Contains(logs[0], "dGhlLWRpZ2VzdA") {
		t.Fatalf("the set's page must be shown: %q", logs)
	}
}
