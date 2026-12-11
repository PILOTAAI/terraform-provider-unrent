package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// P22 F (docs/terraform-v2.md §6, phase F "done when"): `unrent export` on an organisation someone clicked in the
// console, then `tofu plan`, shows only imports, and after `tofu apply` the plan is empty. The real CLI (built from
// ../agent) and the real provider (built here, installed through dev_overrides) run against the fake API, through the
// engine of TF_ACC_TERRAFORM_PATH (OpenTofu in CI; Terraform works the same).
func TestExportRoundTrip(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("unrent CLI contains Linux-only agent packages; this end-to-end export test runs in Linux agent-ci")
	}
	acceptanceBinary(t)
	engine := os.Getenv("TF_ACC_TERRAFORM_PATH")
	agentDir, _ := filepath.Abs("../../../agent")
	if _, err := os.Stat(filepath.Join(agentDir, "cmd", "unrent")); err != nil {
		t.Skip("the agent module (the unrent CLI) is not next to the provider")
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "bin")
	exportGo(t, "..", "build", "-o", filepath.Join(bin, "terraform-provider-unrent"), "..")
	exportGo(t, agentDir, "build", "-o", filepath.Join(tmp, "unrent"), "./cmd/unrent")
	rc := filepath.Join(tmp, "dev.tfrc")
	if err := os.WriteFile(rc, []byte(fmt.Sprintf("provider_installation {\n  dev_overrides {\n    \"registry.opentofu.org/pilotaai/unrent\" = %q\n    \"registry.terraform.io/pilotaai/unrent\" = %q\n  }\n  direct {}\n}\n", bin, bin)), 0o644); err != nil {
		t.Fatal(err)
	}

	f := newFakeAPI(t)
	exportFakeOrg(f)
	svcFakeCrons(f)
	exportFakeEgress(f)
	exportFakeRules(f)
	f.set("svc_crons", "production/web/nightly", map[string]any{"name": "nightly", "schedule": "0 3 * * *", "argv": []any{"node", "jobs/nightly.js"}, "timeout_s": 600, "state": "active", "env": "production", "service": "web"})
	f.mu.Lock()
	f.coll("svc_databases")["production/shop"]["links"] = []any{"web"}
	f.mu.Unlock()

	env := append(os.Environ(), "UNRENT_TOKEN=unrent_test_token", "UNRENT_API="+f.srv.URL, "TF_CLI_CONFIG_FILE="+rc, "XDG_CONFIG_HOME="+tmp, "TF_IN_AUTOMATION=1", "NO_COLOR=1")
	run := func(dir string, name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir, cmd.Env = dir, env
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return out.String(), err
	}
	out := filepath.Join(tmp, "adopt")
	got, err := run(tmp, filepath.Join(tmp, "unrent"), "export", "--dir", out, "--engine", engine, "--no-init", "--allow-insecure-http", "--json")
	if err != nil {
		g, _ := os.ReadFile(filepath.Join(out, "generated.tf"))
		t.Fatalf("unrent export: %v\n%s\n--- generated.tf\n%s", err, got, g)
	}
	var res struct {
		Imports []exportImport `json:"imports"`
		Engine  string         `json:"engine"`
	}
	if err := json.Unmarshal([]byte(got[strings.LastIndex(strings.TrimSpace(got), "\n")+1:]), &res); err != nil {
		t.Fatalf("export --json: %v\n%s", err, got)
	}
	var addrs []string
	for _, i := range res.Imports {
		addrs = append(addrs, i.Type+"."+i.Label+"="+i.ID)
	}
	want := "unrent_cron.production_web_nightly=production/web/nightly unrent_database.production_shop=production/shop unrent_database_link.production_shop_web=production/shop/web " +
		"unrent_domain.app_example_com=app.example.com unrent_domain.staging_example_com=staging.example.com unrent_environment.production=production unrent_environment.staging=staging " +
		"unrent_project.shop=" + exportProject + " unrent_service.production_web=production/web unrent_service.production_worker=production/worker unrent_service.staging_web=staging/web " +
		"unrent_service_egress.production_web_" + egressAgent + "=production/web/" + egressAgent + " unrent_service_egress.production_web_" + svcAgent + "=production/web/" + svcAgent + " " +
		"unrent_service_rules.production=production"
	if strings.Join(addrs, " ") != want {
		t.Fatalf("exported\n %s\nwant\n %s", strings.Join(addrs, " "), want)
	}
	generated, err := os.ReadFile(filepath.Join(out, "generated.tf"))
	if err != nil {
		t.Fatalf("no generated.tf (engine %q): %v\n%s", res.Engine, err, got)
	}

	// docs/egress-addresses.md §7: the setting in force on each server, never a computed attribute; the change waiting
	// for approval is a comment above its import, not configuration.
	for _, w := range []string{
		"resource \"unrent_service_egress\" \"production_web_" + svcAgent + "\" {\n  environment   = \"production\"\n  ipv4          = \"93.184.216.34\"\n  ipv6          = null\n  on_missing    = \"block\"\n  override_file = null\n  server_id     = \"" + svcAgent + "\"\n  service       = \"web\"\n}",
		"resource \"unrent_service_egress\" \"production_web_" + egressAgent + "\" {\n  environment   = \"production\"\n  ipv4          = null\n  ipv6          = \"2a01:4f8:c0c:1::2\"\n  on_missing    = \"default\"\n  override_file = null\n  server_id     = \"" + egressAgent + "\"\n  service       = \"web\"\n}",
	} {
		if !strings.Contains(string(generated), w) {
			t.Errorf("generated.tf lacks\n%s\n--- generated.tf\n%s", w, generated)
		}
	}
	if regexp.MustCompile(`generation|pending_job_id|approve_url|93\.184\.216\.35|` + exportEgressFirst + `|` + exportEgressOld).Match(generated) {
		t.Errorf("generated.tf exports a computed attribute, the waiting change or a server without a setting it can manage:\n%s", generated)
	}
	// docs/service-rules.md §9: the environment's rules as rule blocks, never a computed attribute (checked above).
	for _, w := range []string{"resource \"unrent_service_rules\" \"production\" {", "\"9000-9010\"", "postgres_main"} {
		if !strings.Contains(string(generated), w) {
			t.Errorf("generated.tf lacks %s:\n%s", w, generated)
		}
	}
	if imports, _ := os.ReadFile(filepath.Join(out, "imports.tf")); !strings.Contains(string(imports), "# A change of this outbound address is waiting for approval (job job_export0000000000000001)") {
		t.Errorf("imports.tf does not note the waiting change:\n%s", imports)
	}

	plan, err := run(out, engine, "plan", "-input=false", "-no-color")
	if err != nil || !regexp.MustCompile(`Plan: 14 to import, 0 to add, 0 to change, 0 to destroy`).MatchString(plan) {
		t.Fatalf("plan after export should only import: %v\n%s\n--- generated.tf\n%s", err, plan, generated)
	}
	if applied, err := run(out, engine, "apply", "-input=false", "-no-color", "-auto-approve"); err != nil {
		t.Fatalf("apply: %v\n%s", err, applied)
	}
	if plan, err := run(out, engine, "plan", "-input=false", "-no-color", "-detailed-exitcode"); err != nil {
		t.Fatalf("plan after the imports is not empty: %v\n%s", err, plan)
	}
	// Reading only: export and the imports made no change in the organisation.
	for _, c := range f.calls {
		if !regexp.MustCompile(`^(get|list)[A-Z]`).MatchString(c) {
			t.Errorf("export or import called %s", c)
		}
	}
}

type exportImport struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	ID    string `json:"id"`
}

func exportGo(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %v in %s: %v\n%s", args, dir, err, out)
	}
}
