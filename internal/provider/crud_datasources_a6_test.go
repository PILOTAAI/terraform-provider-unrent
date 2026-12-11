package provider

// P22 A6 (docs/terraform-v2.md): the read-only data sources over the API's list and detail operations, each driven
// through a real OpenTofu run against the fake API with the shapes the control plane answers (src/workloads.ts
// serviceSummary and deployment, src/data.ts databaseView, src/envmodel/do.ts templates and resolved,
// src/templates/catalog.ts summary and the catalog's Template, src/sandboxes/do.ts view).

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const (
	a6Web    = "agt_00000000000000000101"
	a6Db     = "agt_00000000000000000102"
	a6Digest = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
)

// ---------------------------------------------------------------- unrent_services

func a6Services() []map[string]any {
	dep := map[string]any{"id": "dep_0000000000000000000a", "env": "production", "service": "web", "kind": "deploy", "state": "succeeded", "source": nil, "digest": a6Digest, "config_version": 3,
		"requested_by": map[string]any{"id": "usr_00000000000000000001", "name": "Ada"}, "created_at": 1763600000000, "finished_at": 1763600060000, "error": nil}
	return []map[string]any{
		{"env": "production", "name": "api", "agent_id": a6Web, "server_name": "web-1", "image": "ghcr.io/acme/api:2.0", "port": 8080, "state": "running",
			"live": map[string]any{"digest": a6Digest, "release": "r7", "config_version": 3, "deployed_at": 1763600060000}, "last_deployment": dep,
			"source": map[string]any{"type": "image", "registry_credential": nil}},
		// Never deployed, on a server that has not reported its hostname.
		{"env": "production", "name": "worker", "agent_id": a6Db, "server_name": nil, "image": "ghcr.io/acme/worker:1.0", "port": 9000, "state": "never_deployed",
			"live": nil, "last_deployment": nil, "source": map[string]any{"type": "github", "installation_id": 1, "repo_id": 2, "full_name": "acme/worker"}},
		{"env": "staging", "name": "api", "agent_id": a6Web, "server_name": "web-1", "image": "ghcr.io/acme/api:2.1", "port": 8080, "state": "deploying",
			"live": nil, "last_deployment": nil, "source": map[string]any{"type": "image", "registry_credential": nil}},
	}
}

func a6FakeServices(f *fakeAPI) {
	f.handle("listServices", func(f *fakeAPI, r req) (int, any) {
		out := []map[string]any{}
		for _, s := range a6Services() {
			if e := r.Q.Get("env"); e == "" || s["env"] == e {
				out = append(out, s)
			}
		}
		return 200, map[string]any{"services": out}
	})
}

func TestA6ServicesDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a6FakeServices(f)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `
data "unrent_services" "all" {}
data "unrent_services" "production" { environment = "production" }
data "unrent_services" "empty" { environment = "qa" }
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.unrent_services.all", "services.#", "3"),
					resource.TestCheckResourceAttr("data.unrent_services.all", "services.2.id", "staging/api"),
					resource.TestCheckResourceAttr("data.unrent_services.all", "services.2.state", "deploying"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.#", "2"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.id", "production/api"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.environment", "production"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.name", "api"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.server_id", a6Web),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.server_name", "web-1"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.image", "ghcr.io/acme/api:2.0"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.port", "8080"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.state", "running"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.live_digest", a6Digest),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.0.source_type", "image"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.1.state", "never_deployed"),
					resource.TestCheckResourceAttr("data.unrent_services.production", "services.1.source_type", "github"),
					resource.TestCheckNoResourceAttr("data.unrent_services.production", "services.1.server_name"),
					resource.TestCheckNoResourceAttr("data.unrent_services.production", "services.1.live_digest"),
					resource.TestCheckResourceAttr("data.unrent_services.empty", "services.#", "0"),
				),
			},
			// Plan-time validation (not the last step: the post-test destroy runs the last configuration).
			{Config: f.providerConfig() + `data "unrent_services" "x" { environment = "Prod" }`, ExpectError: regexp.MustCompile(`lower-case letters`)},
			{Config: f.providerConfig() + `data "unrent_services" "x" {}`, Check: resource.TestCheckResourceAttr("data.unrent_services.x", "services.#", "3")},
		},
	})
}

// ---------------------------------------------------------------- unrent_databases

func a6FakeDatabases(f *fakeAPI) {
	f.handle("listDatabases", func(f *fakeAPI, r req) (int, any) {
		all := []map[string]any{
			{"env": "production", "name": "shop", "agent_id": a6Db, "engine": "postgres", "version": "18", "memory_mb": 1024, "state": "ready", "created_at": 1763000000000,
				"storage": map[string]any{"id": "r2", "kind": "s3", "provider": "cloudflare-r2", "offsite": true}, "pending_storage": nil, "storage_error": nil,
				"last_backup_at": 1763600000000, "last_wal_at": 1763600100000, "next_backup_at": 1763686400000, "last_failure": nil, "last_failure_at": nil,
				"health": map[string]any{"status": "ok", "reason": nil, "rpo_seconds": 60, "rpo_target_seconds": 300}, "error": nil, "links": []string{"api", "worker"},
				"connection": map[string]any{"plain": map[string]string{"PGHOST": "shop.internal", "PGUSER": "shop"}, "secret_names": []string{"PGPASSWORD"}, "version": 1, "updated_at": 1763000000000},
				"drill":      nil, "restore": nil},
			// Failed at creation: never backed up, no links, local storage.
			{"env": "staging", "name": "cache", "agent_id": a6Db, "engine": "valkey", "version": "8", "memory_mb": 256, "state": "failed", "created_at": 1763100000000,
				"storage": map[string]any{"id": "local", "kind": "file", "provider": "local", "offsite": false}, "pending_storage": nil, "storage_error": nil,
				"last_backup_at": nil, "last_wal_at": nil, "next_backup_at": nil, "last_failure": nil, "last_failure_at": nil,
				"health": map[string]any{"status": "unknown", "reason": "the server has not reported backup health recently", "rpo_seconds": nil, "rpo_target_seconds": 300},
				"error":  "db.create failed: port in use", "links": []string{}, "connection": nil, "drill": nil, "restore": nil},
		}
		out := []map[string]any{}
		for _, d := range all {
			if e := r.Q.Get("env"); e == "" || d["env"] == e {
				out = append(out, d)
			}
		}
		return 200, map[string]any{"databases": out}
	})
}

func TestA6DatabasesDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a6FakeDatabases(f)
	const all, stg = "data.unrent_databases.all", "data.unrent_databases.staging"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `
data "unrent_databases" "all" {}
data "unrent_databases" "staging" { environment = "staging" }
`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(all, "databases.#", "2"),
				resource.TestCheckResourceAttr(all, "databases.0.id", "production/shop"),
				resource.TestCheckResourceAttr(all, "databases.0.environment", "production"),
				resource.TestCheckResourceAttr(all, "databases.0.name", "shop"),
				resource.TestCheckResourceAttr(all, "databases.0.server_id", a6Db),
				resource.TestCheckResourceAttr(all, "databases.0.engine", "postgres"),
				resource.TestCheckResourceAttr(all, "databases.0.version", "18"),
				resource.TestCheckResourceAttr(all, "databases.0.memory_mb", "1024"),
				resource.TestCheckResourceAttr(all, "databases.0.state", "ready"),
				resource.TestCheckResourceAttr(all, "databases.0.storage_id", "r2"),
				resource.TestCheckResourceAttr(all, "databases.0.offsite", "true"),
				resource.TestCheckResourceAttr(all, "databases.0.health", "ok"),
				resource.TestCheckNoResourceAttr(all, "databases.0.health_reason"),
				resource.TestCheckResourceAttr(all, "databases.0.last_backup_at", "2025-11-20T00:53:20Z"),
				resource.TestCheckResourceAttr(all, "databases.0.created_at", "2025-11-13T02:13:20Z"),
				resource.TestCheckResourceAttr(all, "databases.0.links.#", "2"),
				resource.TestCheckResourceAttr(all, "databases.0.links.1", "worker"),
				resource.TestCheckNoResourceAttr(all, "databases.0.error"),
				// No connection details (host, user) or secret names in the data source.
				resource.TestCheckNoResourceAttr(all, "databases.0.connection"),
				resource.TestCheckResourceAttr(stg, "databases.#", "1"),
				resource.TestCheckResourceAttr(stg, "databases.0.id", "staging/cache"),
				resource.TestCheckResourceAttr(stg, "databases.0.engine", "valkey"),
				resource.TestCheckResourceAttr(stg, "databases.0.state", "failed"),
				resource.TestCheckResourceAttr(stg, "databases.0.error", "db.create failed: port in use"),
				resource.TestCheckResourceAttr(stg, "databases.0.offsite", "false"),
				resource.TestCheckResourceAttr(stg, "databases.0.health", "unknown"),
				resource.TestCheckResourceAttr(stg, "databases.0.health_reason", "the server has not reported backup health recently"),
				resource.TestCheckNoResourceAttr(stg, "databases.0.last_backup_at"),
				resource.TestCheckResourceAttr(stg, "databases.0.links.#", "0"),
			),
		}},
	})
}

// ---------------------------------------------------------------- unrent_deployments

func a6FakeDeployments(f *fakeAPI) {
	who := map[string]any{"id": "usr_00000000000000000001", "name": "Ada"}
	all := []map[string]any{
		// Running (no end yet), held for approval earlier.
		{"id": "dep_00000000000000000003", "env": "production", "service": "api", "kind": "deploy", "state": "deploying", "source": "ghcr.io/acme/api:2.1", "digest": nil, "config_version": nil,
			"requested_by": map[string]any{"id": "tok_ci", "name": "GitHub Actions"}, "created_at": 1763600200000, "finished_at": nil, "error": nil},
		{"id": "dep_00000000000000000002", "env": "staging", "service": "api", "kind": "config", "state": "failed", "source": nil, "digest": a6Digest, "config_version": 4,
			"requested_by": who, "created_at": 1763600100000, "finished_at": 1763600130000, "error": "health check failed: GET /health 503"},
		{"id": "dep_00000000000000000001", "env": "production", "service": "worker", "kind": "rollback", "state": "succeeded", "source": nil, "digest": a6Digest, "config_version": 3,
			"requested_by": who, "created_at": 1763600000000, "finished_at": 1763600060000, "error": nil},
	}
	f.handle("listDeployments", func(f *fakeAPI, r req) (int, any) {
		out := []map[string]any{}
		for _, d := range all {
			if (r.Q.Get("env") == "" || d["env"] == r.Q.Get("env")) && (r.Q.Get("service") == "" || d["service"] == r.Q.Get("service")) {
				out = append(out, d)
			}
		}
		return 200, map[string]any{"deployments": out}
	})
}

func TestA6DeploymentsDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a6FakeDeployments(f)
	const all, prod, api, prodAPI = "data.unrent_deployments.all", "data.unrent_deployments.production", "data.unrent_deployments.api", "data.unrent_deployments.production_api"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `
data "unrent_deployments" "all" {}
data "unrent_deployments" "production" { environment = "production" }
data "unrent_deployments" "api" { service = "api" }
data "unrent_deployments" "production_api" {
  environment = "production"
  service     = "api"
}
`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(all, "deployments.#", "3"),
				resource.TestCheckResourceAttr(all, "deployments.1.id", "dep_00000000000000000002"),
				resource.TestCheckResourceAttr(all, "deployments.1.environment", "staging"),
				resource.TestCheckResourceAttr(all, "deployments.1.service", "api"),
				resource.TestCheckResourceAttr(all, "deployments.1.kind", "config"),
				resource.TestCheckResourceAttr(all, "deployments.1.state", "failed"),
				resource.TestCheckResourceAttr(all, "deployments.1.digest", a6Digest),
				resource.TestCheckResourceAttr(all, "deployments.1.config_version", "4"),
				resource.TestCheckResourceAttr(all, "deployments.1.created_at", "2025-11-20T00:55:00Z"),
				resource.TestCheckResourceAttr(all, "deployments.1.finished_at", "2025-11-20T00:55:30Z"),
				resource.TestCheckResourceAttr(all, "deployments.1.error", "health check failed: GET /health 503"),
				resource.TestCheckResourceAttr(all, "deployments.1.requested_by", "Ada"),
				resource.TestCheckNoResourceAttr(all, "deployments.1.source"),
				resource.TestCheckResourceAttr(prod, "deployments.#", "2"),
				resource.TestCheckResourceAttr(prod, "deployments.0.id", "dep_00000000000000000003"),
				resource.TestCheckResourceAttr(prod, "deployments.0.source", "ghcr.io/acme/api:2.1"),
				resource.TestCheckResourceAttr(prod, "deployments.0.requested_by", "GitHub Actions"),
				resource.TestCheckNoResourceAttr(prod, "deployments.0.digest"),
				resource.TestCheckNoResourceAttr(prod, "deployments.0.config_version"),
				resource.TestCheckNoResourceAttr(prod, "deployments.0.finished_at"),
				resource.TestCheckNoResourceAttr(prod, "deployments.0.error"),
				resource.TestCheckResourceAttr(prod, "deployments.1.kind", "rollback"),
				resource.TestCheckResourceAttr(api, "deployments.#", "2"),
				resource.TestCheckResourceAttr(prodAPI, "deployments.#", "1"),
				resource.TestCheckResourceAttr(prodAPI, "deployments.0.id", "dep_00000000000000000003"),
			),
		}},
	})
}

// ---------------------------------------------------------------- unrent_environment_templates

const a6Project = "prj_00000000000000000008"

func a6FakeEnvironmentTemplates(f *fakeAPI) {
	f.handle("listEnvironmentTemplates", func(f *fakeAPI, r req) (int, any) {
		switch r.P["project"] {
		case a6Project:
			return 200, map[string]any{"max": 20, "templates": []map[string]any{
				{"id": "etp_00000000000000000001", "project": a6Project, "name": "Shop base", "from_env": "shop-staging", "created_by": "usr_00000000000000000001", "created_at": 1763000000000,
					"services": []string{"api", "web"}, "databases": []string{"shop"}, "secret_names": []string{"STRIPE_KEY"}},
				// Saved from an environment that is gone since.
				{"id": "etp_00000000000000000002", "project": a6Project, "name": "Empty", "from_env": nil, "created_by": "usr_00000000000000000002", "created_at": 1763100000000,
					"services": []string{}, "databases": []string{}, "secret_names": []string{}},
			}}
		case "prj_default":
			return 200, map[string]any{"max": 20, "templates": []any{}}
		}
		return notFound()
	})
}

func TestA6EnvironmentTemplatesDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a6FakeEnvironmentTemplates(f)
	const ds = "data.unrent_environment_templates.shop"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `
