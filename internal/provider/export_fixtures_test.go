package provider

// P22 F: shared fixtures of the export area (list resources, actions, functions, and the `unrent export` round
// trip): an organisation as someone clicked it in the console, and a provider server driven over the plugin
// protocol, so list resources and actions (Terraform 1.14+) are tested without a Terraform binary. Every name starts
// with export.

import (
	"context"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

const exportProject = "prj_shop000000000001"

// exportFakeOrg fills the fake with a project, two environments, three services, a database and two domains (one
// with its www pair), with every read the resources need; list operations read the same collections.
func exportFakeOrg(f *fakeAPI) {
	recipient := svcFakeServices(f).Recipient().String()
	svcFakeDatabases(f)
	svcFakeDatabaseSettings(f)
	svcFakeDomains(f)
	fakeProjects(f)
	envsFakeEnvironments(f)
	exportFakeLists(f)
	f.set("projects", exportProject, map[string]any{"id": exportProject, "name": "Shop", "default": false, "archived": false, "environments": []string{"production", "staging"}})
	for name, tier := range map[string]string{"production": "production", "staging": "staging"} {
		e := envsEnvironment(name, tier)
		e["project"] = exportProject
		f.set("environments", name, e)
	}
	f.set("svc_services", "production/web", svcService("production", "web", "ghcr.io/acme/web:1.4.2", recipient))
	f.set("svc_services", "production/worker", svcService("production", "worker", "ghcr.io/acme/worker:2.0.0", recipient))
	f.set("svc_services", "staging/web", svcService("staging", "web", "ghcr.io/acme/web:1.5.0-rc1", recipient))
	f.set("svc_databases", "production/shop", svcDatabase("production", "shop", "postgres", "17", 1024, "r2"))
	f.mu.Lock()
	f.coll("svc_domains")["app.example.com"] = map[string]any{"host": "app.example.com", "env": "production", "service": "web", "state": "active", "pair": "www.app.example.com",
		"records": []any{map[string]any{"type": "A", "name": "app.example.com", "value": "203.0.113.10"}}}
	f.coll("svc_domains")["www.app.example.com"] = map[string]any{"host": "www.app.example.com", "env": "production", "service": "web", "state": "active", "pair": "app.example.com",
		"records": []any{map[string]any{"type": "CNAME", "name": "www.app.example.com", "value": "app.example.com"}}}
	f.coll("svc_domains")["staging.example.com"] = map[string]any{"host": "staging.example.com", "env": "staging", "service": "web", "state": "pending", "pair": nil,
		"records": []any{map[string]any{"type": "A", "name": "staging.example.com", "value": "203.0.113.11"}}}
	f.mu.Unlock()
}

// exportFakeEgress: production/web's outbound addresses (egressFake's getNetworkServiceEgress; the getJob answered
// before stays) on four servers: svcAgent leaves from an IPv4 address; egressAgent from an IPv6 address with
// on_missing = default and a different change waiting for approval; a third has no setting while its first change
// waits; a fourth has one but its agent is too old for outbound addresses (capable false). Every other service's
// egress answers 404, as a control plane without the operation does.
const (
	exportEgressFirst = "agt_egr00000000000000002"
	exportEgressOld   = "agt_egr00000000000000003"
)

func exportFakeEgress(f *fakeAPI) {
	jobs := f.handlers["getJob"]
	egressFake(f)
	f.handlers["getJob"] = jobs
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.coll("egSvc"), "production/mailer")
	f.coll("egSvc")["production/web"] = map[string]any{"servers": []string{svcAgent, egressAgent, exportEgressFirst, exportEgressOld}, "old": []string{exportEgressOld}}
	waiting := func(id string, setting map[string]any) map[string]any {
		return map[string]any{"job_id": id, "state": "pending_approval", "error": nil, "setting": setting}
	}
	f.coll("egSet")["production/web/"+svcAgent] = map[string]any{"ipv4": "93.184.216.34", "ipv6": nil, "on_missing": "block", "generation": 1, "state": "active"}
	f.coll("egSet")["production/web/"+egressAgent] = map[string]any{"ipv4": nil, "ipv6": "2a01:4f8:c0c:1::2", "on_missing": "default", "generation": 3, "state": "active",
		"pending": waiting("job_export0000000000000001", map[string]any{"ipv4": "93.184.216.35", "ipv6": "2a01:4f8:c0c:1::2", "on_missing": "default", "generation": 4})}
	f.coll("egSet")["production/web/"+exportEgressFirst] = map[string]any{"ipv4": nil, "ipv6": nil, "on_missing": "block", "generation": 1,
		"pending": waiting("job_export0000000000000002", map[string]any{"ipv4": "93.184.216.35", "ipv6": nil, "on_missing": "block", "generation": 1})}
	f.coll("egSet")["production/web/"+exportEgressOld] = map[string]any{"ipv4": "93.184.216.34", "ipv6": nil, "on_missing": "block", "generation": 2, "state": "active"}
}

