package provider

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// bldFake: a repository service's pipeline (getServiceBuild, set/removeServiceBuildSecret) and
// the organisation's servers with their public keys (listStorageTargets). A build secret arrives sealed to each
// server; the fake opens every copy with that server's identity (bld_plain) and counts each send (bld_sent).
type bldFake struct {
	f   *fakeAPI
	ids map[string]*age.X25519Identity
}

func newBldFake(t *testing.T, servers ...string) *bldFake {
	f := newFakeAPI(t)
	b := &bldFake{f: f, ids: map[string]*age.X25519Identity{}}
	for _, s := range servers {
		b.addServer(s)
	}
	f.set("bld_services", "production/web", map[string]any{"watch": []any{}})
	f.handle("listStorageTargets", func(f *fakeAPI, r req) (int, any) {
		names := make([]string, 0, len(b.ids))
		for n := range b.ids {
			names = append(names, n)
		}
		sort.Strings(names)
		ss := []map[string]any{}
		for _, n := range names {
			ss = append(ss, map[string]any{"agent_id": n, "name": n, "recipient": b.ids[n].Recipient().String(), "recipient_attestation": attested(n, b.ids[n].Recipient().String())})
		}
		return 200, map[string]any{"servers": ss, "targets": []any{}}
	})
	view := func(f *fakeAPI, key string) (int, any) {
		s, ok := f.coll("bld_services")[key]
		if !ok {
			return notFound()
		}
		secrets := []map[string]any{}
		var names []string
		for k := range f.coll("bld_secrets") {
			if strings.HasPrefix(k, key+"/") {
				names = append(names, strings.TrimPrefix(k, key+"/"))
			}
		}
		sort.Strings(names)
		for _, n := range names {
			secrets = append(secrets, map[string]any{"name": n, "servers": f.coll("bld_secrets")[key+"/"+n]["servers"], "updated_by": "usr_x", "updated_at": 1})
		}
		return 200, map[string]any{"watch_paths": s["watch"], "build_secrets": secrets, "builds_on": "agt_build000000000000a", "builds_on_error": nil, "queued": nil}
	}
	f.handle("getServiceBuild", func(f *fakeAPI, r req) (int, any) { return view(f, r.P["env"]+"/"+r.P["name"]) })
	f.handle("setServiceBuildSecret", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		if _, ok := f.coll("bld_services")[key]; !ok {
			return notFound()
		}
		sealed, _ := r.Body["sealed"].(map[string]any)
		if _, clear := r.Body["value"]; clear || len(sealed) == 0 {
			return 400, map[string]any{"error": "send the value sealed"}
		}
		var servers []string
		plain := ""
		for agent, ct := range sealed {
			id, ok := b.ids[agent]
			s, _ := ct.(string)
			if !ok || !strings.HasPrefix(s, armor.Header) {
				return 400, map[string]any{"error": "sealed: " + agent}
			}
			rd, err := age.Decrypt(armor.NewReader(strings.NewReader(s)), id)
			if err != nil {
				return 400, map[string]any{"error": "unsealable", "detail": err.Error()}
			}
			v, _ := io.ReadAll(rd)
			if plain != "" && plain != string(v) {
				return 400, map[string]any{"error": "copies differ"}
			}
			plain = string(v)
			servers = append(servers, agent)
		}
		sort.Strings(servers)
		f.coll("bld_secrets")[key+"/"+r.P["secret"]] = map[string]any{"servers": servers}
		f.coll("bld_plain")[key+"/"+r.P["secret"]] = map[string]any{"value": plain}
		sent := f.coll("bld_sent")
		if sent[r.P["secret"]] == nil {
			sent[r.P["secret"]] = map[string]any{"n": 0}
		}
		sent[r.P["secret"]]["n"] = sent[r.P["secret"]]["n"].(int) + 1
		return view(f, key)
	})
	f.handle("removeServiceBuildSecret", func(f *fakeAPI, r req) (int, any) {
		key := r.P["env"] + "/" + r.P["name"]
		if _, ok := f.coll("bld_secrets")[key+"/"+r.P["secret"]]; !ok {
			return notFound()
		}
		delete(f.coll("bld_secrets"), key+"/"+r.P["secret"])
		return view(f, key)
	})
	return b
}

func (b *bldFake) addServer(name string) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		b.f.t.Fatal(err)
	}
	b.f.mu.Lock()
	defer b.f.mu.Unlock()
	b.ids[name] = id
}

// sent is how often a secret was set, the value the servers opened and the servers it is sealed to.
func (b *bldFake) sent(name string) (int, string, []string) {
	b.f.mu.Lock()
	defer b.f.mu.Unlock()
	n := 0
	if s, ok := b.f.coll("bld_sent")[name]; ok {
		n = s["n"].(int)
	}
	p, _ := b.f.coll("bld_plain")["production/web/"+name]["value"].(string)
	servers, _ := b.f.coll("bld_secrets")["production/web/"+name]["servers"].([]string)
	return n, p, servers
}

func (b *bldFake) has(name string) bool {
	b.f.mu.Lock()
	defer b.f.mu.Unlock()
	_, ok := b.f.coll("bld_secrets")["production/web/"+name]
	return ok
}

func bldConfig(f *fakeAPI, secret, version string) string {
	return f.providerConfig() + fmt.Sprintf(`resource "unrent_service_build" "web" {
  environment           = "production"
  service               = "web"
  build_secrets_wo      = { NPM_TOKEN = %q }
  build_secrets_version = %q
}
`, secret, version)
}