data "unrent_environment_templates" "shop" { project_id = "` + a6Project + `" }
data "unrent_environment_templates" "default" { project_id = "prj_default" }
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(ds, "templates.#", "2"),
					resource.TestCheckResourceAttr(ds, "templates.0.id", "etp_00000000000000000001"),
					resource.TestCheckResourceAttr(ds, "templates.0.name", "Shop base"),
					resource.TestCheckResourceAttr(ds, "templates.0.from_environment", "shop-staging"),
					resource.TestCheckResourceAttr(ds, "templates.0.created_by", "usr_00000000000000000001"),
					resource.TestCheckResourceAttr(ds, "templates.0.created_at", "2025-11-13T02:13:20Z"),
					resource.TestCheckResourceAttr(ds, "templates.0.services.#", "2"),
					resource.TestCheckResourceAttr(ds, "templates.0.services.1", "web"),
					resource.TestCheckResourceAttr(ds, "templates.0.databases.0", "shop"),
					resource.TestCheckResourceAttr(ds, "templates.0.secret_names.0", "STRIPE_KEY"),
					resource.TestCheckNoResourceAttr(ds, "templates.1.from_environment"),
					resource.TestCheckResourceAttr(ds, "templates.1.services.#", "0"),
					resource.TestCheckResourceAttr("data.unrent_environment_templates.default", "templates.#", "0"),
				),
			},
			// Plan-time validation (not the last step: the post-test destroy runs the last configuration).
			{Config: f.providerConfig() + `data "unrent_environment_templates" "x" { project_id = "shop" }`, ExpectError: regexp.MustCompile(`a project id`)},
			// An unknown project is an error naming it, not an empty list.
			{
				Config:      f.providerConfig() + `data "unrent_environment_templates" "x" { project_id = "prj_00000000000000000099" }`,
				ExpectError: regexp.MustCompile(`No project prj_00000000000000000099`),
			},
		},
	})
}

// ---------------------------------------------------------------- unrent_templates and unrent_template

func a6Template(id, name, category, status string) map[string]any {
	return map[string]any{
		"id": id, "version": 3, "name": name, "category": category, "description": name + " for your team.", "website": "https://" + id + ".example", "source": "https://github.com/x/" + id,
		"license": "MIT", "logo": map[string]any{"text": "Um", "tone": "slate"}, "tags": []string{category, "privacy"}, "status": status, "setup_gate": false,
		"architectures": []string{"amd64", "arm64"}, "resources": map[string]any{"memory_mb": 1024, "disk_mb": 1500},
		"databases": []map[string]any{{"id": "db", "engine": "postgres", "version": "18", "memory_mb": 512}},
		"variables": []map[string]any{
			{"name": "ADMIN_PASSWORD", "label": "Admin password", "description": "Shown to you once.", "type": "secret", "generate": map[string]any{"bytes": 18, "encoding": "base64url"}, "credential": true},
			{"name": "APP_SECRET", "label": "App secret", "type": "secret", "generate": map[string]any{"bytes": 32, "encoding": "hex"}},
			{"name": "LOG_LEVEL", "label": "Log level", "type": "enum", "values": []string{"info", "debug"}, "default": "info"},
			{"name": "SMTP_HOST", "label": "SMTP host", "type": "hostname", "optional": true},
			{"name": "SITE_NAME", "label": "Site name", "type": "string", "required": true},
		},
		"notes":    "Sign in as admin.",
		"services": []map[string]any{{"name": id, "image": "ghcr.io/x/" + id + ":3.5.0@" + a6Digest, "environment": map[string]any{"HOSTNAME": "0.0.0.0"}, "port": 3000, "public": true, "health": map[string]any{"type": "http", "path": "/api/heartbeat"}}},
		"ports":    []map[string]any{{"service": id, "port": 3000, "public": true}}, "persistent_paths": []any{}, "images": []string{"ghcr.io/x/" + id + ":3.5.0@" + a6Digest},
		"compose": "services: {}\n", "digest": a6Digest, "verified": map[string]any{"date": "2026-11-18", "sources": []string{"https://docs.example"}}, "manifest": 2,
	}
}

