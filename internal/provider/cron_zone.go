package provider

import "regexp"

// cronZoneRe is the API's time zone pattern (W5-B, docs/cron.md §2); UTC is sent as no zone.
var cronZoneRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]{0,30}(/[A-Za-z0-9_+-]{1,30}){0,2}$`)

// cronBody is putCron's body: the zone only when it is not UTC, so a schedule without one is sent as before.
func cronBody(m *cronModel, argv []string) map[string]any {
	b := map[string]any{"schedule": m.Schedule.ValueString(), "argv": argv, "timeout_s": m.TimeoutS.ValueInt64()}
	if z := m.Timezone.ValueString(); z != "" && z != "UTC" {
		b["timezone"] = z
	}
	return b
}
