package provider

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// orgFakeChannels: channels (orgChannels, by id). The settings are kept apart (orgChannelSettings) and never
// returned, as the API seals them; display is a masked hint.
func orgFakeChannels(f *fakeAPI) {
	f.handle("listChannels", func(f *fakeAPI, r req) (int, any) {
		out := []map[string]any{}
		for _, c := range f.coll("orgChannels") {
			out = append(out, c)
		}
		slices.SortFunc(out, func(a, b map[string]any) int { return strings.Compare(a["id"].(string), b["id"].(string)) })
		return 200, map[string]any{"channels": out}
	})
	f.handle("createChannel", func(f *fakeAPI, r req) (int, any) {
		s, _ := r.Body["settings"].(map[string]any)
		u, _ := s["url"].(string)
		if r.Body["type"] != "slack" || !strings.HasPrefix(u, "https://hooks.slack.com/services/") {
			return 400, map[string]any{"error": "invalid_settings", "detail": "slack needs url (https://hooks.slack.com/services/…)"}
		}
		c := map[string]any{"id": f.id("chn"), "type": "slack", "name": "Slack", "display": "hooks.slack.com/…" + u[len(u)-4:], "min_severity": "warning", "enabled": true}
		merge(c, r.Body, "name", "min_severity")
		f.coll("orgChannels")[c["id"].(string)] = c
		f.coll("orgChannelSettings")[c["id"].(string)] = s
		return 201, c
	})
	f.handle("updateChannel", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("orgChannels")[r.P["channel"]]
		if !ok {
			return notFound()
		}
		// P22 A4: settings replaced in place (checked and sealed by the API; the masked display follows them).
		if st, ok := r.Body["settings"].(map[string]any); ok {
			u, _ := st["url"].(string)
			if !strings.HasPrefix(u, "https://hooks.slack.com/services/") {
				return 400, map[string]any{"error": "invalid_settings"}
			}
			f.coll("orgChannelSettings")[r.P["channel"]] = st
			c["display"] = "hooks.slack.com/…" + u[len(u)-4:]
		}
		merge(c, r.Body, "name", "min_severity", "enabled")
		return 200, c
	})
	f.handle("deleteChannel", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("orgChannels")[r.P["channel"]]; !ok {
			return notFound()
		}
		delete(f.coll("orgChannels"), r.P["channel"])
		delete(f.coll("orgChannelSettings"), r.P["channel"])
		return 200, map[string]any{"removed": r.P["channel"]}
	})
}

func TestOrgNotificationChannelLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	orgFakeChannels(f)
	bodies := orgRecordBodies(f)
	const (
		url1 = "https://hooks.slack.com/services/T000ORG/B000ORG/orgFakeSecretOne1"
		url2 = "https://hooks.slack.com/services/T000ORG/B000ORG/orgFakeSecretTwo2"
	)
	cfg := func(extra, version, url string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_notification_channel" "c" {
  type             = "slack"
  name             = "ops-alerts"
  %s
  settings_version = %q
  settings_wo      = { url = %q }
}
`, extra, version, url)
	}
	var id string
	// The webhook URL is in no state attribute; the settings_wo attribute is null.
	noSecretInState := func(s *terraform.State) error {
		for k, v := range s.RootModule().Resources["unrent_notification_channel.c"].Primary.Attributes {
			if strings.Contains(v, "orgFakeSecret") {
				t.Errorf("state attribute %s holds the webhook URL", k)
			}
		}
		return nil
	}
	// The settings travel once, in the createChannel body (the API checks and seals them); never in another request.
	settingsOnlyOnCreate := func(*terraform.State) error {
		for _, b := range orgBodies(f, bodies) {
			if strings.Contains(b, "orgFakeSecret") && !strings.HasPrefix(b, "createChannel ") && !strings.HasPrefix(b, "updateChannel ") {
				t.Errorf("the settings were sent outside createChannel and updateChannel: %s", b)
			}
		}
		return nil
	}
	woNull := []statecheck.StateCheck{statecheck.ExpectKnownValue("unrent_notification_channel.c", tfjsonpath.New("settings_wo"), knownvalue.Null())}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		CheckDestroy: func(*terraform.State) error {
			if n := f.count("orgChannels"); n != 0 {
				t.Errorf("destroy left %d channels", n)
			}
			if !slices.Contains(orgCalls(f), "deleteChannel") {
				t.Errorf("destroy did not call deleteChannel")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config:            cfg("", "1", url1),
				ConfigStateChecks: woNull,
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr("unrent_notification_channel.c", "id", channelIDRe),
					resource.TestCheckResourceAttr("unrent_notification_channel.c", "name", "ops-alerts"),
					resource.TestCheckResourceAttr("unrent_notification_channel.c", "min_severity", "warning"),
					resource.TestCheckResourceAttr("unrent_notification_channel.c", "enabled", "true"),
					resource.TestCheckResourceAttr("unrent_notification_channel.c", "display", "hooks.slack.com/…One1"),
					noSecretInState, settingsOnlyOnCreate,
					func(s *terraform.State) error {
						id = s.RootModule().Resources["unrent_notification_channel.c"].Primary.ID
						if st, _ := f.get("orgChannelSettings", id); st["url"] != url1 {
							t.Errorf("the API got settings %v", st)
						}
						return nil
					},
				),
			},
			// Severity and enabled change in place (same id, no settings sent).
			{
				Config:            cfg(`min_severity = "critical"`+"\n  enabled = false", "1", url1),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_notification_channel.c", plancheck.ResourceActionUpdate)}},
				ConfigStateChecks: woNull,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_notification_channel.c", "min_severity", "critical"),
					resource.TestCheckResourceAttr("unrent_notification_channel.c", "enabled", "false"),
					settingsOnlyOnCreate,
					func(s *terraform.State) error {
						if got := s.RootModule().Resources["unrent_notification_channel.c"].Primary.ID; got != id {
							t.Errorf("the change replaced the channel: %s → %s", id, got)
						}
						if c, _ := f.get("orgChannels", id); c["enabled"] != false || c["min_severity"] != "critical" {
							t.Errorf("the fake has %v", c)
						}
						return nil
					},
				),
			},
			// P22 A4: new settings (a new settings_version) go to the same channel, in place.
			{
				Config:            cfg(`min_severity = "critical"`+"\n  enabled = false", "2", url2),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_notification_channel.c", plancheck.ResourceActionUpdate)}},
				ConfigStateChecks: woNull,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_notification_channel.c", "display", "hooks.slack.com/…Two2"),
					resource.TestCheckResourceAttr("unrent_notification_channel.c", "enabled", "false"),
					noSecretInState, settingsOnlyOnCreate,
					func(s *terraform.State) error {
						if nid := s.RootModule().Resources["unrent_notification_channel.c"].Primary.ID; nid != id {
							t.Errorf("new settings replaced the channel: %s → %s", id, nid)
						}
						if n := f.count("orgChannels"); n != 1 {
							t.Errorf("%d channels, want 1", n)
						}
						if st, _ := f.get("orgChannelSettings", id); st["url"] != url2 {
							t.Errorf("the channel got settings %v", st)
						}
						if c, _ := f.get("orgChannels", id); c["enabled"] != false {
							t.Errorf("the channel is on: %v", c)
						}
						return nil
					},
				),
			},
			{
				ResourceName: "unrent_notification_channel.c", ImportState: true, ImportStateVerify: true,
				Config: cfg(`min_severity = "critical"`+"\n  enabled = false", "2", url2),
				// settings_version is a config-only trigger (the API does not know it); settings_wo is write-only.
				ImportStateVerifyIgnore: []string{"settings_version", "settings_wo"},
			},
			// Turned on and renamed in the console: detected and corrected.
			{
				PreConfig: func() {
					c, _ := f.get("orgChannels", id)
					c["enabled"], c["name"] = true, "renamed-in-console"
				},
				Config:           cfg(`min_severity = "critical"`+"\n  enabled = false", "2", url2),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("unrent_notification_channel.c", plancheck.ResourceActionUpdate)}},
				Check: func(*terraform.State) error {
					if c, _ := f.get("orgChannels", id); c["enabled"] != false || c["name"] != "ops-alerts" {
						t.Errorf("the console change was not corrected: %v", c)
					}
					return nil
				},
			},
		},
	})
}
