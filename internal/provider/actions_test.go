package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// exportFakeActions: restart held for a passkey (approved after one poll, then a deployment), rollback at once,
// backup a job, drill and re-seal held. Bodies are kept for assertions.
func exportFakeActions(f *fakeAPI) {
	f.handle("restart", func(f *fakeAPI, r req) (int, any) {
		if _, ok := f.coll("svc_services")[r.P["env"]+"/"+r.P["name"]]; !ok {
			return notFound()
		}
		job := svcJob(f, "service.restart", 1, nil)
		a := svcApproval(job, "service.restart", r.P["env"]+"/"+r.P["name"])
		a["deployment_id"] = svcDeployment(f)["id"]
		return 202, a
	})
	f.handle("rollback", func(f *fakeAPI, r req) (int, any) {
		f.coll("export_bodies")["rollback"] = r.Body
		return 201, map[string]any{"deployment": svcDeployment(f)}
	})
	f.handle("backupDatabase", func(f *fakeAPI, r req) (int, any) {
		return 201, map[string]any{"status": "queued", "job_id": svcJob(f, "database.backup", 0, nil)}
	})
	f.handle("drillDatabase", func(f *fakeAPI, r req) (int, any) {
		job := svcJob(f, "database.drill", 1000, nil) // never approved in the test
		return 202, svcApproval(job, "database.drill", r.P["env"]+"/"+r.P["db"])
	})
	f.handle("reseal", func(f *fakeAPI, r req) (int, any) {
		f.coll("export_bodies")["reseal"] = r.Body
		job := svcJob(f, "environment.reseal", 2, nil)
		return 202, svcApproval(job, "environment.reseal", r.P["env"])
	})
}

func exportInvoke(t *testing.T, srv tfprotov6.ProviderServer, schemas *tfprotov6.GetProviderSchemaResponse, typ string, set map[string]tftypes.Value) (progress []string, diags []*tfprotov6.Diagnostic) {
	t.Helper()
	s, ok := schemas.ActionSchemas[typ]
	if !ok {
		t.Fatalf("no action %s", typ)
	}
	stream, err := srv.(tfprotov6.ProviderServerWithActions).InvokeAction(context.Background(), &tfprotov6.InvokeActionRequest{ActionType: typ, Config: exportDynamic(t, s.Schema.ValueType(), set)})
	if err != nil {
		t.Fatal(err)
	}
	for ev := range stream.Events {
		switch e := ev.Type.(type) {
		case tfprotov6.ProgressInvokeActionEventType:
			progress = append(progress, e.Message)
		case tfprotov6.CompletedInvokeActionEventType:
			diags = append(diags, e.Diagnostics...)
		}
	}
	return progress, diags
}

func exportStr(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }

func TestVolumeActionsUseScopedAPIJobs(t *testing.T) {
	f := newFakeAPI(t)
	exportFakeOrg(f)
	f.handle("requestVolumeBackup", func(f *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["vol"] != "uploads" || len(r.Body) != 0 {
			return 422, map[string]any{"error": "wrong backup request"}
		}
		return 201, map[string]any{"job_id": svcJob(f, "volume.backup", 0, nil)}
	})
	f.handle("requestVolumeRestoreDrill", func(f *fakeAPI, r req) (int, any) {
		return 202, svcApproval(svcJob(f, "volume.drill", 1000, nil), "volume.drill", r.P["env"]+"/"+r.P["vol"])
	})
	srv, schemas := exportServer(t, f, "0s")
	config := map[string]tftypes.Value{"environment": exportStr("production"), "volume": exportStr("uploads")}
	_, diags := exportInvoke(t, srv, schemas, "unrent_volume_backup", config)
	exportNoErrors(t, "volume backup", diags)
	if j := svcJobsOfKind(f, "volume.backup"); len(j) != 1 || j[0]["polls"].(int) < 1 {
		t.Fatalf("backup job not followed: %+v", j)
	}
	_, diags = exportInvoke(t, srv, schemas, "unrent_volume_drill", config)
	if len(diags) == 0 || !strings.Contains(diags[0].Summary, "Approval required") {
		t.Fatalf("drill held: %+v", diags)
	}
}

