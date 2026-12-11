package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// docs/source-import.md: the selection a resource asks for, and what a failed import says.
func TestDatabaseImportSelection(t *testing.T) {
	r := &databaseImportResource{}
	ctx := context.Background()
	list := func(v ...string) types.List { l, _ := types.ListValueFrom(ctx, types.StringType, v); return l }
	m := &databaseImportModel{Schemas: list("public"), Tables: types.ListNull(types.StringType), Exclude: list("public.audit_log"), PlanJSON: types.StringNull(), SkipPolicies: types.BoolValue(true)}
	p, err := r.selection(ctx, m)
	b, _ := json.Marshal(p)
	if err != nil || string(b) != `{"exclude":["public.audit_log"],"policies":"skip","schemas":["public"]}` {
		t.Fatalf("%s %v", b, err)
	}
	m.PlanJSON = types.StringValue(`{"tables":[{"table":"public.orders","where":[{"column":"created_at","op":"last_days","value":365}]}]}`)
	if _, err := r.selection(ctx, m); err == nil {
		t.Error("plan_json with schemas accepted")
	}
	m.Schemas, m.Exclude = types.ListNull(types.StringType), types.ListNull(types.StringType)
	if p, err := r.selection(ctx, m); err != nil || p["policies"] != "skip" || p["tables"] == nil {
		t.Errorf("plan_json: %v %v", p, err)
	}
	m.PlanJSON = types.StringNull()
	if p, err := r.selection(ctx, m); err != nil || p != nil {
		t.Errorf("no selection: %v %v", p, err)
	}
	// Adding (docs/source-import.md §11): write add, with a rule for a listed table and one for a table of a schema.
	rules := func(kv map[string]string) types.Map {
		mm, _ := types.MapValueFrom(ctx, types.StringType, kv)
		return mm
	}
	m.Schemas, m.PlanJSON, m.SkipPolicies = list("public"), types.StringNull(), types.BoolValue(false)
	m.Tables = list("billing.invoices")
	m.Write, m.OnExisting = types.StringValue("add"), rules(map[string]string{"billing.invoices": "upsert", "public.orders": "skip"})
	p, err = r.selection(ctx, m)
	b, _ = json.Marshal(p)
	if err != nil || string(b) != `{"schemas":["public"],"tables":[{"on_existing":"upsert","table":"billing.invoices"},{"on_existing":"skip","table":"public.orders"}],"write":"add"}` {
		t.Fatalf("adding: %s %v", b, err)
	}
	m.OnExisting = rules(map[string]string{"public.orders": "overwrite"})
	if _, err := r.selection(ctx, m); err == nil {
		t.Error("an unknown rule accepted")
	}
	m.Write, m.OnExisting = types.StringValue("replace"), rules(map[string]string{"public.orders": "skip"})
	if _, err := r.selection(ctx, m); err == nil {
		t.Error("on_existing accepted without write add")
	}
	m.Write, m.OnExisting, m.Tables = types.StringNull(), types.MapNull(types.StringType), types.ListNull(types.StringType)
	// Keeping in sync (§12): plan.sync, not with adding.
	m.Sync = types.BoolValue(true)
	if p, err := r.selection(ctx, m); err != nil || p["sync"] != true || p["write"] != nil {
		t.Errorf("sync: %v %v", p, err)
	}
	m.Write = types.StringValue("add")
	if _, err := r.selection(ctx, m); err == nil {
		t.Error("sync with write add accepted")
	}
	m.Write, m.Sync = types.StringNull(), types.BoolNull()
	// A Redis source (§13): key patterns, alone; exclude_keys alone keeps every other key.
	m.Schemas = types.ListNull(types.StringType)
	m.Keys, m.ExcludeKeys = list("user:*", "cart:*"), list("user:tmp:*")
	p, err = r.selection(ctx, m)
	b, _ = json.Marshal(p)
	if err != nil || string(b) != `{"exclude_keys":["user:tmp:*"],"keys":["user:*","cart:*"]}` {
		t.Errorf("keys: %s %v", b, err)
	}
	m.Keys = types.ListNull(types.StringType)
	if p, err := r.selection(ctx, m); err != nil || fmt.Sprint(p["keys"]) != "[*]" {
		t.Errorf("exclude_keys alone: %v %v", p, err)
	}
	m.Tables = list("public.orders")
	if _, err := r.selection(ctx, m); err == nil {
		t.Error("keys with tables accepted")
	}
	m.Tables, m.ExcludeKeys = types.ListNull(types.StringType), types.ListNull(types.StringType)
	v := &importAPI{ImportID: "si_x", State: "check_failed"}
	v.Checks = append(v.Checks, struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
		Title  string `json:"title"`
		Remedy string `json:"remedy"`
	}{"fail", "", "Neon refused this server", "Allow 203.0.113.7"})
	if waitsForBastionKey(v) {
		t.Error("a refused network waits for a bastion key")
	}
	v.Checks[0].Reason = "ssh_auth"
	if waitsForBastionKey(v) {
		t.Error("waits for a bastion key without a key")
	}
	v.SSH = &struct {
		PublicKey string `json:"public_key"`
		HostKey   string `json:"host_key"`
	}{PublicKey: "ssh-ed25519 AAAA unrent-import"}
	if !waitsForBastionKey(v) {
		t.Error("does not wait for the bastion key")
	}
	v.Checks[0].Reason = ""
	if err := importProblem(v); !strings.Contains(err.Error(), "Neon refused this server: Allow 203.0.113.7") || !strings.Contains(err.Error(), "Nothing changed") {
		t.Error(err)
	}
}