func a6Summary(t map[string]any) map[string]any {
	s := map[string]any{"manifest": 2, "private": false, "egress": "none", "configured": false}
	for _, k := range []string{"id", "version", "name", "category", "description", "logo", "tags", "status", "setup_gate", "architectures", "resources", "databases", "website"} {
		s[k] = t[k]
	}
	return s
}

func a6FakeTemplates(f *fakeAPI) {
	published := []map[string]any{a6Template("umami", "Umami", "analytics", "published"), a6Template("gitea", "Gitea", "devtools", "published")}
	published[1]["databases"] = []map[string]any{}
	published[1]["resources"] = map[string]any{"memory_mb": 512}
	servers := []map[string]any{{"id": a6Web, "name": "web-1", "connected": true, "recipient": "age1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq"}}
	f.handle("listTemplates", func(f *fakeAPI, r req) (int, any) {
		out := []map[string]any{}
		for _, t := range published {
			if q := r.Q.Get("q"); q != "" && !regexp.MustCompile("(?i)"+regexp.QuoteMeta(q)).MatchString(t["name"].(string)+" "+t["description"].(string)) {
				continue
			}
			if c := r.Q.Get("category"); c != "" && t["category"] != c {
				continue
			}
			out = append(out, a6Summary(t))
		}
		return 200, map[string]any{"digest": "sha256:catalog", "count": 2, "published": 2, "servers": servers, "templates": out,
			"categories": []map[string]any{{"id": "analytics", "label": "Analytics", "count": 1}, {"id": "devtools", "label": "Developer tools", "count": 1}}}
	})
	f.handle("getTemplate", func(f *fakeAPI, r req) (int, any) {
		switch r.P["template"] {
		case "umami":
			t := published[0]
			// The API drops secret-bearing keys (noSecrets): a service's secrets map never arrives.
			return 200, map[string]any{"template": t, "servers": servers}
		case "gitea":
			return 200, map[string]any{"template": published[1], "servers": servers}
		case "plausible":
			return 404, map[string]any{"error": "plausible is quarantined: its nightly checks are failing, and it is published again once they pass three nights in a row"}
		}
		return 404, map[string]any{"error": "not found"}
	})
}

func TestA6TemplatesDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a6FakeTemplates(f)
	const all, q, cat = "data.unrent_templates.all", "data.unrent_templates.analytics_query", "data.unrent_templates.devtools"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `
data "unrent_templates" "all" {}
data "unrent_templates" "analytics_query" { query = "web analytics" }
data "unrent_templates" "devtools" { category = "devtools" }
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(all, "digest", "sha256:catalog"),
					resource.TestCheckResourceAttr(all, "templates.#", "2"),
					resource.TestCheckResourceAttr(all, "templates.0.id", "umami"),
					resource.TestCheckResourceAttr(all, "templates.0.version", "3"),
					resource.TestCheckResourceAttr(all, "templates.0.name", "Umami"),
					resource.TestCheckResourceAttr(all, "templates.0.category", "analytics"),
					resource.TestCheckResourceAttr(all, "templates.0.status", "published"),
					resource.TestCheckResourceAttr(all, "templates.0.description", "Umami for your team."),
					resource.TestCheckResourceAttr(all, "templates.0.website", "https://umami.example"),
					resource.TestCheckResourceAttr(all, "templates.0.tags.#", "2"),
					resource.TestCheckResourceAttr(all, "templates.0.memory_mb", "1024"),
					resource.TestCheckResourceAttr(all, "templates.0.disk_mb", "1500"),
					resource.TestCheckResourceAttr(all, "templates.0.databases.#", "1"),
					resource.TestCheckResourceAttr(all, "templates.0.databases.0.engine", "postgres"),
					resource.TestCheckResourceAttr(all, "templates.0.databases.0.version", "18"),
					resource.TestCheckNoResourceAttr(all, "templates.1.disk_mb"),
					resource.TestCheckResourceAttr(all, "templates.1.databases.#", "0"),
					resource.TestCheckResourceAttr(all, "categories.#", "2"),
					resource.TestCheckResourceAttr(all, "categories.1.id", "devtools"),
					resource.TestCheckResourceAttr(all, "categories.1.label", "Developer tools"),
					resource.TestCheckResourceAttr(all, "categories.1.count", "1"),
					resource.TestCheckResourceAttr(q, "templates.#", "0"),
					resource.TestCheckResourceAttr(cat, "templates.#", "1"),
					resource.TestCheckResourceAttr(cat, "templates.0.id", "gitea"),
				),
			},
			// The query goes to the API as q (the fake searches name and description).
			{
				Config: f.providerConfig() + `data "unrent_templates" "analytics_query" { query = "privacy-focused" }` + "\n" + `data "unrent_templates" "a" { query = "for your" }`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(q, "templates.#", "0"),
					resource.TestCheckResourceAttr("data.unrent_templates.a", "templates.#", "2"),
				),
			},
			// Plan-time validation (not the last step: the post-test destroy runs the last configuration).
			{Config: f.providerConfig() + `data "unrent_templates" "x" { category = "AI" }`, ExpectError: regexp.MustCompile(`category`)},
			{Config: f.providerConfig() + `data "unrent_templates" "x" { category = "analytics" }`, Check: resource.TestCheckResourceAttr("data.unrent_templates.x", "templates.0.id", "umami")},
		},
	})
}

func TestA6TemplateDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a6FakeTemplates(f)
	const ds = "data.unrent_template.umami"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `
data "unrent_template" "umami" { id = "umami" }
data "unrent_template" "gitea" { id = "gitea" }
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(ds, "name", "Umami"),
					resource.TestCheckResourceAttr(ds, "version", "3"),
					resource.TestCheckResourceAttr(ds, "category", "analytics"),
					resource.TestCheckResourceAttr(ds, "description", "Umami for your team."),
					resource.TestCheckResourceAttr(ds, "status", "published"),
					resource.TestCheckResourceAttr(ds, "license", "MIT"),
					resource.TestCheckResourceAttr(ds, "notes", "Sign in as admin."),
					resource.TestCheckResourceAttr(ds, "setup_gate", "false"),
					resource.TestCheckResourceAttr(ds, "memory_mb", "1024"),
					resource.TestCheckResourceAttr(ds, "digest", a6Digest),
					resource.TestCheckResourceAttr(ds, "images.#", "1"),
					resource.TestCheckResourceAttr(ds, "ports.0.service", "umami"),
					resource.TestCheckResourceAttr(ds, "ports.0.port", "3000"),
					resource.TestCheckResourceAttr(ds, "ports.0.public", "true"),
					resource.TestCheckResourceAttr(ds, "databases.0.id", "db"),
					resource.TestCheckResourceAttr(ds, "variables.#", "5"),
					resource.TestCheckResourceAttr(ds, "variables.0.name", "ADMIN_PASSWORD"),
					resource.TestCheckResourceAttr(ds, "variables.0.label", "Admin password"),
					resource.TestCheckResourceAttr(ds, "variables.0.description", "Shown to you once."),
					resource.TestCheckResourceAttr(ds, "variables.0.type", "secret"),
					resource.TestCheckResourceAttr(ds, "variables.0.secret", "true"),
					resource.TestCheckResourceAttr(ds, "variables.0.generated", "true"),
					resource.TestCheckResourceAttr(ds, "variables.0.credential", "true"),
					resource.TestCheckNoResourceAttr(ds, "variables.0.default"),
					resource.TestCheckResourceAttr(ds, "variables.1.credential", "false"),
					resource.TestCheckResourceAttr(ds, "variables.2.type", "enum"),
					resource.TestCheckResourceAttr(ds, "variables.2.default", "info"),
					resource.TestCheckResourceAttr(ds, "variables.2.values.#", "2"),
					resource.TestCheckResourceAttr(ds, "variables.2.secret", "false"),
					resource.TestCheckResourceAttr(ds, "variables.2.generated", "false"),
					resource.TestCheckNoResourceAttr(ds, "variables.2.description"),
					resource.TestCheckResourceAttr(ds, "variables.3.optional", "true"),
					resource.TestCheckResourceAttr(ds, "variables.3.required", "false"),
					resource.TestCheckNoResourceAttr(ds, "variables.3.values"),
					resource.TestCheckResourceAttr(ds, "variables.4.required", "true"),
					// The whole definition as compact JSON, the Compose file included.
					resource.TestMatchResourceAttr(ds, "definition", regexp.MustCompile(`^\{"architectures":\["amd64","arm64"\],.*"compose":"services: \{\}\\n",.*"id":"umami",.*"website":"https://umami.example"\}$`)),
					resource.TestCheckNoResourceAttr("data.unrent_template.gitea", "disk_mb"),
					resource.TestCheckResourceAttr("data.unrent_template.gitea", "databases.#", "0"),
				),
			},
			// Plan-time validation (not the last step: the post-test destroy runs the last configuration).
			{Config: f.providerConfig() + `data "unrent_template" "x" { id = "Umami" }`, ExpectError: regexp.MustCompile(`template id`)},
			// Unknown, or no longer published: an error naming it, with the API's reason.
			{Config: f.providerConfig() + `data "unrent_template" "x" { id = "plausible" }`, ExpectError: regexp.MustCompile(`404 plausible\s+is\s+quarantined`)},
			{Config: f.providerConfig() + `data "unrent_template" "x" { id = "nope" }`, ExpectError: regexp.MustCompile(`No template nope in the catalog`)},
		},
	})
}

