package provider

// P22 A5 (docs/terraform-v2.md, docs/config-file.md §3): an unrent.toml in a service's repository owns the fields it
// sets (port, memory_mb, health, deploy, var:<NAME>, and environment and project variables). The file wins: every other
// writer gets 409 managed_by_file, unless it sends override_file (audited, shown as drift until the file applies
// again). The provider checks a service's and its variables' planned changes against the file at plan time, turns the
// 409 into guidance everywhere else, and sends override_file only when the configuration sets override_file = true.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"unrent.dev/terraform-provider-unrent/internal/client"
)

// overrideFileAttribute is the override_file attribute of every resource whose fields an unrent.toml can set.
func overrideFileAttribute() schema.BoolAttribute {
	return schema.BoolAttribute{
		Optional:            true,
		MarkdownDescription: "Change fields an `unrent.toml` sets anyway (the API's `override_file`: audited, and shown as drift until the file applies again). Without it, a change to such a field is refused at plan time (or at apply where it cannot be checked earlier), naming the file.",
	}
}

func overrides(v types.Bool) bool { return v.ValueBool() }

func fileOwnedDetail(f *client.FileOwner) string {
	commit := f.Commit
	if len(commit) > 12 {
		commit = commit[:12]
	}
	return fmt.Sprintf("%s set by %s @ %s, and the file wins. Change it in the file, or set override_file = true on this resource to change it anyway (audited; shown as drift until the file applies again).",
		strings.Join(f.Fields, ", "), f.Path, commit)
}

// fileOwned reads which of a service's fields an unrent.toml sets (scope service, owner env/name; environment
// variables as "env:<NAME>"). nil when no file governs it, the service does not exist yet, or the view cannot be
// read: then the API's own refusal at apply is the check.
func fileOwned(ctx context.Context, c *client.Client, env, name string) *client.FileOwner {
	if c == nil || env == "" || name == "" {
		return nil
	}
	var v struct {
		File *struct {
			Path   string `json:"path"`
			Commit string `json:"commit"`
		} `json:"file"`
		Managed []struct {
			Field string `json:"field"`
			Scope string `json:"scope"`
			Owner string `json:"owner"`
		} `json:"managed"`
	}
	if err := c.Get(ctx, client.OpGetConfigFile, client.Params{"env": env, "name": name}, nil, &v); err != nil || v.File == nil {
		return nil
	}
	out := &client.FileOwner{Path: v.File.Path, Commit: v.File.Commit}
	for _, m := range v.Managed {
		switch {
		case m.Scope == "service" && m.Owner == env+"/"+name:
			out.Fields = append(out.Fields, m.Field)
		case m.Scope == "environment" && m.Owner == env:
			out.Fields = append(out.Fields, "env:"+m.Field)
		}
	}
	return out
}

// refuseFileOwned adds a plan-time error when a planned change touches a field the file owns.
func refuseFileOwned(diags *diag.Diagnostics, what string, owner *client.FileOwner, changed []string) {
	if owner == nil {
		return
	}
	set := map[string]bool{}
	for _, f := range owner.Fields {
		set[f] = true
	}
	var hit []string
	for _, f := range changed {
		if set[f] {
			hit = append(hit, f)
		}
	}
	if len(hit) == 0 {
		return
	}
	sort.Strings(hit)
	diags.AddError("Set by unrent.toml: "+what, fileOwnedDetail(&client.FileOwner{Fields: hit, Path: owner.Path, Commit: owner.Commit}))
}

// withOverride adds override_file to a request body when the configuration says so.
func withOverride(body map[string]any, override bool) map[string]any {
	if override {
		body["override_file"] = true
	}
	return body
}
