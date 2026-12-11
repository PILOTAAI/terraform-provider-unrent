package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// docs/source-providers.md §17: a service made from a repository connection sends {type: "connection", id, …} (no
// provider ids, no sealed token: the connection's credential on the server is reused), and reading it back keeps the
// state naming the connection, although the API answers the provider's own type (no replacement on the next plan).
func TestServiceFromARepositoryConnection(t *testing.T) {
	r := &serviceResource{}
	m := &serviceModel{
		Environment: types.StringValue("staging"), Name: types.StringValue("api"), ServerID: types.StringValue(svcAgent),
		Repository: &repositoryModel{
			Type: types.StringValue("connection"), RepositoryConnection: types.StringValue("rpc_0123456789abcdef0123"), Branch: types.StringValue("main"),
			RootDir: types.StringValue("apps/api"), Connection: types.StringNull(), InstallationID: types.Int64Null(), RepoID: types.StringNull(), URL: types.StringNull(),
			Dockerfile: types.StringNull(), AutoDeploy: types.BoolValue(true),
		},
	}
	b, err := r.createBody(context.Background(), m, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(b["source"])
	if string(got) != `{"auto_deploy":true,"branch":"main","id":"rpc_0123456789abcdef0123","root_dir":"apps/api","type":"connection"}` {
		t.Fatalf("createService source: %s", got)
	}
	var s serviceAPI
	if err := json.Unmarshal([]byte(`{"env":"staging","name":"api","source":{"type":"gitea","connection":"scn_00000000000000000000","repo_id":"55","clone_url":"ssh://git@git.example.com/acme/site.git","branch":"main","root_dir":"apps/api","auto_deploy":true,"repository_connection":"rpc_0123456789abcdef0123"}}`), &s); err != nil {
		t.Fatal(err)
	}
	r.set(m, &s)
	if m.Repository.Type.ValueString() != "connection" || m.Repository.RepositoryConnection.ValueString() != "rpc_0123456789abcdef0123" || !m.Repository.Connection.IsNull() || !m.Repository.RepoID.IsNull() {
		t.Fatalf("state after read: %+v", m.Repository)
	}
	// A service configured with its provider's ids stays that way, even when the API says which connection made it.
	m.Repository = &repositoryModel{Type: types.StringValue("gitea"), URL: types.StringNull()}
	r.set(m, &s)
	if m.Repository.Type.ValueString() != "gitea" || m.Repository.RepoID.ValueString() != "55" || !m.Repository.RepositoryConnection.IsNull() {
		t.Fatalf("a provider-typed state changed: %+v", m.Repository)
	}
}
