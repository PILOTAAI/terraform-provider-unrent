package provider

// P22 D: network (docs/terraform-v2.md §3.D): unrent_tunnel, unrent_port, unrent_ingress and unrent_mesh through
// OpenTofu against the fake API. The fake keeps the console's rules that matter here: a tunnel token arrives sealed
// to its server (the fake opens it with that server's identity, as the server would) and comes back never; public
// ports, the ingress mode and sharing or rotating the environment key are policy jobs held for approval (202
// approval_required, pending for one poll) whose effect happens when the job succeeds; the environment key arrives as
// its public recipient and one wrap per server, each of which opens (with that server's identity) to an identity of
// that recipient; no request and no state carries a token or an identity in clear.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	networkAgent1 = "agt_net00000000000000001"
	networkAgent2 = "agt_net00000000000000002"
	networkAgent3 = "agt_net00000000000000003"
)

type networkFakeServer struct {
	id  string
	key *age.X25519Identity
}

// networkFakeToken is a Cloudflare tunnel token (base64 of {a, t, s}) whose secret part is tag.
func networkFakeToken(tunnel, tag string) string {
	b, _ := json.Marshal(map[string]string{"a": strings.Repeat("b", 32), "t": tunnel, "s": tag + strings.Repeat("x", 40)})
	return base64.StdEncoding.EncodeToString(b)
}

// networkFakeOpen opens an armored age ciphertext with a server's identity.
func networkFakeOpen(ct any, key *age.X25519Identity) (string, error) {
	s, _ := ct.(string)
	if !strings.HasPrefix(s, armor.Header) {
		return "", fmt.Errorf("not sealed (age, armored)")
	}
	rd, err := age.Decrypt(armor.NewReader(strings.NewReader(s)), key)
	if err != nil {
		return "", err
	}
	b, _ := io.ReadAll(rd)
	return string(b), nil
}

// networkFakeJob starts a job that is not held (a mutate job): getJob answers it succeeded and runs its effect.
func networkFakeJob(f *fakeAPI, kind string, effect func()) (int, any) {
	id := f.id("job")
	f.coll("orgJobs")[id] = map[string]any{"kind": kind, "polls": 0, "hold": false, "effect": effect}
	return 201, map[string]any{"job_id": id, "state": "queued"}
}