// ---------------------------------------------------------------- unrent_service_config

func a6FakeResolved(f *fakeAPI) {
	f.handle("getResolvedConfig", func(f *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["name"] != "api" {
			return notFound()
		}
		return 200, map[string]any{"env": "production", "service": "api", "project": a6Project, "tier": "production", "version": 5, "applied_version": 4, "vars": []map[string]any{
			{"name": "API_URL", "kind": "plain", "value": "https://api.acme.dev", "from": "service", "version": nil, "updated_by": "usr_00000000000000000001", "updated_at": 1763600000000, "shadows": []string{"environment", "project"}},
			// A secret never has a value.
			{"name": "DATABASE_URL", "kind": "secret", "from": "service", "version": nil, "updated_by": "usr_00000000000000000001", "updated_at": 1763600000000, "shadows": []string{}},
			{"name": "LOG_LEVEL", "kind": "plain", "value": "", "from": "project", "version": 2, "updated_by": "usr_00000000000000000002", "updated_at": 1763500000000, "shadows": []string{}},
			{"name": "STRIPE_KEY", "kind": "ref", "value": "aws-sm://prod/stripe#key", "from": "environment", "version": 1, "updated_by": "usr_00000000000000000002", "updated_at": 1763400000000, "shadows": []string{"project"}},
		}}
	})
}

func TestA6ServiceConfigDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a6FakeResolved(f)
	const ds = "data.unrent_service_config.api"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `
data "unrent_service_config" "api" {
  environment = "production"
  service     = "api"
}
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(ds, "project_id", a6Project),
					resource.TestCheckResourceAttr(ds, "tier", "production"),
					resource.TestCheckResourceAttr(ds, "version", "5"),
					resource.TestCheckResourceAttr(ds, "applied_version", "4"),
					resource.TestCheckResourceAttr(ds, "variables.#", "4"),
					resource.TestCheckResourceAttr(ds, "variables.0.name", "API_URL"),
					resource.TestCheckResourceAttr(ds, "variables.0.kind", "plain"),
					resource.TestCheckResourceAttr(ds, "variables.0.value", "https://api.acme.dev"),
					resource.TestCheckResourceAttr(ds, "variables.0.from", "service"),
					resource.TestCheckResourceAttr(ds, "variables.0.shadows.#", "2"),
					resource.TestCheckResourceAttr(ds, "variables.0.shadows.1", "project"),
					resource.TestCheckResourceAttr(ds, "variables.0.updated_by", "usr_00000000000000000001"),
					resource.TestCheckResourceAttr(ds, "variables.0.updated_at", "2025-11-20T00:53:20Z"),
					resource.TestCheckResourceAttr(ds, "variables.1.kind", "secret"),
					resource.TestCheckNoResourceAttr(ds, "variables.1.value"),
					resource.TestCheckResourceAttr(ds, "variables.1.shadows.#", "0"),
					// An empty plain value is "", not null.
					resource.TestCheckResourceAttr(ds, "variables.2.value", ""),
					resource.TestCheckResourceAttr(ds, "variables.2.from", "project"),
					resource.TestCheckResourceAttr(ds, "variables.3.kind", "ref"),
					resource.TestCheckResourceAttr(ds, "variables.3.value", "aws-sm://prod/stripe#key"),
				),
			},
			{
				Config:      f.providerConfig() + "data \"unrent_service_config\" \"x\" {\n  environment = \"production\"\n  service = \"nope\"\n}\n",
				ExpectError: regexp.MustCompile(`No service nope in production`),
			},
		},
	})
}

// A viewer reads the names and provenance only: the API leaves every value out, and the data source says null.
func TestA6ServiceConfigWithoutValues(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	f.handle("getResolvedConfig", func(f *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"env": "staging", "service": "web", "project": "prj_default", "tier": "staging", "version": 1, "applied_version": nil, "vars": []map[string]any{
			{"name": "API_URL", "kind": "plain", "from": "environment", "version": 1, "updated_by": "usr_00000000000000000001", "updated_at": 1763600000000, "shadows": []string{}},
		}}
	})
	const ds = "data.unrent_service_config.web"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + "data \"unrent_service_config\" \"web\" {\n  environment = \"staging\"\n  service = \"web\"\n}\n",
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckNoResourceAttr(ds, "applied_version"),
				resource.TestCheckResourceAttr(ds, "variables.0.kind", "plain"),
				resource.TestCheckNoResourceAttr(ds, "variables.0.value"),
			),
		}},
	})
}

// ---------------------------------------------------------------- unrent_sandbox

func a6FakeSandbox(f *fakeAPI) {
	f.handle("getSandbox", func(f *fakeAPI, r req) (int, any) {
		switch r.P["sandbox"] {
		case "sbx_00000000000000000001":
			return 200, map[string]any{"sandbox": map[string]any{
				"id": "sbx_00000000000000000001", "env": "b-sbx-checkout-1a2b", "project": a6Project, "task": "Fix the checkout total", "source": "shop-staging", "server": a6Web,
				"state": "open", "status": "live", "branch": "fix-total", "memory_mb": 768,
				"services": []map[string]any{
					{"name": "web", "url": "https://web-b-sbx-checkout-1a2b.acme.unrent.app", "live": true, "deployment": map[string]any{"id": "dep_0000000000000000000b", "state": "succeeded", "error": nil}},
					{"name": "worker", "url": nil, "live": false, "deployment": nil},
				},
				"database": map[string]any{"name": "shop", "from": "shop-staging/shop", "engine": "postgres", "data": "masked", "state": "ready", "error": nil, "masked_columns": 3, "verified": true, "base_backup": nil, "recovered_to": nil},
				"seed":     nil, "missing_secrets": []string{"STRIPE_KEY"}, "created_by": map[string]any{"id": "usr_00000000000000000001", "name": "Ada"}, "client": "Claude Code",
				"created_at": 1763600000000, "expires_at": 1763614400000, "max_at": 1763859200000, "closed_at": nil, "reason": nil,
			}}
		case "sbx_00000000000000000002":
			// Closed: no expiry, no client, its services without URLs.
			return 200, map[string]any{"sandbox": map[string]any{
				"id": "sbx_00000000000000000002", "env": "b-sbx-old-9f9f", "project": "prj_default", "task": "Old task", "source": "staging", "server": a6Web,
				"state": "closed", "status": "closed", "branch": nil, "memory_mb": 256, "services": []any{}, "database": nil, "seed": nil, "missing_secrets": []any{},
				"created_by": map[string]any{"id": "usr_00000000000000000001", "name": "Ada"}, "client": nil, "created_at": 1763000000000, "expires_at": nil, "max_at": 1763259200000,
				"closed_at": 1763010000000, "reason": "closed by Ada",
			}}
		}
		return notFound()
	})
}

func TestA6SandboxDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a6FakeSandbox(f)
	const ds, closed = "data.unrent_sandbox.open", "data.unrent_sandbox.closed"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: f.providerConfig() + `