// exportFakeLists: listProjects, listServices and listDatabases over the fake's collections (by env when asked).
func exportFakeLists(f *fakeAPI) {
	byEnv := func(f *fakeAPI, coll string, r req) []any {
		keys := []string{}
		for k, o := range f.coll(coll) {
			if e := r.Q.Get("env"); e == "" || o["env"] == e {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		out := []any{}
		for _, k := range keys {
			out = append(out, f.coll(coll)[k])
		}
		return out
	}
	f.handle("listServices", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"services": byEnv(f, "svc_services", r)}
	})
	f.handle("listDatabases", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"databases": byEnv(f, "svc_databases", r)}
	})
	f.handle("listProjects", func(f *fakeAPI, r req) (int, any) {
		out := []any{map[string]any{"id": "prj_default", "name": "Default", "default": true, "archived": false, "environments": []string{}}}
		for _, p := range f.coll("projects") {
			out = append(out, p)
		}
		return 200, map[string]any{"projects": out}
	})
}

// exportServer is the provider over the plugin protocol, configured against the fake.
func exportServer(t *testing.T, f *fakeAPI, approvalTimeout string) (tfprotov6.ProviderServer, *tfprotov6.GetProviderSchemaResponse) {
	t.Helper()
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	schemas, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := exportDynamic(t, schemas.Provider.ValueType(), map[string]tftypes.Value{
		"api_url":             tftypes.NewValue(tftypes.String, f.srv.URL),
		"allow_insecure_http": tftypes.NewValue(tftypes.Bool, true),
		"token":               tftypes.NewValue(tftypes.String, "unrent_test_token"),
		"approval_timeout":    tftypes.NewValue(tftypes.String, approvalTimeout),
		"job_timeout":         tftypes.NewValue(tftypes.String, "5s"),
	})
	resp, err := srv.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	exportNoErrors(t, "configure", resp.Diagnostics)
	return srv, schemas
}

// exportDynamic is an object of type typ with these attributes set and every other one null.
func exportDynamic(t *testing.T, typ tftypes.Type, set map[string]tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()
	obj := typ.(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, at := range obj.AttributeTypes {
		if v, ok := set[name]; ok {
			vals[name] = v
		} else {
			vals[name] = tftypes.NewValue(at, nil)
		}
	}
	dv, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, vals))
	if err != nil {
		t.Fatal(err)
	}
	return &dv
}

// exportDecode reads a dynamic value into a map of its attributes.
func exportDecode(t *testing.T, typ tftypes.Type, dv *tfprotov6.DynamicValue) map[string]tftypes.Value {
	t.Helper()
	v, err := dv.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]tftypes.Value{}
	if err := v.As(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func exportString(t *testing.T, v tftypes.Value) string {
	t.Helper()
	var s string
	if v.IsNull() {
		return ""
	}
	if err := v.As(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func exportNoErrors(t *testing.T, what string, diags []*tfprotov6.Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("%s: %s: %s", what, d.Summary, d.Detail)
		}
	}
}

// exportFakeRules: production enforces service rules (srFake's getNetworkServiceRules; the getJob answered before
// stays): api reaches postgres_main on 5432, worker reaches api on 8080 and 9000-9010. staging's are off, so it has
// no resource (docs/service-rules.md §9).
func exportFakeRules(f *fakeAPI) {
	jobs := f.handlers["getJob"]
	srFake(f)
	f.handlers["getJob"] = jobs
	f.mu.Lock()
	defer f.mu.Unlock()
	f.coll("srEnv")["production"] = map[string]any{"mode": "enforce", "intra_service": false, "generation": 2, "rules": []any{
		map[string]any{"from": "api", "to": "postgres_main", "to_type": "database", "protocol": "tcp", "ports": []any{"5432"}},
		map[string]any{"from": "worker", "to": "api", "to_type": "service", "protocol": "tcp", "ports": []any{"8080", "9000-9010"}},
	}}
	f.coll("srEnv")["staging"] = map[string]any{"mode": "off", "intra_service": true, "generation": 0, "rules": []any{}}
}
