package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var recipientArgRe = regexp.MustCompile(`^age1[02-9ac-hj-np-z]{58}$`)

// connFakeAPI: requestDatabaseConnection (the reveal: held for a passkey, 202, approved after one poll) and
// getDatabaseConnection (handed out once). The fake agent seals a new password to the recipient of each request, so
// every password the provider could have seen is in conn_passwords. Only production/shop has external access; any
// other environment is a 404, as the API answers a CI token of another environment.
func connFakeAPI(f *fakeAPI, rejected bool) {
	svcFakeJobs(f)
	orgFakeChannels(f)
	f.handle("requestDatabaseConnection", func(f *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["db"] != "shop" {
			return notFound()
		}
		rcpt, _ := r.Body["recipient"].(string)
		if !recipientArgRe.MatchString(rcpt) || len(r.Body) != 1 {
			return 400, map[string]any{"error": "recipient only"}
		}
		n := len(f.coll("conn_requests")) + 1
		password := fmt.Sprintf("pw-%d-%s", n, strings.Repeat("x", 12))
		reveal := map[string]any{"recipient": rcpt, "state": "pending"}
		job := svcJob(f, "db.external.reveal", 1, func(f *fakeAPI) {
			sealed, err := client.Seal(rcpt, fmt.Sprintf(`{"password":%q}`, password))
			if err != nil {
				f.t.Errorf("seal: %v", err)
			}
			reveal["state"], reveal["sealed"] = "ready", sealed
			f.coll("conn_passwords")[password] = map[string]any{}
		})
		f.coll("conn_requests")[job] = reveal
		return 202, svcApproval(job, "db.external.reveal", "production/shop")
	})
	if rejected {
		f.handle("getJob", func(f *fakeAPI, r req) (int, any) {
			return 200, map[string]any{"job_id": r.P["job"], "kind": "db.external.reveal", "state": "rejected", "finished": true}
		})
	}
	f.handle("getDatabaseConnection", func(f *fakeAPI, r req) (int, any) {
		rv, ok := f.coll("conn_requests")[r.P["job"]]
		if !ok || r.P["env"] != "production" || r.P["db"] != "shop" {
			return notFound()
		}
		base := map[string]any{"env": "production", "database": "shop", "engine": "postgres", "job_id": r.P["job"], "state": rv["state"]}
		if rv["state"] == "pending" {
			base["sealed"] = nil
			return 200, base
		}
		if rv["state"] == "opened" {
			return 410, map[string]any{"error": "already_read"}
		}
		rv["state"] = "opened"
		for k, v := range map[string]any{
			"scheme": "postgresql", "hosts": []any{"198.51.100.20", "2001:db8::20"}, "port": 15432, "user": "shop_ext", "database_name": "shop", "access": "read_only",
			"tls":    map[string]any{"fingerprint_sha256": "AB:CD", "not_after": 2_000_000_000_000, "certificate": "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"},
			"sealed": rv["sealed"], "error": nil,
		} {
			base[k] = v
		}
		return 200, base
	})
}

// The password goes into a write-only attribute (a Slack URL, as a stand-in for another provider's configuration).
func connConfig(f *fakeAPI, env string) string {
	return f.providerConfig() + fmt.Sprintf(`ephemeral "unrent_database_connection" "shop" {
  environment = %q
  name        = "shop"
}

resource "unrent_notification_channel" "ops" {
  type             = "slack"
  name             = "#ops"
  settings_wo      = { url = "https://hooks.slack.com/services/${ephemeral.unrent_database_connection.shop.password}/${ephemeral.unrent_database_connection.shop.user}@${ephemeral.unrent_database_connection.shop.host}:${ephemeral.unrent_database_connection.shop.port}" }
  settings_version = "1"
}
`, env)
}

// noSecretIn fails when a password the fake handed out, or any ciphertext, is in a plan or a state (as JSON).
type noSecretIn struct {
	f    *fakeAPI
	what string
}

func (c noSecretIn) check(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s := string(b)
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	for pw := range c.f.coll("conn_passwords") {
		if strings.Contains(s, pw) {
			return fmt.Errorf("the %s holds the database password %q", c.what, pw)
		}
	}
	if strings.Contains(s, "AGE ENCRYPTED") || strings.Contains(s, "AGE-SECRET-KEY") {
		return fmt.Errorf("the %s holds age material", c.what)
	}
	return nil
}

func (c noSecretIn) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	resp.Error = c.check(req.Plan)
}

func (c noSecretIn) CheckState(_ context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	resp.Error = c.check(req.State)
}