data "unrent_sandbox" "open" { id = "sbx_00000000000000000001" }
data "unrent_sandbox" "closed" { id = "sbx_00000000000000000002" }
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(ds, "id", "sbx_00000000000000000001"),
					resource.TestCheckResourceAttr(ds, "environment", "b-sbx-checkout-1a2b"),
					resource.TestCheckResourceAttr(ds, "project_id", a6Project),
					resource.TestCheckResourceAttr(ds, "task", "Fix the checkout total"),
					resource.TestCheckResourceAttr(ds, "source", "shop-staging"),
					resource.TestCheckResourceAttr(ds, "server_id", a6Web),
					resource.TestCheckResourceAttr(ds, "state", "open"),
					resource.TestCheckResourceAttr(ds, "status", "live"),
					resource.TestCheckResourceAttr(ds, "client", "Claude Code"),
					resource.TestCheckResourceAttr(ds, "expires_at", "2025-11-20T04:53:20Z"),
					resource.TestCheckResourceAttr(ds, "services.#", "2"),
					resource.TestCheckResourceAttr(ds, "services.0.url", "https://web-b-sbx-checkout-1a2b.acme.unrent.app"),
					resource.TestCheckResourceAttr(ds, "services.0.live", "true"),
					resource.TestCheckNoResourceAttr(ds, "services.1.url"),
					resource.TestCheckResourceAttr(ds, "services.1.live", "false"),
					resource.TestCheckResourceAttr(closed, "state", "closed"),
					resource.TestCheckResourceAttr(closed, "status", "closed"),
					resource.TestCheckNoResourceAttr(closed, "client"),
					resource.TestCheckNoResourceAttr(closed, "expires_at"),
					resource.TestCheckResourceAttr(closed, "services.#", "0"),
				),
			},
			// Plan-time validation (not the last step: the post-test destroy runs the last configuration).
			{Config: f.providerConfig() + `data "unrent_sandbox" "x" { id = "sbx_1" }`, ExpectError: regexp.MustCompile(`a sandbox id`)},
			{Config: f.providerConfig() + `data "unrent_sandbox" "x" { id = "sbx_000000000000000000ff" }`, ExpectError: regexp.MustCompile(`No sandbox sbx_000000000000000000ff`)},
		},
	})
}
