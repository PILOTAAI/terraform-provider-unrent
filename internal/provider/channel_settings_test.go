package provider

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// P22 A4 (docs/terraform-v2.md): a new settings_version sends the new write-only settings to the same channel
// (PATCH settings) instead of replacing it; the settings never reach the state.
func a4FakeChannels(f *fakeAPI) {
	view := func(c map[string]any) map[string]any {
		return map[string]any{"id": c["id"], "type": c["type"], "name": c["name"], "display": c["display"], "min_severity": c["min_severity"], "enabled": c["enabled"]}
	}
	f.handle("createChannel", func(f *fakeAPI, r req) (int, any) {
		s, _ := r.Body["settings"].(map[string]any)
		c := map[string]any{"id": fmt.Sprintf("chn_%020x", f.seq+1), "type": r.Body["type"], "name": r.Body["name"], "min_severity": r.Body["min_severity"], "enabled": true, "settings": s, "display": fmt.Sprint(s["url"])[len(fmt.Sprint(s["url"]))-4:], "created": true}
		f.seq++
		f.coll("channels")[c["id"].(string)] = c
		return 201, view(c)
	})
	f.handle("listChannels", func(f *fakeAPI, r req) (int, any) {
		var out []map[string]any
		for _, c := range f.coll("channels") {
			out = append(out, view(c))
		}
		return 200, map[string]any{"channels": out}
	})
	f.handle("updateChannel", func(f *fakeAPI, r req) (int, any) {
		c, ok := f.coll("channels")[r.P["channel"]]
		if !ok {
			return notFound()
		}
		merge(c, r.Body, "name", "min_severity", "enabled")
		if s, ok := r.Body["settings"].(map[string]any); ok {
			c["settings"] = s
			u := fmt.Sprint(s["url"])
			c["display"] = u[len(u)-4:]
		}
		return 200, view(c)
	})
	f.handle("deleteChannel", func(f *fakeAPI, r req) (int, any) {
		delete(f.coll("channels"), r.P["channel"])
		return 200, map[string]any{"deleted": true}
	})
}

func TestChannelSettingsChangeInPlace(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a4FakeChannels(f)
	cfg := func(url, version string) string {
		return f.providerConfig() + fmt.Sprintf(`
resource "unrent_notification_channel" "ops" {
  type             = "slack"
  name             = "Ops"
  min_severity     = "warning"
  settings_wo      = { url = %q }
  settings_version = %q
}`, url, version)
	}
	first := "https://hooks.slack.com/services/T0/B0/AAAAAAAAAAAAAAAAAAAA1111"
	second := "https://hooks.slack.com/services/T1/B1/BBBBBBBBBBBBBBBBBBBB2222"
	var id string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: cfg(first, "1"),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources["unrent_notification_channel.ops"].Primary.ID
					return nil
				},
			},
			{
				Config: cfg(second, "2"),
				Check: func(s *terraform.State) error {
					rs := s.RootModule().Resources["unrent_notification_channel.ops"].Primary
					if rs.ID != id {
						t.Errorf("settings_version replaced the channel: %s → %s", id, rs.ID)
					}
					c, _ := f.get("channels", id)
					if got := c["settings"].(map[string]any)["url"]; got != second {
						t.Errorf("the channel did not get the new settings: %v", got)
					}
					if f.count("channels") != 1 {
						t.Errorf("%d channels, want 1", f.count("channels"))
					}
					st, _ := json.Marshal(rs.Attributes)
					if strings.Contains(string(st), "BBBBBBBBBBBBBBBBBBBB2222") || strings.Contains(string(st), "AAAAAAAAAAAAAAAAAAAA1111") {
						t.Errorf("a setting reached the state: %s", st)
					}
					return nil
				},
			},
			// The same version again: no change, so the settings are not sent again (the plan is empty).
			{Config: cfg(second, "2"), PlanOnly: true},
		},
	})
}