// networkFake serves a server's network, the mesh and the environment key. servers and members (the servers the
// environment production runs on) are read at each call, so a test can change them between steps.
func networkFake(f *fakeAPI, servers *[]networkFakeServer, members *[]string) {
	orgFakeJobs(f)
	keyOf := func(agent string) *age.X25519Identity {
		for _, s := range *servers {
			if s.id == agent {
				return s.key
			}
		}
		return nil
	}
	f.handle("getNetworkServer", func(f *fakeAPI, r req) (int, any) {
		a := r.P["agent"]
		k := keyOf(a)
		if k == nil {
			return notFound()
		}
		var tunnel any
		if t, ok := f.coll("netTunnels")[a]; ok {
			tunnel = map[string]any{"tunnel_id": t["tunnel_id"], "account_id": t["account_id"], "public": t["public"], "state": t["state"], "error": nil, "config": map[string]any{"state": "manual", "error": nil, "ingress": []any{}}}
		}
		ports := []any{}
		if p, ok := f.coll("netPorts")[a]; ok {
			ports = p["ports"].([]any)
		}
		in := map[string]any{"driver": "caddy", "mode": "caddy", "modes": []string{"caddy", "external", "traefik"}, "listen": nil, "network": nil, "caps": []string{}, "reported": true, "capable": true, "pending": nil, "hostnames": []string{"app.example.com"}}
		if i, ok := f.coll("netIngress")[a]; ok {
			for k, v := range i {
				in[k] = v
			}
		}
		return 200, map[string]any{"agent_id": a, "name": a, "recipient": k.Recipient().String(), "recipient_attestation": attested(a, k.Recipient().String()), "capable": true, "tunnel": tunnel, "ports": ports, "ports_pending": nil, "ipv6_available": false, "database_ports": []any{}, "ingress": in}
	})
	f.handle("setNetworkTunnel", func(f *fakeAPI, r req) (int, any) {
		a := r.P["agent"]
		plain, err := networkFakeOpen(r.Body["token"], keyOf(a))
		if err != nil {
			return 400, map[string]any{"error": "token: the tunnel token sealed to this server (age, in the browser)"}
		}
		f.coll("netOpened")[a] = map[string]any{"token": plain}
		return networkFakeJob(f, "tunnel.set", func() {
			f.coll("netTunnels")[a] = map[string]any{"tunnel_id": r.Body["tunnel_id"], "account_id": r.Body["account_id"], "public": r.Body["public"], "state": "running"}
		})
	})
	f.handle("deleteNetworkTunnel", func(f *fakeAPI, r req) (int, any) {
		a := r.P["agent"]
		if _, ok := f.coll("netTunnels")[a]; !ok {
			return notFound()
		}
		return networkFakeJob(f, "tunnel.set", func() { delete(f.coll("netTunnels"), a) })
	})
	f.handle("setNetworkPorts", func(f *fakeAPI, r req) (int, any) {
		a := r.P["agent"]
		if keyOf(a) == nil {
			return notFound()
		}
		if r.Body["acknowledged"] != true {
			return 400, map[string]any{"error": "not_acknowledged"}
		}
		ports, _ := r.Body["ports"].([]any)
		return orgStartJob(f, "policy.ports.set", "ports", true, func() { f.coll("netPorts")[a] = map[string]any{"ports": ports} })
	})
	f.handle("setNetworkIngress", func(f *fakeAPI, r req) (int, any) {
		a := r.P["agent"]
		if keyOf(a) == nil {
			return notFound()
		}
		mode := r.Body["mode"].(string)
		in := map[string]any{"mode": mode, "driver": map[bool]string{true: "traefik", false: "caddy"}[mode == "traefik"], "listen": nil, "network": nil}
		if mode == "external" {
			if r.Body["acknowledged"] != true {
				return 400, map[string]any{"error": "not_acknowledged"}
			}
			port := 8480.0
			if p, ok := r.Body["listen_port"].(float64); ok {
				port = p
			}
			in["listen"] = fmt.Sprintf("127.0.0.1:%d", int(port))
			in["network"] = r.Body["network"]
		} else if r.Body["listen_port"] != nil || r.Body["network"] != nil {
			return 400, map[string]any{"error": "listen_port: only for external mode"}
		}
		return orgStartJob(f, "ingress.mode.set", "ingress", true, func() { f.coll("netIngress")[a] = in })
	})

	// The mesh and the key of the environment production.
	meshView := func(f *fakeAPI, env string) map[string]any {
		_, on := f.coll("netMesh")[env]
		srv := []any{}
		for i, a := range *members {
			state := "off"
			if on {
				state = "applied"
			}
			srv = append(srv, map[string]any{"agent_id": a, "server_name": a, "address": fmt.Sprintf("10.89.0.%d", i+1), "public_key": strings.Repeat("Q", 43) + "=", "backend": "kernel", "endpoint": nil, "state": state, "error": nil})
		}
		return map[string]any{"env": env, "enabled": on, "listen_port": 51820, "servers": srv}
	}
	f.handle("getNetworkMesh", func(f *fakeAPI, r req) (int, any) { return 200, meshView(f, r.P["env"]) })
	f.handle("enableNetworkMesh", func(f *fakeAPI, r req) (int, any) {
		env := r.P["env"]
		if _, on := f.coll("netMesh")[env]; on {
			return 409, map[string]any{"error": "the mesh is already on for this environment"}
		}
		if len(*members) < 2 {
			return 409, map[string]any{"error": "the environment runs on fewer than two servers: there is nothing to connect"}
		}
		f.coll("netMesh")[env] = map[string]any{}
		return 201, meshView(f, env)
	})
	f.handle("disableNetworkMesh", func(f *fakeAPI, r req) (int, any) {
		env := r.P["env"]
		if _, on := f.coll("netMesh")[env]; !on {
			return notFound()
		}
		delete(f.coll("netMesh"), env)
		return 200, meshView(f, env)
	})
	keyView := func(f *fakeAPI, env string) map[string]any {
		var key any
		k, has := f.coll("netKeys")[env]
		if has {
			key = map[string]any{"recipient": k["recipient"], "version": k["version"], "state": "active", "created_at": 1, "rotated_at": nil, "error": nil}
		}
		srv := []any{}
		ids := map[string]bool{}
		for _, a := range *members {
			ids[a] = true
		}
		for w := range f.coll("netWraps") {
			ids[strings.TrimPrefix(w, env+"/")] = true
		}
		var sorted []string
		for a := range ids {
			sorted = append(sorted, a)
		}
		sort.Strings(sorted)
		for _, a := range sorted {
			state := "missing"
			if w, ok := f.coll("netWraps")[env+"/"+a]; ok {
				state = w["state"].(string)
			}
			srv = append(srv, map[string]any{"agent_id": a, "server_name": a, "member": slices.Contains(*members, a), "recipient": keyOf(a).Recipient().String(), "recipient_attestation": attested(a, keyOf(a).Recipient().String()), "state": state, "error": nil})
		}
		return map[string]any{"env": env, "key": key, "servers": srv, "env_sealed": 0}
	}
	f.handle("getNetworkEnvironmentKey", func(f *fakeAPI, r req) (int, any) { return 200, keyView(f, r.P["env"]) })
	f.handle("createNetworkEnvironmentKey", func(f *fakeAPI, r req) (int, any) {
		env := r.P["env"]
		if _, has := f.coll("netKeys")[env]; has {
			return 409, map[string]any{"error": "the environment already has a key: rotate it instead"}
		}
		for k := range r.Body {
			if k != "recipient" && k != "wraps" {
				return 400, map[string]any{"error": "only recipient and wraps are accepted (never the identity)"}
			}
		}
		rcp, _ := r.Body["recipient"].(string)
		wraps, _ := r.Body["wraps"].(map[string]any)
		for _, a := range *members {
			if _, ok := wraps[a]; !ok {
				return 400, map[string]any{"error": "wrap the key to every server of the environment", "missing": []string{a}}
			}
		}
		for a, w := range wraps {
			plain, err := networkFakeOpen(w, keyOf(a))
			if err != nil {
				return 400, map[string]any{"error": "wraps." + a + ": " + err.Error()}
			}
			// What the server does: the wrap must open to an identity of the key's recipient.
			id, err := age.ParseX25519Identity(strings.TrimSpace(plain))
			if err != nil || id.Recipient().String() != rcp {
				return 400, map[string]any{"error": "wraps." + a + ": not an identity of the recipient"}
			}
			f.coll("netWraps")[env+"/"+a] = map[string]any{"state": "installed"}
		}
		f.coll("netKeys")[env] = map[string]any{"recipient": rcp, "version": 1}
		return 201, keyView(f, env)
	})
	f.handle("shareNetworkEnvironmentKey", func(f *fakeAPI, r req) (int, any) {
		env, a := r.P["env"], r.Body["agent_id"].(string)
		if _, has := f.coll("netKeys")[env]; !has {
			return 404, map[string]any{"error": "the environment has no key"}
		}
		f.coll("netWraps")[env+"/"+a] = map[string]any{"state": "wrapping"}
		return orgStartJob(f, "policy.envkey.wrap", "envkey/"+env, true, func() { f.coll("netWraps")[env+"/"+a] = map[string]any{"state": "installed"} })
	})
	f.handle("rotateNetworkEnvironmentKey", func(f *fakeAPI, r req) (int, any) {
		env := r.P["env"]
		k, has := f.coll("netKeys")[env]
		if !has {
			return 404, map[string]any{"error": "the environment has no key"}
		}
		return orgStartJob(f, "policy.envkey.rotate", "envkey/"+env, true, func() {
			k["version"] = k["version"].(int) + 1
			next, _ := age.GenerateX25519Identity()
			k["recipient"] = next.Recipient().String()
			for w := range f.coll("netWraps") {
				if strings.HasPrefix(w, env+"/") {
					delete(f.coll("netWraps"), w)
				}
			}
			for _, a := range *members {
				f.coll("netWraps")[env+"/"+a] = map[string]any{"state": "installed"}
			}
		})
	})
}