// The whole lifecycle against the fake API: the password is sealed to the database's server (bound to host:port and
// user) and never sent or stored in clear; checks, copy and make_live run in order; destroy of a live import changes
// nothing.
func TestDatabaseImportLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ident, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	const agent = "agt_00000000000000000077"
	const secret = "s0urce-pa55word"
	id := "si_" + strings.Repeat("0a", 16)
	imp := func() map[string]any { o, _ := f.coll("imports")[id]; return o }
	f.handle("listSourceImports", func(f *fakeAPI, _ req) (int, any) {
		return 200, map[string]any{"imports": []any{}, "active": nil, "engine": "postgres", "importable": true,
			"server": map[string]any{"agent_id": agent, "name": "db-1", "connected": true, "recipient": ident.Recipient().String(), "recipient_attestation": attested(agent, ident.Recipient().String())}}
	})
	f.handle("startSourceImport", func(f *fakeAPI, r req) (int, any) {
		s, _ := r.Body["sealed_password"].(string)
		rd, err := age.Decrypt(armor.NewReader(strings.NewReader(s)), ident)
		if err != nil {
			return 400, map[string]any{"error": "sealed_password"}
		}
		plain, _ := io.ReadAll(rd)
		var env map[string]any
		_ = json.Unmarshal(plain, &env)
		f.coll("opened")["pw"] = env
		f.coll("imports")[id] = map[string]any{"import_id": id, "state": "checked", "provider": r.Body["provider"], "plan": r.Body["plan"], "source": r.Body["source"]}
		return 201, f.coll("imports")[id]
	})
	f.handle("getSourceImport", func(f *fakeAPI, r req) (int, any) {
		o := imp()
		if o == nil || r.P["import"] != id {
			return notFound()
		}
		return 200, o
	})
	f.handle("copySourceImport", func(f *fakeAPI, r req) (int, any) {
		o := imp()
		o["state"] = "copied"
		o["copy"] = map[string]any{"rows": 1234, "table_count": 3}
		o["ttl"] = r.Body["ttl_hours"]
		return 202, o
	})
	f.handle("makeSourceImportLive", func(f *fakeAPI, r req) (int, any) {
		o := imp()
		if r.Body["confirm"] != "shop" {
			return 400, map[string]any{"error": "confirm"}
		}
		o["state"] = "live"
		return 202, o
	})
	f.handle("cancelSourceImport", func(f *fakeAPI, _ req) (int, any) {
		f.coll("cancelled")["x"] = map[string]any{}
		return 200, imp()
	})
	bodies := orgRecordBodies(f)
	cfg := func(live bool) string {
		l := "false"
		if live {
			l = "true"
		}
		return f.providerConfig() + `
resource "unrent_database_import" "i" {
  environment     = "production"
  database        = "shop"
  source_provider = "neon"
  host            = "ep-cool-rain-123456.eu-central-1.aws.neon.tech"
  source_database = "app"
  user            = "unrent_reader"
  password_wo     = "` + secret + `"
  schemas         = ["public"]
  exclude         = ["public.audit_log"]
  make_live       = ` + l + `
}
`
	}
	nowhere := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if strings.Contains(b, secret) {
				t.Errorf("the password was sent: %s", b)
			}
		}
		for k, v := range s.RootModule().Resources["unrent_database_import.i"].Primary.Attributes {
			if strings.Contains(v, secret) {
				t.Errorf("state attribute %s holds the password", k)
			}
		}
		pw, _ := f.get("opened", "pw")
		if pw["value"] != secret || pw["kind"] != "source.import" || pw["host"] != "ep-cool-rain-123456.eu-central-1.aws.neon.tech:5432" || pw["user"] != "unrent_reader" || pw["env"] != "production" {
			t.Errorf("sealed %v", pw)
		}
		return nil
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("cancelled", "x"); ok {
				t.Error("destroying a live import cancelled it")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: cfg(false), Check: resource.ComposeTestCheckFunc(nowhere,
				resource.TestCheckResourceAttr("unrent_database_import.i", "id", id),
				resource.TestCheckResourceAttr("unrent_database_import.i", "state", "copied"),
				resource.TestCheckResourceAttr("unrent_database_import.i", "rows", "1234"),
				resource.TestCheckResourceAttr("unrent_database_import.i", "table_count", "3"))},
			{Config: cfg(true), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_database_import.i", "state", "live"),
				resource.TestCheckResourceAttr("unrent_database_import.i", "id", id))},
		},
	})
}

