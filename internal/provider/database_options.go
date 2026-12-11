package provider

// docs/postgres.md §12.1, docs/data-engines.md §8.1: unrent_database's extensions (Postgres) and cache settings
// (Valkey, Redis) are desired state, changed in place through PUT /databases/{env}/{db}/options. Read refreshes them
// from what the API reports: the requested extensions that are installed (one requested but gone, e.g. after a restore
// to before its add, shows as a change and the next apply makes it again), and the cache settings in force. An
// extension the app made itself is neither shown nor ever dropped.
//
// docs/postgres.md §12.2: Terraform owns only what it declared. The API records who asked for each extension (the
// provider is told apart by its User-Agent) and reports it (`owners`, `terraform`). State's `extensions` holds only the
// extensions Terraform owns; every other one (added in the console, by the API, MCP, a plan, a template or clone, or
// made by the app) is the computed `unmanaged_extensions`, shown and never dropped: the API treats the provider's PUT as
// Terraform's declared set, dropping only Terraform-owned extensions it no longer lists. Declaring an extension that
// exists unowned adopts it (no drop, no add: the plan says so). Cache settings are single-valued: Terraform owns the
// fields it sets (`cache_persistence`, `maxmemory_policy`), reads only those, and never sends one it does not set.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type cacheAPI struct {
	Persistence     string `json:"persistence"`
	MaxmemoryPolicy string `json:"maxmemory_policy"`
}

type optionsAPI struct {
	Engine    string `json:"engine"`
	Requested struct {
		Extensions []string  `json:"extensions"`
		Cache      *cacheAPI `json:"cache"`
	} `json:"requested"`
	Installed struct {
		Extensions []struct {
			Name string `json:"name"`
		} `json:"extensions"`
		Cache *cacheAPI `json:"cache"`
	} `json:"installed"`
	Pending []struct {
		JobID string `json:"job_id"`
	} `json:"pending"`
	// §12.2: who asked for each requested extension (nil from an API that predates ownership).
	Owners    map[string]string `json:"owners"`
	Terraform *struct {
		Extensions []string `json:"extensions"`
		Others     []string `json:"others"`
	} `json:"terraform"`
}

var defaultCache = cacheAPI{Persistence: "aof+rdb", MaxmemoryPolicy: "noeviction"}

// effectiveExtensions are the requested extensions that are installed (all requested before the server reported).
func (o *optionsAPI) effectiveExtensions() []string {
	out := []string{}
	if o.Installed.Extensions == nil {
		out = append(out, o.Requested.Extensions...)
	} else {
		have := map[string]bool{}
		for _, e := range o.Installed.Extensions {
			have[e.Name] = true
		}
		for _, e := range o.Requested.Extensions {
			if have[e] {
				out = append(out, e)
			}
		}
	}
	if o.Owners != nil { // §12.2: only Terraform's own
		mine := out[:0]
		for _, e := range out {
			if o.Owners[e] == "terraform" {
				mine = append(mine, e)
			}
		}
		out = mine
	}
	sort.Strings(out)
	return out
}

