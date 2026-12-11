package provider

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// exportList runs one list resource over the protocol: each result's display name, identity and (with
// includeResource) resource object.
type exportListed struct {
	display  string
	identity map[string]string
	resource map[string]tftypes.Value
}

func exportList(t *testing.T, srv tfprotov6.ProviderServer, schemas *tfprotov6.GetProviderSchemaResponse, typ string, env string, include bool, limit int64) ([]exportListed, []*tfprotov6.Diagnostic) {
	t.Helper()
	ctx := context.Background()
	set := map[string]tftypes.Value{}
	if env != "" {
		set["environment"] = tftypes.NewValue(tftypes.String, env)
	}
	cfg := exportDynamic(t, schemas.ListResourceSchemas[typ].ValueType(), set)
	ids, err := srv.GetResourceIdentitySchemas(ctx, &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		t.Fatal(err)
	}
	idType := ids.IdentitySchemas[typ].ValueType()
	stream, err := srv.(tfprotov6.ProviderServerWithListResource).ListResource(ctx, &tfprotov6.ListResourceRequest{TypeName: typ, Config: cfg, IncludeResource: include, Limit: limit})
	if err != nil {
		t.Fatal(err)
	}
	var out []exportListed
	var diags []*tfprotov6.Diagnostic
	for r := range stream.Results {
		diags = append(diags, r.Diagnostics...)
		if r.Identity == nil {
			continue
		}
		l := exportListed{display: r.DisplayName, identity: map[string]string{}}
		for k, v := range exportDecode(t, idType, r.Identity.IdentityData) {
			l.identity[k] = exportString(t, v)
		}
		if r.Resource != nil {
			l.resource = exportDecode(t, schemas.ResourceSchemas[typ].ValueType(), r.Resource)
		}
		out = append(out, l)
	}
	return out, diags
}

// P22 F: `terraform query` lists services, databases and domains with their identities; with include_resource each
// object is exactly what import reads; www pairs are part of their apex; the environment filter and limit apply.
func TestListResourcesForQuery(t *testing.T) {
	f := newFakeAPI(t)
	exportFakeOrg(f)
	srv, schemas := exportServer(t, f, "5s")
	for _, typ := range []string{"unrent_service", "unrent_database", "unrent_domain"} {
		if _, ok := schemas.ListResourceSchemas[typ]; !ok {
			t.Fatalf("no list resource %s (have %v)", typ, schemas.ListResourceSchemas)
		}
	}

	got, diags := exportList(t, srv, schemas, "unrent_service", "", false, 0)
	exportNoErrors(t, "list services", diags)
	var names []string
	for _, g := range got {
		names = append(names, g.display)
		if g.identity["environment"]+"/"+g.identity["name"] != g.display || g.resource != nil {
			t.Errorf("service %+v", g)
		}
	}
	if strings.Join(names, " ") != "production/web production/worker staging/web" {
		t.Fatalf("services %v", names)
	}

	got, diags = exportList(t, srv, schemas, "unrent_service", "production", true, 1)
	exportNoErrors(t, "list production services with resources", diags)
	if len(got) != 1 || got[0].display != "production/web" {
		t.Fatalf("limit 1 in production: %+v", got)
	}
	r := got[0].resource
	if exportString(t, r["image"]) != "ghcr.io/acme/web:1.4.2" || exportString(t, r["server_id"]) != svcAgent || exportString(t, r["id"]) != "production/web" {
		t.Errorf("service object as import reads it: image %v server %v id %v", r["image"], r["server_id"], r["id"])
	}

	got, diags = exportList(t, srv, schemas, "unrent_database", "", true, 0)
	exportNoErrors(t, "list databases", diags)
	if len(got) != 1 || got[0].display != "production/shop" || exportString(t, got[0].resource["engine"]) != "postgres" || exportString(t, got[0].resource["version"]) != "17" {
		t.Fatalf("databases %+v", got)
	}

	got, diags = exportList(t, srv, schemas, "unrent_domain", "", true, 0)
	exportNoErrors(t, "list domains", diags)
	if len(got) != 2 || got[0].identity["host"] != "app.example.com" || got[1].identity["host"] != "staging.example.com" {
		t.Fatalf("domains (www.app.example.com belongs to its apex): %+v", got)
	}
	var www bool
	if err := got[0].resource["www"].As(&www); err != nil || !www {
		t.Errorf("app.example.com should read www = true: %v", got[0].resource["www"])
	}

	// A refusal of the API is a diagnostic, not an empty list.
	f.handle("listDatabases", func(f *fakeAPI, r req) (int, any) { return 403, map[string]any{"error": "insufficient_scope"} })
	if got, diags = exportList(t, srv, schemas, "unrent_database", "", false, 0); len(got) != 0 || len(diags) == 0 || diags[0].Severity != tfprotov6.DiagnosticSeverityError {
		t.Fatalf("a refused list: %+v %+v", got, diags)
	}
}

// P22 F: the functions, list resources and actions the roadmap lists (docs/terraform-v2.md §3.F), each list on a
// resource with an identity.
func TestExportFunctionsListsAndActions(t *testing.T) {
	resp := schemas(t)
	var fns, lists, actions []string
	for k := range resp.Functions {
		fns = append(fns, k)
	}
	for k := range resp.ListResourceSchemas {
		lists = append(lists, k)
		if _, ok := resp.ResourceSchemas[k]; !ok {
			t.Errorf("list %s has no resource", k)
		}
	}
	for k := range resp.ActionSchemas {
		actions = append(actions, k)
	}
	sort.Strings(fns)
	sort.Strings(lists)
	sort.Strings(actions)
	if got := strings.Join(fns, " ") + " | " + strings.Join(lists, " ") + " | " + strings.Join(actions, " "); got != "parse_id seal | unrent_database unrent_domain unrent_service | unrent_database_backup unrent_database_drill unrent_environment_reseal unrent_service_restart unrent_service_rollback unrent_volume_backup unrent_volume_drill" {
		t.Fatalf("functions | lists | actions: %s", got)
	}
}