// Through an SSH bastion: the first apply stops with the server's key to add to the bastion (a warning, the import
// kept); the next apply checks again and goes on with the copy.
func TestDatabaseImportThroughABastion(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ident, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	const agent = "agt_00000000000000000078"
	const pub = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA unrent-import"
	id := "si_" + strings.Repeat("0d", 16)
	imp := func() map[string]any { o, _ := f.coll("imports")[id]; return o }
	keyAdded := false
	checked := func(o map[string]any) {
		if keyAdded {
			o["state"], o["checks"] = "checked", []any{map[string]any{"id": "network", "status": "pass", "title": "Reached through the bastion"}}
			o["ssh"] = map[string]any{"public_key": pub, "host_key": "SHA256:pinned"}
			return
		}
		o["state"] = "check_failed"
		o["checks"] = []any{map[string]any{"id": "network", "status": "fail", "reason": "ssh_auth", "title": "Add this server's key to the bastion", "remedy": pub}}
		o["ssh"] = map[string]any{"public_key": pub}
	}
	f.handle("listSourceImports", func(f *fakeAPI, _ req) (int, any) {
		return 200, map[string]any{"imports": []any{}, "active": nil, "engine": "mysql", "source_engine": "mysql", "importable": true,
			"server": map[string]any{"agent_id": agent, "name": "db-1", "connected": true, "recipient": ident.Recipient().String(), "recipient_attestation": attested(agent, ident.Recipient().String())}}
	})
	f.handle("startSourceImport", func(f *fakeAPI, r req) (int, any) {
		o := map[string]any{"import_id": id, "provider": r.Body["provider"], "plan": r.Body["plan"], "source": r.Body["source"], "mode": "sync"}
		checked(o)
		f.coll("imports")[id] = o
		return 201, o
	})
	f.handle("checkSourceImport", func(f *fakeAPI, _ req) (int, any) {
		o := imp()
		checked(o)
		return 202, o
	})
	f.handle("getSourceImport", func(f *fakeAPI, r req) (int, any) {
		if o := imp(); o != nil && r.P["import"] == id {
			return 200, o
		}
		return notFound()
	})
	f.handle("copySourceImport", func(f *fakeAPI, _ req) (int, any) {
		o := imp()
		o["state"], o["copy"] = "syncing", map[string]any{"rows": 99, "table_count": 2}
		return 202, o
	})
	f.handle("cancelSourceImport", func(f *fakeAPI, _ req) (int, any) { return 200, imp() })
	cfg := f.providerConfig() + `
resource "unrent_database_import" "i" {
  environment     = "production"
  database        = "shop"
  source_provider = "aws"
  host            = "app.abc.eu-central-1.rds.amazonaws.com"
  source_database = "shop"
  user            = "admin"
  password_wo     = "pw"
  schemas         = ["shop"]
  sync            = true
  network         = "ssh"
  ssh_host        = "bastion.example.com"
  ssh_user        = "ec2-user"
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg, ExpectNonEmptyPlan: true, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_database_import.i", "state", "check_failed"),
				resource.TestCheckResourceAttr("unrent_database_import.i", "ssh_public_key", pub),
				func(*terraform.State) error {
					src, _ := imp()["source"].(map[string]any)
					if src["network"] != "ssh" || fmt.Sprint(src["ssh"]) != "map[host:bastion.example.com port:22 user:ec2-user]" {
						t.Errorf("source %v", src)
					}
					keyAdded = true
					return nil
				})},
			{Config: cfg, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_database_import.i", "id", id),
				resource.TestCheckResourceAttr("unrent_database_import.i", "state", "syncing"),
				resource.TestCheckResourceAttr("unrent_database_import.i", "ssh_host_key", "SHA256:pinned"))},
		},
	})
}