// unmanagedExtensions are the database's extensions Terraform does not own (§12.2): requested by anyone else, or made
// by the app itself (installed, never requested). Never dropped by an apply.
func (o *optionsAPI) unmanagedExtensions() []string {
	out := []string{}
	if o.Terraform != nil {
		out = append(out, o.Terraform.Others...)
	} else {
		req := map[string]bool{}
		for _, e := range o.Requested.Extensions {
			req[e] = true
		}
		for _, e := range o.Installed.Extensions {
			if !req[e.Name] {
				out = append(out, e.Name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// effectiveCache is the cache settings in force (the requested ones before the server reported).
func (o *optionsAPI) effectiveCache() *cacheAPI {
	if o.Installed.Cache != nil {
		return o.Installed.Cache
	}
	return o.Requested.Cache
}

func (r *databaseResource) options(ctx context.Context, m *databaseModel) (*optionsAPI, error) {
	var o optionsAPI
	if err := r.c.Get(ctx, client.OpGetDatabaseOptions, r.params(m), nil, &o); err != nil {
		return nil, err
	}
	return &o, nil
}

// readOptions refreshes the managed options (and, on import, any that differ from the defaults).
func (r *databaseResource) readOptions(ctx context.Context, m *databaseModel) error {
	o, err := r.options(ctx, m)
	if client.IsNotFound(err) {
		return nil // an API that predates options: state keeps what the config said
	}
	if err != nil {
		return err
	}
	applyOptionsRead(ctx, o, m)
	return nil
}

// applyOptionsRead puts what the API reports into m: Terraform's own extensions and the unmanaged ones (§12.2), and the
// cache settings Terraform sets (on import, any that differ from the defaults).
func applyOptionsRead(ctx context.Context, o *optionsAPI, m *databaseModel) {
	m.UnmanagedExtensions = types.SetNull(types.StringType)
	if o.Engine == "postgres" {
		if ext := o.effectiveExtensions(); !m.Extensions.IsNull() || len(ext) > 0 {
			m.Extensions, _ = types.SetValueFrom(ctx, types.StringType, ext)
		}
		m.UnmanagedExtensions, _ = types.SetValueFrom(ctx, types.StringType, o.unmanagedExtensions())
	}
	if c := o.effectiveCache(); c != nil && (o.Engine == "valkey" || o.Engine == "redis") {
		if !m.CachePersistence.IsNull() || c.Persistence != defaultCache.Persistence {
			m.CachePersistence = types.StringValue(c.Persistence)
		}
		if !m.MaxmemoryPolicy.IsNull() || c.MaxmemoryPolicy != defaultCache.MaxmemoryPolicy {
			m.MaxmemoryPolicy = types.StringValue(c.MaxmemoryPolicy)
		}
	}
}

// optionsChange is the PUT body for what the plan changes against the state ({} when nothing).
func optionsChange(ctx context.Context, plan, st *databaseModel) map[string]any {
	body := map[string]any{}
	if !plan.Extensions.IsUnknown() && !plan.Extensions.IsNull() && !plan.Extensions.Equal(st.Extensions) {
		body["extensions"] = stringSet(ctx, plan.Extensions)
	} else if plan.Extensions.IsNull() && !st.Extensions.IsNull() && len(stringSet(ctx, st.Extensions)) > 0 {
		body["extensions"] = []string{} // removed from the config: Terraform's own extensions are dropped (RESTRICT, §12.2)
	}
	cache := map[string]any{}
	if v := str(plan.CachePersistence); v != "" && !plan.CachePersistence.Equal(st.CachePersistence) {
		cache["persistence"] = v
	}
	if v := str(plan.MaxmemoryPolicy); v != "" && !plan.MaxmemoryPolicy.Equal(st.MaxmemoryPolicy) {
		cache["maxmemory_policy"] = v
	}
	if len(cache) > 0 {
		body["cache"] = cache
	}
	return body
}

// applyOptions sends the change and waits for its jobs (held ones for their passkeys); a change already on its way is
// waited for first.
func (r *databaseResource) applyOptions(ctx context.Context, plan, st *databaseModel) error {
	body := optionsChange(ctx, plan, st)
	if len(body) == 0 {
		return nil
	}
	if o, err := r.options(ctx, plan); err == nil && len(o.Pending) > 0 {
		ids := []string{}
		for _, p := range o.Pending {
			ids = append(ids, p.JobID)
		}
		if err := r.c.WaitJobs(ctx, ids); err != nil {
			return err
		}
	}
	var out struct {
		Jobs []client.JobRef `json:"jobs"`
	}
	appr, err := r.c.Do(ctx, client.OpSetDatabaseOptions, r.params(plan), body, &out)
	if err != nil {
		return err
	}
	ids := jobIDs(out.Jobs)
	if appr != nil {
		ids = appr.JobIDs()
	}
	return r.c.WaitJobs(ctx, ids)
}

// adoptions are the declared extensions the database has but Terraform does not own yet (§12.2): taken over in place.
func adoptions(ctx context.Context, declared []string, st *databaseModel) []string {
	if st.UnmanagedExtensions.IsNull() || st.UnmanagedExtensions.IsUnknown() {
		return nil
	}
	have := map[string]bool{}
	for _, e := range stringSet(ctx, st.UnmanagedExtensions) {
		have[e] = true
	}
	var out []string
	for _, e := range declared {
		if have[e] {
			out = append(out, e)
		}
	}
	sort.Strings(out)
	return out
}

// optionsWarnings are what a plan's option change does that needs an approver (or takes an extension over).
func optionsWarnings(ctx context.Context, plan, st *databaseModel) []string {
	var out []string
	body := optionsChange(ctx, plan, st)
	if v, ok := body["extensions"].([]string); ok {
		want := map[string]bool{}
		for _, e := range v {
			want[e] = true
		}
		var drop []string
		for _, e := range stringSet(ctx, st.Extensions) {
			if !want[e] {
				drop = append(drop, e)
			}
		}
		if len(drop) > 0 {
			out = append(out, fmt.Sprintf("%s drops the extensions %s (DROP EXTENSION … RESTRICT, a destructive job that waits for an approver's passkey; an object that depends on one makes it fail and nothing is dropped). Only extensions Terraform manages are dropped: those added in the console, by the API or made by the app itself (unmanaged_extensions) never are.", st.Name.ValueString(), strings.Join(drop, ", ")))
		}
		if adopt := adoptions(ctx, v, st); len(adopt) > 0 {
			out = append(out, fmt.Sprintf("%s: Terraform takes over the extensions %s, which the database already has (nothing is made or dropped); from now on removing one from the config drops it.", st.Name.ValueString(), strings.Join(adopt, ", ")))
		}
	}
	if c, ok := body["cache"].(map[string]any); ok {
		from := cacheAPI{Persistence: or(str(st.CachePersistence), defaultCache.Persistence), MaxmemoryPolicy: or(str(st.MaxmemoryPolicy), defaultCache.MaxmemoryPolicy)}
		to := from
		if v, ok := c["persistence"].(string); ok {
			to.Persistence = v
		}
		if v, ok := c["maxmemory_policy"].(string); ok {
			to.MaxmemoryPolicy = v
		}
		if why := cacheWeakens(from, to); why != "" {
			out = append(out, fmt.Sprintf("%s: %s; the change waits for an approver's passkey and is applied online, on its replica too.", st.Name.ValueString(), why))
		}
	}
	return out
}

func or(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func evictionRank(p string) int {
	switch {
	case p == "noeviction":
		return 0
	case strings.HasPrefix(p, "volatile-"):
		return 1
	}
	return 2
}

// cacheWeakens is the agent's rule (agent/internal/data/kvsettings.go Weakens).
func cacheWeakens(from, to cacheAPI) string {
	aof := func(p string) bool { return p == "aof+rdb" || p == "aof" }
	rdb := func(p string) bool { return p == "aof+rdb" || p == "rdb" }
	var why []string
	if aof(from.Persistence) && !aof(to.Persistence) {
		why = append(why, fmt.Sprintf("persistence %s to %s turns the append-only file off", from.Persistence, to.Persistence))
	} else if !aof(from.Persistence) && rdb(from.Persistence) && !aof(to.Persistence) && !rdb(to.Persistence) {
		why = append(why, fmt.Sprintf("persistence %s to %s stops the automatic snapshots", from.Persistence, to.Persistence))
	}
	if evictionRank(to.MaxmemoryPolicy) > evictionRank(from.MaxmemoryPolicy) {
		why = append(why, fmt.Sprintf("maxmemory_policy %s to %s lets the server delete keys at its memory limit", from.MaxmemoryPolicy, to.MaxmemoryPolicy))
	}
	return strings.Join(why, "; ")
}
