package provider

// P22 E: a server's settings and the ephemeral enrollment token through OpenTofu against the fake API: create, an
// empty plan, an update in place, import, drift from the console, destroy (which leaves the server as it is). The
// ceiling, isolation, Tailscale and key protection are held policy jobs the provider waits for; hardening is a check,
// then an apply of that plan by its digest; the Tailscale auth key is sealed to the server (the fake opens it with the
// server's identity) and is in no request body and no state in clear. An enrollment token is never in the state, and
// an ordinary argument refuses it.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const serverSettingsAgent = "agt_srvset0000000000001"

// serverSettingsFake is one server as the fake keeps it.
type serverSettingsFake struct {
	mode                 string
	iso                  map[string]any
	profile              map[string]any // nil: none
	tsKeys               []string       // auth keys the server opened, in order
	allowPorts           []any
	plan, lastApply      map[string]any
	failing              []string
	protection, binding  string
	checks, applies, ext int
	runs                 int
	tokens               []string
}

func serverSettingsFakeAPI(t *testing.T, f *fakeAPI, id *age.X25519Identity) *serverSettingsFake {
	orgFakeJobs(f)
	s := &serverSettingsFake{mode: "protect", iso: map[string]any{"privileged_builder": false, "app_cloud_metadata": false, "gpu": false}, protection: "software", failing: []string{}}
	view := func() map[string]any {
		var prof any
		if s.profile != nil {
			prof = s.profile
		}
		var last, plan any
		if s.lastApply != nil {
			last = s.lastApply
		}
		if s.plan != nil {
			plan = s.plan
		}
		var binding any
		if s.binding != "" {
			binding = s.binding
		}
		return map[string]any{
			"agent_id": serverSettingsAgent, "name": "byo-1", "connected": true, "mode": s.mode, "recipient": id.Recipient().String(), "recipient_attestation": attested(serverSettingsAgent, id.Recipient().String()),
			"isolation":      map[string]any{"supported": true, "privileged_builder": s.iso["privileged_builder"], "app_cloud_metadata": s.iso["app_cloud_metadata"], "gpu": s.iso["gpu"], "gpu_supported": true},
			"exposure":       map[string]any{"capable": true, "profile": prof, "source": "chosen", "tailscale": nil},
			"hardening":      map[string]any{"manageable": s.mode == "manage", "allow_ports": s.allowPorts, "last_apply": last, "plan": plan, "running": nil, "failing": s.failing},
			"key_protection": map[string]any{"protection": s.protection, "binding": binding, "tpm_available": true, "secure_boot": true, "pending": nil},
		}
	}
	agentOnly := func(r req) bool { return r.P["agent"] == serverSettingsAgent }
	f.handle("getServerSettings", func(f *fakeAPI, r req) (int, any) {
		if !agentOnly(r) {
			return notFound()
		}
		return 200, view()
	})
	f.handle("raiseServerSettingsCeiling", func(f *fakeAPI, r req) (int, any) {
		mode, _ := r.Body["mode"].(string)
		return orgStartJob(f, "policy.ceiling.raise", "server", true, func() { s.mode = mode })
	})
	f.handle("setServerSettingsIsolation", func(f *fakeAPI, r req) (int, any) {
		if _, ok := r.Body["privileged_builder"].(bool); !ok {
			return 400, map[string]any{"error": "privileged_builder and app_cloud_metadata are both required"}
		}
		b := r.Body
		return orgStartJob(f, "policy.isolation.set", "server", true, func() {
			s.iso["privileged_builder"], s.iso["app_cloud_metadata"] = b["privileged_builder"], b["app_cloud_metadata"]
			if g, ok := b["gpu"]; ok {
				s.iso["gpu"] = g
			}
		})
	})
	f.handle("setServerSettingsKeyProtection", func(f *fakeAPI, r req) (int, any) {
		bb, _ := r.Body["boot_binding"].(string)
		return orgStartJob(f, "policy.keys.protect", "server", true, func() { s.protection, s.binding = "tpm", bb })
	})
	f.handle("setServerSettingsTailscale", func(f *fakeAPI, r req) (int, any) {
		enabled, _ := r.Body["enabled"].(bool)
		key := ""
		if enabled {
			key = aiBackupOpen(t, r.Body["auth_key"], id)
		}
		web := "public"
		if s.profile != nil {
			web = s.profile["web"].(string)
		}
		return orgStartJob(f, "policy.ssh.tailscale.set", "ssh", true, func() {
			ssh := "off"
			if enabled {
				ssh = "tailscale"
				s.tsKeys = append(s.tsKeys, key)
			}
			s.profile = map[string]any{"web": web, "ssh": ssh, "ssh_from": []any{}}
		})
	})
	f.handle("setServerSettingsExposure", func(f *fakeAPI, r req) (int, any) {
		ssh, _ := r.Body["ssh"].(string)
		if ssh == "tailscale" && (s.profile == nil || s.profile["ssh"] != "tailscale") {
			return 409, map[string]any{"error": "tailscale_join_first"}
		}
		from := []any{}
		if v, ok := r.Body["ssh_from"].([]any); ok {
			from = v
		}
		s.profile = map[string]any{"web": r.Body["web"], "ssh": ssh, "ssh_from": from}
		s.ext++
		return 200, view()
	})
	run := func(mode string, job string, digest any) map[string]any {
		s.runs++
		return map[string]any{"id": fmt.Sprintf("hrd_%020d", s.runs), "mode": mode, "state": "queued", "job_id": job, "plan_digest": digest, "allow_ports": s.allowPorts, "error": nil, "created_at": 1, "finished_at": nil}
	}
	f.handle("checkServerSettingsHardening", func(f *fakeAPI, r req) (int, any) {
		if s.mode != "manage" {
			return 409, map[string]any{"error": "hardening needs a server in manage mode"}
		}
		s.checks++
		s.allowPorts, _ = r.Body["allow_ports"].([]any)
		job := f.id("job")
		rn := run("check", job, nil)
		f.coll("orgJobs")[job] = map[string]any{"kind": "host.converge", "polls": 0, "hold": false, "effect": func() {
			rn["state"], rn["plan_digest"] = "succeeded", "sha256:"+strings.Repeat(fmt.Sprint(s.checks%10), 64)
			s.plan = rn
		}}
		return 201, map[string]any{"run": rn}
	})
	f.handle("applyServerSettingsHardening", func(f *fakeAPI, r req) (int, any) {
		if s.plan == nil || r.Body["plan_digest"] != s.plan["plan_digest"] {
			return 409, map[string]any{"error": "this plan is not the latest reviewed plan for the server; review the plan again"}
		}
		s.applies++
		job := f.id("job")
		rn := run("apply", job, s.plan["plan_digest"])
		f.coll("orgJobs")[job] = map[string]any{"kind": "host.converge", "polls": 0, "hold": false, "effect": func() {
			rn["state"] = "succeeded"
			s.lastApply, s.failing = rn, []string{}
		}}
		return 201, map[string]any{"run": rn}
	})
	f.handle("createServerSettingsEnrollmentToken", func(f *fakeAPI, r req) (int, any) {
		tok := fmt.Sprintf("unr_enr_fake%018d", len(s.tokens)+1)
		s.tokens = append(s.tokens, tok)
		var bound any
		if ip, ok := r.Body["ip"].(string); ok {
			bound = ip
		}
		return 201, map[string]any{"token": tok, "install_command": "curl -fsSL https://get.unrent.dev/install.sh | sudo sh -s -- --token " + tok, "expires_at": "2026-11-21T00:15:00Z",
			"bound_ip": bound, "single_use": true, "confirm": "after the agent connects, an admin confirms the server with their passkey at https://app.unrent.dev/" + fakeOrg + "/servers/joins/<agent_id>"}
	})
	return s
}

func TestServerSettingsLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ident, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	s := serverSettingsFakeAPI(t, f, ident)
	bodies := orgRecordBodies(f)
	const key1, key2 = "tskey-auth-serverSettingsOne-0000", "tskey-auth-serverSettingsTwo-0000"
	cfg := func(mode, body string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_server_settings" "byo" {
  server_id = %q
  mode      = %q
%s
}
`, serverSettingsAgent, mode, body)
	}
	tailscale := func(key, version string) string {
		return fmt.Sprintf(`
  isolation = {
    privileged_builder = false
    app_cloud_metadata = false
    gpu                = true
  }
  exposure = {
    web = "closed"
    ssh = "tailscale"
  }
  tailscale_auth_key_wo      = %q
  tailscale_auth_key_version = %q
  hardening = {
    allow_ports = [8443]
  }
  key_protection = {
    boot_binding = "none"
  }`, key, version)
	}
	from := `
  isolation = {
    privileged_builder = false
    app_cloud_metadata = false
    gpu                = false
  }
  exposure = {
    web      = "public"
    ssh      = "from"
    ssh_from = ["198.51.100.7/32", "2001:db8::/48"]
  }
  tailscale_auth_key_version = "2"
  hardening = {
    allow_ports = [8443, 9000]
  }
  key_protection = {
    boot_binding = "pcr7"
  }`
	secretsNowhere := func(st *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			for _, p := range []string{key1, key2} {
				if strings.Contains(b, p) {
					t.Errorf("an auth key was sent in clear: %.80s", b)
				}
			}
		}
		for name, res := range st.RootModule().Resources {
			for k, v := range res.Primary.Attributes {
				if strings.Contains(v, key1) || strings.Contains(v, key2) || strings.Contains(v, "AGE ENCRYPTED") {
					t.Errorf("state attribute %s.%s holds a secret", name, k)
				}
			}
		}
		return nil
	}
	locked := func(fn func()) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			fn()
			return nil
		}
	}
	waited := func(ops ...string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			calls := strings.Join(orgCalls(f), " ")
			for _, op := range ops {
				if !strings.Contains(calls, op+" getJob getJob") {
					t.Errorf("the provider did not wait for %s's held job: %s", op, calls)
				}
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy: func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			// Destroying the resource leaves the server's settings as they are.
			if s.mode != "manage" || s.protection != "tpm" || s.profile["ssh"] != "from" {
				t.Errorf("destroy changed the server: mode %s, keys %s, profile %v", s.mode, s.protection, s.profile)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg("manage", tailscale(key1, "1")),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("unrent_server_settings.byo", tfjsonpath.New("tailscale_auth_key_wo"), knownvalue.Null()),
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_server_settings.byo", "id", serverSettingsAgent),
					resource.TestCheckResourceAttr("unrent_server_settings.byo", "mode", "manage"),
					resource.TestCheckResourceAttr("unrent_server_settings.byo", "isolation.gpu", "true"),
					resource.TestCheckResourceAttr("unrent_server_settings.byo", "exposure.ssh", "tailscale"),
					waited("raiseServerSettingsCeiling", "setServerSettingsIsolation", "setServerSettingsKeyProtection", "setServerSettingsTailscale"),
					secretsNowhere,
					locked(func() {
						if !slices.Equal(s.tsKeys, []string{key1}) {
							t.Errorf("the server opened %v, want the configured auth key once", s.tsKeys)
						}
						if s.profile["web"] != "closed" || s.profile["ssh"] != "tailscale" {
							t.Errorf("profile %v", s.profile)
						}
						if s.checks != 1 || s.applies != 1 || s.lastApply == nil || fmt.Sprint(s.lastApply["allow_ports"]) != "[8443]" {
							t.Errorf("hardening: %d checks, %d applies, last %v", s.checks, s.applies, s.lastApply)
						}
						if s.iso["gpu"] != true || s.protection != "tpm" || s.binding != "none" {
							t.Errorf("isolation %v, keys %s/%s", s.iso, s.protection, s.binding)
						}
					}),
					func(*terraform.State) error {
						// The ceiling went up before hardening ran (it needs manage mode).
						calls := orgCalls(f)
						if slices.Index(calls, "raiseServerSettingsCeiling") > slices.Index(calls, "checkServerSettingsHardening") {
							t.Errorf("order: %v", calls)
						}
						return nil
					},
				),
			},
			// The same configuration plans nothing and issues nothing.
			{
				Config:           cfg("manage", tailscale(key1, "1")),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			// In place: leave the tailnet for SSH from two networks, more ports, the GPU off, keys sealed to Secure Boot.
			{
				Config:           cfg("manage", from),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_server_settings.byo", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_server_settings.byo", "exposure.ssh", "from"),
					resource.TestCheckResourceAttr("unrent_server_settings.byo", "hardening.allow_ports.#", "2"),
					secretsNowhere,
					locked(func() {
						if s.profile["ssh"] != "from" || s.profile["web"] != "public" || len(s.profile["ssh_from"].([]any)) != 2 {
							t.Errorf("profile %v", s.profile)
						}
						if s.checks != 2 || s.applies != 2 || fmt.Sprint(s.lastApply["allow_ports"]) != "[8443 9000]" {
							t.Errorf("hardening: %d checks, %d applies, last %v", s.checks, s.applies, s.lastApply)
						}
						if s.iso["gpu"] != false || s.binding != "pcr7" || len(s.tsKeys) != 1 {
							t.Errorf("isolation %v, binding %s, keys %d", s.iso, s.binding, len(s.tsKeys))
						}
					}),
				),
			},
			{
				ResourceName: "unrent_server_settings.byo", ImportState: true, ImportStateVerify: true, ImportStateId: serverSettingsAgent, Config: cfg("manage", from),
				ImportStateVerifyIdentifierAttribute: "server_id",
				ImportStateVerifyIgnore:              []string{"tailscale_auth_key_version"},
			},
			// The ceiling cannot go down from here.
			{Config: cfg("protect", from), PlanOnly: true, ExpectError: regexp.MustCompile(`(?s)ceiling cannot be lowered.*sudo unrent policy lower protect`)},
			// A key without ssh = "tailscale" is refused at plan time.
			{Config: cfg("manage", from+"\n  tailscale_auth_key_wo = \"x\""), PlanOnly: true, ExpectError: regexp.MustCompile(`auth key is for ssh = "tailscale"`)},
			// From the console: a privileged builder turned on, and the host's SSH check failing after the last apply.
			// The plan puts isolation back (a held job) and applies hardening again.
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					s.iso["privileged_builder"] = true
					s.failing = []string{"ssh"}
				},
				Config:           cfg("manage", from),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_server_settings.byo", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeTestCheckFunc(
					locked(func() {
						if s.iso["privileged_builder"] != false || s.applies != 3 || len(s.failing) != 0 {
							t.Errorf("drift not undone: isolation %v, %d applies, failing %v", s.iso, s.applies, s.failing)
						}
					}),
				),
			},
		},
	})
}

func TestEnrollmentTokenEphemeral(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	ident, _ := age.GenerateX25519Identity()
	s := serverSettingsFakeAPI(t, f, ident)
	out := filepath.Join(t.TempDir(), "install.sh")
	cfg := f.providerConfig() + fmt.Sprintf(`