const (
	bldA = "agt_build000000000000a"
	bldB = "agt_build000000000000b"
	bldC = "agt_build000000000000c"
)

func TestServiceBuildLifecycle(t *testing.T) {
	acceptanceBinary(t)
	b := newBldFake(t, bldA, bldB)
	f := b.f
	bodies := svcRecordBodies(f)
	const res = "unrent_service_build.web"
	secrets := []string{"npm-s3cr3t-one", "npm-s3cr3t-two"}
	noPlaintext := func(s *terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, body := range *bodies {
			for _, p := range secrets {
				if strings.Contains(body, p) {
					t.Errorf("a request body carries a build secret in plaintext: %s", body)
				}
			}
		}
		for k, v := range s.RootModule().Resources[res].Primary.Attributes {
			for _, p := range secrets {
				if strings.Contains(v, p) {
					t.Errorf("state attribute %s holds a build secret", k)
				}
			}
			if strings.HasPrefix(k, "build_secrets_wo") {
				t.Errorf("state holds %s = %q (write-only)", k, v)
			}
		}
		return nil
	}
	want := func(n int, value string, servers ...string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			got, p, ss := b.sent("NPM_TOKEN")
			if got != n || p != value || strings.Join(ss, ",") != strings.Join(servers, ",") {
				t.Errorf("NPM_TOKEN: sent %d times, opened %q, sealed to %v; want %d, %q, %v", got, p, ss, n, value, servers)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if b.has("NPM_TOKEN") {
				t.Error("destroy left NPM_TOKEN")
			}
			if !b.has("CONSOLE_ONLY") {
				t.Error("destroy removed a build secret it does not own")
			}
			s, _ := f.get("bld_services", "production/web")
			if w, _ := s["watch"].([]any); len(w) != 1 || w[0] != "console/**" {
				t.Errorf("destroy changed the watch paths (unrent_service owns them): %v", w)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: bldConfig(f, secrets[0], "1"),
				Check: resource.ComposeTestCheckFunc(
					noPlaintext,
					resource.TestCheckResourceAttr(res, "id", "production/web"),
					resource.TestCheckNoResourceAttr(res, "watch_paths"),
					resource.TestCheckResourceAttr(res, "build_secret_names.#", "1"),
					resource.TestCheckResourceAttr(res, "build_secret_names.0", "NPM_TOKEN"),
					resource.TestCheckResourceAttr(res, "builds_on", bldA),
					resource.TestCheckNoResourceAttr(res, "build_secrets_wo"),
					want(1, secrets[0], bldA, bldB),
				),
			},
			// A new value without a new version is not sent (not compared).
			{
				Config: bldConfig(f, secrets[1], "1"),
				Check:  resource.ComposeTestCheckFunc(noPlaintext, want(1, secrets[0], bldA, bldB)),
			},
			// A new version sends it again.
			{
				Config: bldConfig(f, secrets[1], "2"),
				Check:  resource.ComposeTestCheckFunc(noPlaintext, resource.TestCheckResourceAttr(res, "build_secrets_version", "2"), want(2, secrets[1], bldA, bldB)),
			},
			{
				ResourceName: res, ImportState: true, ImportStateVerify: true, Config: bldConfig(f, secrets[1], "2"),
				// The version is the configuration's own marker: the API has no such value to import.
				ImportStateVerifyIgnore: []string{"build_secrets_version"},
			},
			// In the console: the watch paths changed and a build secret of its own added. Neither is this resource's:
			// the plan leaves both alone (the watch paths are unrent_service's).
			{
				PreConfig: func() {
					s, _ := f.get("bld_services", "production/web")
					s["watch"] = []any{"console/**"}
					f.set("bld_secrets", "production/web/CONSOLE_ONLY", map[string]any{"servers": []string{bldA}})
				},
				Config: bldConfig(f, secrets[1], "2"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr(res, "watch_paths"),
					resource.TestCheckResourceAttr(res, "build_secret_names.#", "2"),
					want(2, secrets[1], bldA, bldB),
				),
			},
			// A server enrolled since cannot open the secret: the plan sends it again, sealed to every server.
			{
				PreConfig: func() { b.addServer(bldC) },
				Config:    bldConfig(f, secrets[1], "2"),
				Check:     resource.ComposeTestCheckFunc(noPlaintext, resource.TestCheckResourceAttr(res, "build_secrets_version", "2"), want(3, secrets[1], bldA, bldB, bldC)),
			},
			// Deleted in the console: sent again.
			{
				PreConfig: func() {
					f.mu.Lock()
					delete(f.coll("bld_secrets"), "production/web/NPM_TOKEN")
					f.mu.Unlock()
				},
				Config: bldConfig(f, secrets[1], "2"),
				Check:  resource.ComposeTestCheckFunc(noPlaintext, want(4, secrets[1], bldA, bldB, bldC)),
			},
			// The same configuration again plans nothing.
			{Config: bldConfig(f, secrets[1], "2"), PlanOnly: true},
		},
	})
}

func TestServiceBuildImportID(t *testing.T) {
	acceptanceBinary(t)
	b := newBldFake(t, bldA)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config:        b.f.providerConfig() + "resource \"unrent_service_build\" \"web\" {\n  environment = \"production\"\n  service = \"web\"\n}\n",
			ResourceName:  "unrent_service_build.web",
			ImportState:   true,
			ImportStateId: "production",
			ExpectError:   regexpMust(`expected <environment>/<service>`),
		}},
	})
}
