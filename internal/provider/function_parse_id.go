package provider

// P22 F (docs/terraform-v2.md §3.F): provider::unrent::parse_id(resource_type, id) splits a resource's import id into
// the attributes that name it, the same ones as its identity (identity.go). For example
// provider::unrent::parse_id("unrent_service", "production/web") is { environment = "production", name = "web" }.
// It reads the identity table the provider registers, so it cannot drift from what import accepts.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type parseIDFunction struct {
	resources func(context.Context) []func() resource.Resource
}

// parseIDInverse splits the import ids of resources whose id is not their identity values joined by "/"
// (withIdentity's importID). TestParseIDRoundTripsEveryIdentity fails for one that is missing here.
var parseIDInverse = map[string]func(id string) (map[string]string, error){
	"unrent_variables": func(id string) (map[string]string, error) {
		scope, rest, ok := strings.Cut(id, "/")
		switch {
		case !ok || rest == "" || strings.Contains(rest, "/"):
		case scope == "project":
			return map[string]string{"scope": scope, "project_id": rest}, nil
		case scope == "environment":
			return map[string]string{"scope": scope, "environment": rest}, nil
		}
		return nil, fmt.Errorf("expected project/<project_id> or environment/<name>, got %q", id)
	},
}

func (f *parseIDFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = "parse_id"
}

func (f *parseIDFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Summary:             "Split an import id into the attributes that name the resource",
		MarkdownDescription: "Splits the import id of an Unrent resource into the attributes of its identity, e.g. `provider::unrent::parse_id(\"unrent_service\", \"production/web\")` is `{ environment = \"production\", name = \"web\" }`. Fails for an unknown resource type or an id of the wrong shape.",
		Parameters: []function.Parameter{
			function.StringParameter{Name: "resource_type", MarkdownDescription: "The resource type, e.g. `unrent_service`."},
			function.StringParameter{Name: "id", MarkdownDescription: "The import id, as `tofu import` takes it."},
		},
		Return: function.MapReturn{ElementType: types.StringType},
	}
}

// parseIDSplit is the function's logic: the identity values of id for resource type typ.
func parseIDSplit(ctx context.Context, resources []func() resource.Resource, typ, id string) (map[string]string, error) {
	var known []string
	for _, newR := range resources {
		r := newR()
		var md resource.MetadataResponse
		r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "unrent"}, &md)
		w, ok := r.(*identified)
		if !ok {
			continue
		}
		known = append(known, md.TypeName)
		if md.TypeName != typ {
			continue
		}
		if w.importID != nil {
			inv, ok := parseIDInverse[typ]
			if !ok {
				return nil, fmt.Errorf("%s: its import id cannot be split", typ)
			}
			return inv(id)
		}
		parts := strings.Split(id, "/")
		names := make([]string, len(w.attrs))
		for i, a := range w.attrs {
			names[i] = "<" + a.name + ">"
		}
		if len(parts) != len(w.attrs) {
			return nil, fmt.Errorf("%s: expected %s, got %q", typ, strings.Join(names, "/"), id)
		}
		out := map[string]string{}
		for i, a := range w.attrs {
			if parts[i] == "" {
				return nil, fmt.Errorf("%s: expected %s, got %q", typ, strings.Join(names, "/"), id)
			}
			out[a.name] = parts[i]
		}
		return out, nil
	}
	sort.Strings(known)
	return nil, fmt.Errorf("unknown resource type %q (one of %s)", typ, strings.Join(known, ", "))
}

func (f *parseIDFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var typ, id string
	resp.Error = function.ConcatFuncErrors(resp.Error, req.Arguments.Get(ctx, &typ, &id))
	if resp.Error != nil {
		return
	}
	out, err := parseIDSplit(ctx, f.resources(ctx), typ, id)
	if err != nil {
		resp.Error = function.NewFuncError(err.Error())
		return
	}
	resp.Error = function.ConcatFuncErrors(resp.Error, resp.Result.Set(ctx, out))
}
