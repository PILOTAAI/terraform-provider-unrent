package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const statusWebhookTestSecret = "aB3!cD4@eF5#gH6$iJ7%kL8^mN9&pQ0*"

func statusWebhookFakeAPI(f *fakeAPI) {
	f.handle("createStatusWebhook", func(f *fakeAPI, r req) (int, any) {
		if r.Body["secret"] != statusWebhookTestSecret || r.Body["url"] != "https://hooks.example.net/status-abcd" {
			return 400, map[string]any{"error": "wrong secret material"}
		}
		n := len(f.coll("status_webhook_creates")) + 1
		f.coll("status_webhook_creates")[fmt.Sprint(n)] = map[string]any{}
		id := fmt.Sprintf("sub_%020x", n)
		f.coll("status_webhooks")[id] = map[string]any{"id": id, "url": "https://hooks.example.net/…abcd", "created_at": float64(1_700_000_000_000), "secret": r.Body["secret"]}
		return 201, map[string]any{"webhook": map[string]any{"id": id, "url": "https://hooks.example.net/…abcd", "created_at": float64(1_700_000_000_000)}}
	})
	f.handle("getStatusWebhook", func(f *fakeAPI, r req) (int, any) {
		w, ok := f.coll("status_webhooks")[r.P["statuswebhook"]]
		if !ok {
			return notFound()
		}
		return 200, map[string]any{"webhook": map[string]any{"id": w["id"], "url": w["url"], "created_at": w["created_at"]}}
	})
	f.handle("deleteStatusWebhook", func(f *fakeAPI, r req) (int, any) {
		id := r.P["statuswebhook"]
		if _, ok := f.coll("status_webhooks")[id]; !ok {
			return notFound()
		}
		delete(f.coll("status_webhooks"), id)
		return 200, map[string]any{"removed": id}
	})
}

func TestStatusWebhookLifecycle(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	statusWebhookFakeAPI(f)
	cfg := func(version string) string {
		return f.providerConfig() + `resource "unrent_status_webhook" "ops" {
  url_wo          = "https://hooks.example.net/status-abcd"
  secret_wo       = "` + statusWebhookTestSecret + `"
  secrets_version = "` + version + `"
}
`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{Config: cfg("1"), Check: resource.ComposeTestCheckFunc(
				resource.TestMatchResourceAttr("unrent_status_webhook.ops", "id", regexp.MustCompile(`^sub_[0-9a-f]{20}$`)),
				resource.TestCheckResourceAttr("unrent_status_webhook.ops", "url_display", "https://hooks.example.net/…abcd"),
				resource.TestCheckNoResourceAttr("unrent_status_webhook.ops", "url_wo"),
				resource.TestCheckNoResourceAttr("unrent_status_webhook.ops", "secret_wo"),
			)},
			// Rotating either secret requires an explicit version change and replaces the webhook.
			{Config: cfg("2"), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_status_webhook.ops", "id", "sub_00000000000000000002"),
				resource.TestCheckResourceAttr("unrent_status_webhook.ops", "secrets_version", "2"),
			)},
			{ResourceName: "unrent_status_webhook.ops", ImportState: true, ImportStateId: "sub_00000000000000000002", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"url_wo", "secret_wo", "secrets_version"}, Config: cfg("2")},
		},
		CheckDestroy: func(*terraform.State) error {
			if n := len(f.coll("status_webhooks")); n != 0 {
				t.Errorf("destroy left %d status webhooks", n)
			}
			return nil
		},
	})
}
