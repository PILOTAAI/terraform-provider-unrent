package provider

// docs/postgres.md §15: unrent_database's preload_libraries (Postgres), shared_preload_libraries from the allow list,
// managed only when set: PUT /databases/{env}/{db}/preload restarts the database (its replica's server first; the
// environment's approval floor applies) and is sent only when what the server keeps differs. Read refreshes it from
// what the server reports loaded (what it keeps before its first report).

import (
	"context"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// preloadAllowed is db.preload.set's allow list (packages/schemas/jobs/db.preload.set.schema.json; pinned by a test).
var preloadAllowed = []string{"pg_stat_statements"}

type preloadAPI struct {
	Offered bool     `json:"offered"`
	Reason  *string  `json:"reason"`
	Wanted  []string `json:"wanted"`
	Loaded  []string `json:"loaded"`
	Stage   string   `json:"stage"`
	Error   *string  `json:"error"`
	Pending *struct {
		JobID string `json:"job_id"`
	} `json:"pending"`
}

// effective is what the database preloads: what its server reports loaded, else what was asked.
func (a *preloadAPI) effective() []string {
	out := append([]string{}, a.Wanted...)
	if a.Loaded != nil {
		out = append([]string{}, a.Loaded...)
	}
	sort.Strings(out)
	return out
}

func (r *databaseResource) observedPreload(ctx context.Context, m *databaseModel) (types.Set, string, error) {
	var a preloadAPI
	if err := r.readSetting(ctx, client.OpGetDatabasePreload, m, &a); err != nil {
		return types.SetNull(types.StringType), "", err
	}
	if !a.Offered {
		reason := "not offered"
		if a.Reason != nil {
			reason = *a.Reason
		}
		return types.SetNull(types.StringType), "", fmt.Errorf("preload_libraries: %s", reason)
	}
	pending := ""
	if a.Pending != nil {
		pending = a.Pending.JobID
	}
	return setOf(ctx, a.effective()), pending, nil
}

// applyPreload brings preload_libraries to the plan's (only when set).
func (r *databaseResource) applyPreload(ctx context.Context, m *databaseModel) error {
	if m.PreloadLibraries.IsNull() || m.PreloadLibraries.IsUnknown() {
		return nil
	}
	want := stringSet(ctx, m.PreloadLibraries)
	sort.Strings(want)
	err := converge(ctx, r.c, func() (bool, string, error) {
		v, p, err := r.observedPreload(ctx, m)
		return err == nil && fmt.Sprint(stringSet(ctx, v)) == fmt.Sprint(want), p, err
	}, func() error {
		var out jobAnswer
		appr, err := r.c.Do(ctx, client.OpSetDatabasePreload, r.params(m), map[string]any{"libraries": want}, &out)
		if err != nil {
			return err
		}
		ids := []string{}
		if out.JobID != "" {
			ids = append(ids, out.JobID)
		}
		if appr != nil {
			ids = appr.JobIDs()
		}
		if len(ids) == 0 {
			return nil // nothing to change
		}
		if err := r.c.WaitJobs(ctx, ids); err != nil {
			return err
		}
		// With a replica the primary's job follows the replica's: wait for it too.
		_, p, err := r.observedPreload(ctx, m)
		if err == nil && p != "" {
			return r.c.WaitJobs(ctx, []string{p})
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("preload_libraries: %w", err)
	}
	return nil
}

// readPreload refreshes preload_libraries (only when set).
func (r *databaseResource) readPreload(ctx context.Context, m *databaseModel) error {
	if m.PreloadLibraries.IsNull() {
		return nil
	}
	v, _, err := r.observedPreload(ctx, m)
	if client.IsNotFound(err) {
		return nil // an API that predates preloaded libraries: state keeps what the config said
	}
	if err != nil {
		return err
	}
	m.PreloadLibraries = v
	return nil
}