// P22 F: the actions call the same operations as the CLI and wait for held jobs without ever approving them: the
// fake's calls are only the operation, job and deployment reads (the API has no approve operation for a token).
func TestActionsWaitForApprovalAndNeverApprove(t *testing.T) {
	f := newFakeAPI(t)
	exportFakeOrg(f)
	exportFakeActions(f)
	srv, schemas := exportServer(t, f, "5s")

	progress, diags := exportInvoke(t, srv, schemas, "unrent_service_restart", map[string]tftypes.Value{"environment": exportStr("production"), "service": exportStr("web")})
	exportNoErrors(t, "restart", diags)
	if j := svcJobsOfKind(f, "service.restart"); len(j) != 1 || j[0]["pending"].(int) != 0 || j[0]["polls"].(int) < 2 {
		t.Fatalf("restart's held job was not waited for through its approval: %+v", j)
	}
	if !strings.Contains(strings.Join(progress, "\n"), "following deployment dep_") {
		t.Errorf("restart did not follow its deployment: %q", progress)
	}

	_, diags = exportInvoke(t, srv, schemas, "unrent_service_rollback", map[string]tftypes.Value{"environment": exportStr("production"), "service": exportStr("web"), "digest": exportStr(svcDigest("ghcr.io/acme/web:1.4.1"))})
	exportNoErrors(t, "rollback", diags)
	if b, _ := f.get("export_bodies", "rollback"); b["digest"] != svcDigest("ghcr.io/acme/web:1.4.1") {
		t.Errorf("rollback body %v", b)
	}

	_, diags = exportInvoke(t, srv, schemas, "unrent_database_backup", map[string]tftypes.Value{"environment": exportStr("production"), "database": exportStr("shop")})
	exportNoErrors(t, "backup", diags)
	if j := svcJobsOfKind(f, "database.backup"); len(j) != 1 || j[0]["polls"].(int) < 1 {
		t.Fatalf("backup job not followed: %+v", j)
	}

	names := tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, []tftypes.Value{exportStr("web/API_KEY"), exportStr("@env/SHARED")})
	_, diags = exportInvoke(t, srv, schemas, "unrent_environment_reseal", map[string]tftypes.Value{"environment": exportStr("staging"), "from": exportStr("production"), "names": names})
	exportNoErrors(t, "reseal", diags)
	if b, _ := f.get("export_bodies", "reseal"); b["from"] != "production" || len(b["names"].([]any)) != 2 {
		t.Errorf("reseal body %v", b)
	}

	for _, c := range f.calls {
		if strings.Contains(strings.ToLower(c), "approv") {
			t.Errorf("an action called %s", c)
		}
	}
}

// A held job that is not approved fails the action with the page and the digest, after approval_timeout; with
// approval_timeout = "0s" at once. Plan-time validation refuses a malformed digest or secret name.
func TestActionsFailWithTheApprovalPage(t *testing.T) {
	f := newFakeAPI(t)
	exportFakeOrg(f)
	exportFakeActions(f)
	srv, schemas := exportServer(t, f, "0s")
	_, diags := exportInvoke(t, srv, schemas, "unrent_database_drill", map[string]tftypes.Value{"environment": exportStr("production"), "database": exportStr("shop")})
	if len(diags) == 0 || !strings.Contains(diags[0].Summary, "Approval required") || !strings.Contains(diags[0].Detail, "https://console.unrent.test/approve/job_") || !strings.Contains(diags[0].Detail, "sha256:abab") {
		t.Fatalf("drill held: %+v", diags)
	}
	if j := svcJobsOfKind(f, "database.drill"); len(j) != 1 || j[0]["pending"].(int) != 1000 {
		t.Fatalf("the held drill changed: %+v", j)
	}

	for typ, set := range map[string]map[string]tftypes.Value{
		"unrent_service_rollback":   {"environment": exportStr("production"), "service": exportStr("web"), "digest": exportStr("latest")},
		"unrent_environment_reseal": {"environment": exportStr("staging"), "names": tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, []tftypes.Value{exportStr("rm -rf /")})},
		"unrent_database_backup":    {"environment": exportStr("Production"), "database": exportStr("shop")},
	} {
		resp, err := srv.(tfprotov6.ProviderServerWithActions).ValidateActionConfig(context.Background(), &tfprotov6.ValidateActionConfigRequest{ActionType: typ, Config: exportDynamic(t, schemas.ActionSchemas[typ].Schema.ValueType(), set)})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Diagnostics) == 0 {
			t.Errorf("%s accepted %v", typ, set)
		}
	}
}