// networkNoPlaintext fails when a request body or the state carries one of the secrets.
func networkNoPlaintext(t *testing.T, f *fakeAPI, bodies *[]string, res string, secrets ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			for _, p := range secrets {
				if strings.Contains(b, p) {
					t.Errorf("a secret was sent in clear: %s", b)
				}
			}
		}
		for k, v := range s.RootModule().Resources[res].Primary.Attributes {
			for _, p := range secrets {
				if strings.Contains(v, p) {
					t.Errorf("state attribute %s holds a secret", k)
				}
			}
		}
		return nil
	}
}

func networkFakeServers() []networkFakeServer {
	var out []networkFakeServer
	for _, a := range []string{networkAgent1, networkAgent2, networkAgent3} {
		k, _ := age.GenerateX25519Identity()
		out = append(out, networkFakeServer{a, k})
	}
	return out
}

func TestNetworkTunnelLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	servers := networkFakeServers()
	members := []string{}
	networkFake(f, &servers, &members)
	bodies := orgRecordBodies(f)
	const res = "unrent_tunnel.edge"
	const tunnel = "c1744f8b-faa1-48a4-9e5c-02ac921467fa"
	tok1, tok2 := networkFakeToken(tunnel, "first-secret"), networkFakeToken(tunnel, "second-secret")
	cfg := func(token, version string, public bool) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_tunnel" "edge" {
  server_id          = %q
  tunnel_token_wo    = %q
  credential_version = %q
  public             = %t
}
`, networkAgent1, token, version, public)
	}
	opened := func(want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			o, _ := f.get("netOpened", networkAgent1)
			if o["token"] != want {
				t.Errorf("the server opened %v, want the configured token", o["token"])
			}
			return nil
		}
	}
	update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := f.get("netTunnels", networkAgent1); ok {
				t.Error("destroy did not stop the tunnel")
			}
			return nil
		},
		Steps: []resource.TestStep{
			// A token that is not one is refused at plan time, before anything is sealed or sent.
			{Config: cfg("bm90LWEtdG9rZW4=", "1", true), PlanOnly: true, ExpectError: regexp.MustCompile(`not a Cloudflare tunnel token`)},
			{
				Config: cfg(tok1, "1", true),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", networkAgent1),
					resource.TestCheckResourceAttr(res, "tunnel_id", tunnel),
					resource.TestCheckResourceAttr(res, "account_id", strings.Repeat("b", 32)),
					resource.TestCheckResourceAttr(res, "state", "running"),
					resource.TestCheckResourceAttr(res, "hostnames_state", "manual"),
					resource.TestCheckNoResourceAttr(res, "tunnel_token_wo"),
					opened(tok1),
					networkNoPlaintext(t, f, bodies, res, tok1, "first-secret"),
				),
			},
			// In place: the token is sent again, sealed again.
			{Config: cfg(tok1, "1", false), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "public", "false"), opened(tok1))},
			{Config: cfg(tok2, "2", false), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(opened(tok2), networkNoPlaintext(t, f, bodies, res, tok1, tok2, "second-secret"))},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: cfg(tok2, "2", false), ImportStateVerifyIgnore: []string{"tunnel_token_wo", "credential_version"}},
			{ResourceName: res, ImportState: true, ImportStateId: "edge", Config: cfg(tok2, "2", false), ExpectError: regexp.MustCompile(`expected a server id`)},
			// Replaced in the console by another tunnel: the plan shows it and apply puts the configured one back.
			{
				PreConfig: func() {
					tn, _ := f.get("netTunnels", networkAgent1)
					tn["tunnel_id"] = "00000000-0000-4000-8000-000000000000"
				},
				Config: cfg(tok2, "2", false), ConfigPlanChecks: update,
				Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "tunnel_id", tunnel), resource.TestCheckResourceAttr(res, "credential_version", "2")),
			},
			// Stopped in the console: planned again.
			{
				PreConfig:        func() { f.mu.Lock(); delete(f.coll("netTunnels"), networkAgent1); f.mu.Unlock() },
				Config:           cfg(tok2, "2", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionCreate)}},
			},
		},
	})
}

func TestNetworkPortLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	servers := networkFakeServers()
	members := []string{}
	networkFake(f, &servers, &members)
	const res = "unrent_port.game"
	one := `{ port = 25565, protocol = "tcp", environment = "production", service = "game", target_port = 25565, allow_from = ["203.0.113.0/24"] }`
	rng := `{ port = 30000, port_end = 30099, protocol = "udp", environment = "production", service = "media", target_port = 30000 }`
	cfg := func(ack bool, ports ...string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_port" "game" {
  server_id    = %q
  acknowledged = %t
  ports        = [%s]
}
`, networkAgent1, ack, strings.Join(ports, ", "))
	}
	stored := func(n int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			p, _ := f.get("netPorts", networkAgent1)
			if got := len(p["ports"].([]any)); got != n {
				t.Errorf("the server has %d ports, want %d", got, n)
			}
			return nil
		}
	}
	update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if p, _ := f.get("netPorts", networkAgent1); len(p["ports"].([]any)) != 0 {
				t.Errorf("destroy did not close the ports: %v", p)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: cfg(false, one), PlanOnly: true, ExpectError: regexp.MustCompile(`acknowledged = true`)},
			{
				Config: cfg(true, one),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "ports.#", "1"),
					resource.TestCheckTypeSetElemNestedAttrs(res, "ports.*", map[string]string{"port": "25565", "protocol": "tcp", "service": "game", "allow_from.#": "1"}),
					stored(1),
					func(*terraform.State) error {
						if c := strings.Join(orgCalls(f), " "); !strings.Contains(c, "setNetworkPorts getJob getJob") {
							t.Errorf("the provider did not wait for the held policy job: %s", c)
						}
						return nil
					},
				),
			},
			{Config: cfg(true, one, rng), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "ports.#", "2"), stored(2),
				resource.TestCheckTypeSetElemNestedAttrs(res, "ports.*", map[string]string{"port": "30000", "port_end": "30099", "protocol": "udp"}))},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: cfg(true, one, rng)},
			// A port added in the console: the plan removes it.
			{
				PreConfig: func() {
					p, _ := f.get("netPorts", networkAgent1)
					p["ports"] = append(p["ports"].([]any), map[string]any{"port": 7000, "proto": "tcp", "env": "production", "service": "game", "target_port": 7000})
				},
				Config: cfg(true, one, rng), ConfigPlanChecks: update, Check: stored(2),
			},
		},
	})
}

func TestNetworkIngressLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	servers := networkFakeServers()
	members := []string{}
	networkFake(f, &servers, &members)
	const res = "unrent_ingress.edge"
	cfg := func(body string) string {
		return f.providerConfig() + fmt.Sprintf("resource \"unrent_ingress\" \"edge\" {\n  server_id = %q\n%s\n}\n", networkAgent1, body)
	}
	ext := "  mode = \"external\"\n  listen_port = 8481\n  network = \"proxy\"\n  acknowledged = true"
	mode := func(want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			i, _ := f.get("netIngress", networkAgent1)
			if i["mode"] != want {
				t.Errorf("the server's mode is %v, want %s", i["mode"], want)
			}
			return nil
		}
	}
	update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if i, _ := f.get("netIngress", networkAgent1); i["mode"] != "caddy" {
				t.Errorf("destroy did not give 80/443 back to Caddy: %v", i)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: cfg("  mode = \"external\""), PlanOnly: true, ExpectError: regexp.MustCompile(`acknowledged = true`)},
			{Config: cfg("  mode = \"caddy\"\n  listen_port = 8481"), PlanOnly: true, ExpectError: regexp.MustCompile(`Only for external mode`)},
			{
				Config: cfg(ext),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "mode", "external"),
					resource.TestCheckResourceAttr(res, "listen_port", "8481"),
					resource.TestCheckResourceAttr(res, "network", "proxy"),
					resource.TestCheckResourceAttr(res, "hostnames.0", "app.example.com"),
					mode("external"),
				),
			},
			{Config: cfg("  mode = \"traefik\""), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "driver", "traefik"), resource.TestCheckNoResourceAttr(res, "listen_port"), mode("traefik"))},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: cfg("  mode = \"traefik\"")},
			// Switched in the console: the plan switches it back (a policy job again).
			{
				PreConfig: func() { i, _ := f.get("netIngress", networkAgent1); i["mode"], i["driver"] = "caddy", "caddy" },
				Config:    cfg("  mode = \"traefik\""), ConfigPlanChecks: update, Check: mode("traefik"),
			},
		},
	})
}

func TestNetworkMeshLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	servers := networkFakeServers()
	members := []string{networkAgent1, networkAgent2}
	networkFake(f, &servers, &members)
	bodies := orgRecordBodies(f)
	const res = "unrent_mesh.prod"
	cfg := func(enabled bool, rotation string) string {
		rot := ""
		if rotation != "" {
			rot = fmt.Sprintf("  key_rotation = %q\n", rotation)
		}
		return f.providerConfig() + fmt.Sprintf("resource \"unrent_mesh\" \"prod\" {\n  environment = \"production\"\n  enabled = %t\n  environment_key = true\n%s}\n", enabled, rot)
	}
	noIdentity := func(s *terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if strings.Contains(b, "AGE-SECRET-KEY") {
				t.Errorf("an identity was sent in clear: %s", b)
			}
		}
		for k, v := range s.RootModule().Resources[res].Primary.Attributes {
			if strings.Contains(v, "AGE-SECRET-KEY") || strings.Contains(v, "BEGIN AGE") {
				t.Errorf("state attribute %s holds key material", k)
			}
		}
		return nil
	}
	called := func(op string, n int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			got := 0
			for _, c := range orgCalls(f) {
				if c == op {
					got++
				}
			}
			if got != n {
				t.Errorf("%s called %d times, want %d", op, got, n)
			}
			return nil
		}
	}
	update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)}}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, on := f.get("netMesh", "production"); on {
				t.Error("destroy did not turn the mesh off")
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Mesh on; the key made here, wrapped to both servers (each wrap opens to an identity of the recipient).
			{
				Config: cfg(true, ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "enabled", "true"),
					resource.TestCheckResourceAttr(res, "environment_key", "true"),
					resource.TestCheckResourceAttr(res, "listen_port", "51820"),
					resource.TestCheckResourceAttr(res, "key_version", "1"),
					resource.TestMatchResourceAttr(res, "key_recipient", regexp.MustCompile(`^age1`)),
					resource.TestCheckResourceAttr(res, "key_servers."+networkAgent2, "installed"),
					resource.TestCheckResourceAttr(res, "addresses."+networkAgent1, "10.89.0.1"),
					called("createNetworkEnvironmentKey", 1),
					noIdentity,
				),
			},
			// A server joined the environment: it misses the key, so the plan shares it (a held policy job).
			{
				PreConfig: func() { members = append(members, networkAgent3) },
				Config:    cfg(true, ""), ConfigPlanChecks: update,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "key_servers."+networkAgent3, "installed"),
					called("shareNetworkEnvironmentKey", 1), called("createNetworkEnvironmentKey", 1),
					func(*terraform.State) error {
						if c := strings.Join(orgCalls(f), " "); !strings.Contains(c, "shareNetworkEnvironmentKey getJob getJob") {
							t.Errorf("the provider did not wait for the held policy job: %s", c)
						}
						return nil
					},
				),
			},
			// A server left the environment but still holds the key: the plan rotates it (a held policy job).
			{
				PreConfig: func() { members = []string{networkAgent1, networkAgent3} },
				Config:    cfg(true, ""), ConfigPlanChecks: update,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(res, "key_version", "2"),
					resource.TestCheckNoResourceAttr(res, "key_servers."+networkAgent2),
					resource.TestCheckNoResourceAttr(res, "key_rotation"),
					called("rotateNetworkEnvironmentKey", 1), noIdentity,
				),
			},
			// A rotation asked for.
			{Config: cfg(true, "2026-11"), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "key_version", "3"), called("rotateNetworkEnvironmentKey", 2))},
			{ResourceName: res, ImportState: true, ImportStateVerify: true, Config: cfg(true, "2026-11"), ImportStateVerifyIgnore: []string{"key_rotation"}},
			// Turned off in the console: the plan turns it on again.
			{
				PreConfig: func() { f.mu.Lock(); delete(f.coll("netMesh"), "production"); f.mu.Unlock() },
				Config:    cfg(true, "2026-11"), ConfigPlanChecks: update,
				Check: resource.TestCheckResourceAttr(res, "enabled", "true"),
			},
			{Config: cfg(false, "2026-11"), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(res, "enabled", "false"), called("createNetworkEnvironmentKey", 1))},
		},
	})
}
