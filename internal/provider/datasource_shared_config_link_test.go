package provider

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSharedConfigLinkMatchesOnlyEffectiveMetadata(t *testing.T) {
	const returned = `{"version":7,"vars":[{"name":"API_TOKEN","kind":"secret","from":"shared","group":"g","entry":"TOKEN","pinned_version":2,"value":"synthetic","sealed":"synthetic"}]}`
	var got effectiveConfigAPI
	if err := json.Unmarshal([]byte(returned), &got); err != nil {
		t.Fatal(err)
	}
	want := sharedConfigLinkModel{Alias: types.StringValue("API_TOKEN"), Entry: types.StringValue("TOKEN"), Group: types.StringValue("g"), PinnedVersion: types.Int64Value(2)}
	if !want.matches(got.Vars[0]) {
		t.Fatal("expected exact shared link to match")
	}
	want.PinnedVersion = types.Int64Null()
	if want.matches(got.Vars[0]) {
		t.Fatal("a pinned revision matched a tracking link")
	}
	got.Vars[0].PinnedVersion = nil
	got.Vars[0].From = "service"
	if want.matches(got.Vars[0]) {
		t.Fatal("a local override satisfied the shared link")
	}
	projected, _ := json.Marshal(got)
	if bytes.Contains(projected, []byte("synthetic")) {
		t.Fatal("the Terraform model retained the original response")
	}
}
