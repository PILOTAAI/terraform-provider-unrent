package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// W5-B (docs/cron.md §2): unrent_cron's timezone, UTC by default and sent only when it is not UTC; W5-A: unrent_port's
// idle_timeout_s and proxy_protocol in the schema.
func TestCronZoneAndPortOptionsSchema(t *testing.T) {
	m := &cronModel{Schedule: types.StringValue("0 9 * * 1-5"), TimeoutS: types.Int64Value(600), Timezone: types.StringValue("America/New_York")}
	if b := cronBody(m, []string{"bin/report"}); b["timezone"] != "America/New_York" {
		t.Fatalf("%v", b)
	}
	m.Timezone = types.StringValue("UTC")
	if b := cronBody(m, []string{"bin/report"}); len(b) != 3 {
		t.Fatalf("UTC sent a zone: %v", b)
	}
	var cr resource.SchemaResponse
	newCronResource().(*cronResource).Schema(context.Background(), resource.SchemaRequest{}, &cr)
	if _, ok := cr.Schema.Attributes["timezone"]; !ok {
		t.Fatal("unrent_cron has no timezone")
	}
	var pr resource.SchemaResponse
	newPortResource().(*portResource).Schema(context.Background(), resource.SchemaRequest{}, &pr)
	if _, ok := portEntryType.AttrTypes["idle_timeout_s"]; !ok {
		t.Fatal("unrent_port entries have no idle_timeout_s")
	}
	for _, bad := range []string{"../etc/passwd", "Europe Berlin", ""} {
		if cronZoneRe.MatchString(bad) {
			t.Errorf("%q matched", bad)
		}
	}
}

func TestCronTimezone(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	svcFakeCrons(f)
	const res, key = "unrent_cron.report", "production/web/report"
	config := f.providerConfig() + `resource "unrent_cron" "report" {
  environment = "production"
  service     = "web"
  name        = "report"
  schedule    = "0 9 * * 1-5"
  timezone    = "America/New_York"
  command     = ["bin/report"]
}
`
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []tfresource.TestStep{{
			Config: config,
			Check: tfresource.ComposeTestCheckFunc(
				tfresource.TestCheckResourceAttr(res, "timezone", "America/New_York"),
				func(*terraform.State) error {
					if c, _ := f.get("svc_crons", key); c["timezone"] != "America/New_York" {
						t.Errorf("putCron body: %v", c)
					}
					return nil
				},
			),
		}},
	})
}
