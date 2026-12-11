package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// docs/scaling.md §12: unrent_service's runtime options become spec fields (only what differs) and read back from the
// spec view; a worker has no port.
func runtimeModel() serviceModel {
	return serviceModel{Kind: types.StringUnknown(), Strategy: types.StringUnknown(), Singleton: types.BoolUnknown(),
		StopGraceS: types.Int64Null(), ShmSizeMB: types.Int64Null(), ReleaseCommand: types.ListNull(types.StringType),
		ReleaseTimeoutS: types.Int64Unknown(), SecretFiles: types.MapNull(types.StringType)}
}

func TestRuntimeSpecOfANewService(t *testing.T) {
	ctx := context.Background()
	m := runtimeModel()
	if got := runtimeSpec(ctx, &m, nil); len(got) != 0 {
		t.Fatalf("the defaults send nothing: %v", got)
	}
	m.Kind, m.Singleton, m.StopGraceS, m.ShmSizeMB = types.StringValue("worker"), types.BoolValue(true), types.Int64Value(25), types.Int64Value(1024)
	m.ReleaseCommand = types.ListValueMust(types.StringType, []attr.Value{types.StringValue("node"), types.StringValue("dist/migrate.js")})
	m.SecretFiles = types.MapValueMust(types.StringType, map[string]attr.Value{"/run/keys/sa.json": types.StringValue("GCP_SA")})
	b, _ := json.Marshal(runtimeSpec(ctx, &m, nil))
	want := `{"kind":"worker","release":{"argv":["node","dist/migrate.js"],"timeout_s":900},"secret_files":[{"path":"/run/keys/sa.json","secret":"GCP_SA"}],"shm_size_mb":1024,"singleton":true,"stop_grace_s":25}`
	if string(b) != want {
		t.Fatalf("create body\n got %s\nwant %s", b, want)
	}
}

func TestRuntimeSpecInPlaceAndReadBack(t *testing.T) {
	ctx := context.Background()
	view := serviceSpecAPI{}
	_ = json.Unmarshal([]byte(`{"fields":[{"field":"kind","value":"worker"},{"field":"strategy","value":"stop_first"},{"field":"singleton","value":false},
		{"field":"stop_grace_s","value":25},{"field":"shm_size_mb","value":null},{"field":"release","value":{"argv":["bin/migrate"],"timeout_s":600}},
		{"field":"secret_files","value":[{"secret":"TLS_KEY","path":"/etc/tls.key"}]}]}`), &view)
	var st serviceModel
	readRuntime(&st, &view)
	if st.Kind.ValueString() != "worker" || st.Strategy.ValueString() != "stop_first" || st.StopGraceS.ValueInt64() != 25 || !st.ShmSizeMB.IsNull() ||
		st.ReleaseTimeoutS.ValueInt64() != 600 || len(st.ReleaseCommand.Elements()) != 1 || len(st.SecretFiles.Elements()) != 1 {
		t.Fatalf("read back: %+v", st)
	}
	same := st
	if got := runtimeSpec(ctx, &same, &st); len(got) != 0 {
		t.Fatalf("no change sends nothing: %v", got)
	}
	m := st
	m.StopGraceS, m.ReleaseCommand, m.SecretFiles = types.Int64Null(), types.ListNull(types.StringType), types.MapNull(types.StringType)
	b, _ := json.Marshal(runtimeSpec(ctx, &m, &st))
	if string(b) != `{"release":null,"secret_files":[],"stop_grace_s":null}` {
		t.Fatalf("clearing: %s", b)
	}
	// An older control plane reports none of them: the defaults.
	var old serviceModel
	readRuntime(&old, &serviceSpecAPI{})
	if old.Kind.ValueString() != "web" || old.Strategy.ValueString() != "start_first" || old.Singleton.ValueBool() || !old.ReleaseCommand.IsNull() {
		t.Fatalf("defaults: %+v", old)
	}
	if !isRuntimeKey("release") || isRuntimeKey("port") {
		t.Fatal("runtime keys")
	}
}