func TestDatabaseConnectionEphemeral(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	connFakeAPI(f, false)
	never := noSecretIn{f: f, what: "plan"}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_10_0)},
		Steps: []resource.TestStep{
			{
				Config: connConfig(f, "production"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{never},
					PostApplyPostRefresh: []plancheck.PlanCheck{never},
				},
				ConfigStateChecks: []statecheck.StateCheck{noSecretIn{f: f, what: "state"}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("unrent_notification_channel.ops", "id"),
					resource.TestCheckNoResourceAttr("unrent_notification_channel.ops", "settings_wo.url"),
					func(s *terraform.State) error {
						if err := (noSecretIn{f: f, what: "state"}).check(s); err != nil {
							return err
						}
						f.mu.Lock()
						defer f.mu.Unlock()
						// The value reached the other resource's write-only attribute, opened with this run's key.
						var got []string
						for _, st := range f.coll("orgChannelSettings") {
							got = append(got, st["url"].(string))
						}
						if len(got) != 1 || !regexp.MustCompile(`^https://hooks\.slack\.com/services/pw-\d+-x{12}/shop_ext@198\.51\.100\.20:15432$`).MatchString(got[0]) {
							t.Errorf("channel settings: %v", got)
						}
						if _, ok := f.coll("conn_passwords")[strings.Split(strings.TrimPrefix(got[0], "https://hooks.slack.com/services/"), "/")[0]]; !ok {
							t.Errorf("the password used is not one the server sealed: %v", got)
						}
						// One reveal per open (plan, apply), each with a new one-time key, each approved and waited for.
						seen := map[string]bool{}
						for job, rv := range f.coll("conn_requests") {
							if seen[rv["recipient"].(string)] {
								t.Errorf("a recipient was used twice")
							}
							seen[rv["recipient"].(string)] = true
							if rv["state"] != "opened" {
								t.Errorf("reveal %s not read: %v", job, rv["state"])
							}
							if f.coll("svc_jobs")[job]["polls"].(int) < 2 {
								t.Errorf("the approval of %s was not waited for", job)
							}
						}
						if len(seen) < 2 {
							t.Errorf("reveals: %d, want one per open (plan and apply)", len(seen))
						}
						return nil
					},
				),
			},
			// Nothing changes: the next plan opens it again (a new approval) and plans nothing.
			{
				Config:            connConfig(f, "production"),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan(), never}},
				ConfigStateChecks: []statecheck.StateCheck{noSecretIn{f: f, what: "state"}},
			},
			// Another environment (a CI token of another one, another organisation's database): refused.
			{Config: connConfig(f, "staging"), ExpectError: regexp.MustCompile(`(?s)Connection of database staging/shop.*404`)},
		},
	})
	// The check itself finds a password where there is one.
	for pw := range f.coll("conn_passwords") {
		if (noSecretIn{f: f, what: "test"}).check(map[string]any{"values": map[string]any{"x": "a" + pw}}) == nil {
			t.Error("noSecretIn missed a password")
		}
	}
	if f.count("conn_passwords") < 3 {
		t.Errorf("passwords handed out: %d", f.count("conn_passwords"))
	}
}

func TestDatabaseConnectionEphemeralRejected(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	connFakeAPI(f, true)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_10_0)},
		Steps: []resource.TestStep{
			{Config: connConfig(f, "production"), ExpectError: regexp.MustCompile(`(?s)Approval required: Connection of database production/shop.*rejected.*console\.unrent\.test/approve/`)},
		},
	})
	if n := f.count("conn_passwords"); n != 0 {
		t.Errorf("a rejected reveal sealed %d passwords", n)
	}
}

func TestConnectionURL(t *testing.T) {
	s := func(v string) *string { return &v }
	ca := "/tmp/unrent-db-ca-test/ca.pem"
	for _, c := range []struct {
		conn connectionAPI
		want string
	}{
		{connectionAPI{Scheme: s("postgresql"), Hosts: []string{"198.51.100.20"}, Port: 15432, User: "shop_ext", DatabaseName: s("shop")}, "postgresql://shop_ext:p%40ss%2Fw@198.51.100.20:15432/shop?sslmode=verify-full&sslrootcert=%2Ftmp%2Funrent-db-ca-test%2Fca.pem"},
		{connectionAPI{Scheme: s("mysql"), Hosts: []string{"2001:db8::1"}, Port: 13306, User: "shop_ext", DatabaseName: s("shop")}, "mysql://shop_ext:p%40ss%2Fw@[2001:db8::1]:13306/shop?ssl-ca=%2Ftmp%2Funrent-db-ca-test%2Fca.pem&ssl-mode=VERIFY_IDENTITY"},
		{connectionAPI{Scheme: s("rediss"), Hosts: []string{"198.51.100.20"}, Port: 16379, User: "cache_ext"}, "rediss://cache_ext:p%40ss%2Fw@198.51.100.20:16379?ssl_ca_certs=%2Ftmp%2Funrent-db-ca-test%2Fca.pem&ssl_check_hostname=true"},
		{connectionAPI{Scheme: s("rediss"), Port: 16379, User: "cache_ext"}, ""},
	} {
		if got := connectionURL(&c.conn, "p@ss/w", ca); got != c.want {
			t.Errorf("connectionURL = %q, want %q", got, c.want)
		}
	}
}

func TestEphemeralDatabaseCARemoved(t *testing.T) {
	path, err := writeEphemeralDatabaseCA("test certificate\n")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("CA file mode: %v, %v", info, err)
	}
	if err := removeEphemeralDatabaseCA(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("CA still exists: %v", err)
	}
	if err := removeEphemeralDatabaseCA(filepath.Join(t.TempDir(), "victim")); err == nil {
		t.Fatal("accepted an unexpected cleanup path")
	}
}

func TestDecodeDatabaseCAPath(t *testing.T) {
	want := filepath.Join(os.TempDir(), "unrent-db-ca-test", "ca.pem")
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := decodeDatabaseCAPath(b); err != nil || got != want {
		t.Fatalf("decodeDatabaseCAPath() = %q, %v; want %q", got, err, want)
	}
	for _, bad := range [][]byte{
		nil,
		[]byte(""),
		[]byte("not-json"),
		[]byte(`null`),
		[]byte(`""`),
		[]byte(`[]`),
		[]byte(`{"path":"/tmp/unrent-db-ca-test/ca.pem"}`),
	} {
		if got, err := decodeDatabaseCAPath(bad); err == nil {
			t.Errorf("decodeDatabaseCAPath(%q) = %q, nil; want refusal", bad, got)
		}
	}
}