ephemeral "unrent_enrollment_token" "byo" {
  ip = "203.0.113.7"
}

resource "terraform_data" "enroll" {
  input = "203.0.113.7"
  provisioner "local-exec" {
    command = "printf '%%s' \"$UD\" > %s"
    environment = {
      UD = ephemeral.unrent_enrollment_token.byo.user_data
    }
  }
}
`, out)
	tokensIn := func(what, s2 string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, tok := range s.tokens {
			if strings.Contains(s2, tok) {
				t.Errorf("the %s holds an enrollment token", what)
			}
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			// An ordinary argument is stored in the state: both engines refuse an ephemeral value there.
			{
				Config: f.providerConfig() + `
ephemeral "unrent_enrollment_token" "byo" {}

resource "terraform_data" "leak" {
  input = ephemeral.unrent_enrollment_token.byo.install_command
}
`,
				ExpectError: regexp.MustCompile(`(?i)ephemeral`),
			},
			{
				Config: cfg,
				Check: func(st *terraform.State) error {
					for name, res := range st.RootModule().Resources {
						for k, v := range res.Primary.Attributes {
							tokensIn(name+"."+k, v)
						}
					}
					b, err := os.ReadFile(out)
					if err != nil {
						return err
					}
					got := string(b)
					if !regexp.MustCompile(`(?s)^#!/bin/sh\n.*\ncurl -fsSL https://get\.unrent\.dev/install\.sh \| sudo sh -s -- --token unr_enr_fake\d{18}\n$`).MatchString(got) {
						t.Errorf("user_data: %q", got)
					}
					f.mu.Lock()
					defer f.mu.Unlock()
					if len(s.tokens) < 2 || !strings.Contains(got, s.tokens[len(s.tokens)-1]) {
						t.Errorf("tokens %v: one per open (plan and apply), the provisioner got the apply's", s.tokens)
					}
					return nil
				},
			},
		},
	})
}
