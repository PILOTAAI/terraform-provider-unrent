package provider

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"unrent.dev/terraform-provider-unrent/internal/client"
)

// Record resources whose object was deleted in Unrent (a migration, an environment, a deployment): a refresh answers
// 404. Removed from state with a warning, plan and destroy keep working; failing, every plan (destroy included)
// failed until someone ran `state rm`. These call Read and Delete directly against the fake API: no OpenTofu needed.

func goneClient(f *fakeAPI) *client.Client {
	return &client.Client{API: f.srv.URL, Org: fakeOrg, Token: "t", HTTP: f.srv.Client(), ApprovalTimeout: time.Second, JobTimeout: time.Second, Poll: time.Millisecond}
}

// stateOf is a resource's state holding model.
func stateOf(t *testing.T, r resource.Resource, model any) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)
	if sr.Diagnostics.HasError() {
		t.Fatal(sr.Diagnostics)
	}
	st := tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil)}
	if d := st.Set(ctx, model); d.HasError() {
		t.Fatal(d)
	}
	return st
}

func readRecord(t *testing.T, r resource.Resource, model any) *resource.ReadResponse {
	t.Helper()
	st := stateOf(t, r, model)
	resp := &resource.ReadResponse{State: st}
	r.Read(context.Background(), resource.ReadRequest{State: st}, resp)
	return resp
}

func warned(d diag.Diagnostics, summary string) bool {
	for _, w := range d.Warnings() {
		if w.Summary() == summary {
			return true
		}
	}
	return false
}

func notFoundEverywhere(f *fakeAPI, ops ...string) {
	for _, op := range ops {
		f.handle(op, func(_ *fakeAPI, _ req) (int, any) { return http.StatusNotFound, map[string]any{"error": "not found"} })
	}
}

func TestMigrationDraftGoneIsRemovedFromState(t *testing.T) {
	f := newFakeAPI(t)
	notFoundEverywhere(f, "getDatabaseMigrationIntent")
	r := &databaseMigrationDraftResource{base{c: goneClient(f)}}
	resp := readRecord(t, r, &databaseMigrationDraftModel{
		ID: types.StringValue("dbm_0123456789abcdef0123"), Database: types.StringValue("production/orders"), TargetDatabase: types.StringValue("production/orders_eu"),
		Engine: types.StringValue("postgres"), SourceSite: types.StringValue("fsn1"), TargetSite: types.StringValue("hel1"),
		ResidencyPolicy: types.StringValue("eu"), ProtectionPolicy: types.StringValue("standard"), Phase: types.StringValue("draft"),
	})
	if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() || !warned(resp.Diagnostics, "Migration draft no longer exists") {
		t.Fatalf("a deleted migration draft must leave state with a warning: null=%v %v", resp.State.Raw.IsNull(), resp.Diagnostics)
	}
}

func reviewModel() *environmentMigrationReviewModel {
	return &environmentMigrationReviewModel{
		ID: types.StringValue("chr_0123456789abcdef0123"), Environment: types.StringValue("production"), MigrationID: types.StringValue("move-1"),
		Action: types.StringValue("dispatch"), Revision: types.Int64Value(4), IdempotencyKey: types.StringValue("migration-review-4"),
		State: types.StringValue("pending"), ConfirmURL: types.StringValue("https://console.example.test/review/chr_0123456789abcdef0123"),
		ExpiresAt: types.StringValue("2026-12-02T13:00:00Z"),
	}
}

func TestMigrationReviewGoneIsRemovedFromState(t *testing.T) {
	f := newFakeAPI(t)
	notFoundEverywhere(f, "getEnvironmentMigrationReview")
	r := &environmentMigrationReview{base{c: goneClient(f)}}
	resp := readRecord(t, r, reviewModel())
	if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() || !warned(resp.Diagnostics, "Migration review no longer exists") {
		t.Fatalf("a deleted migration review must leave state with a warning: null=%v %v", resp.State.Raw.IsNull(), resp.Diagnostics)
	}
}

func TestMigrationReviewWithdrawOfAGoneReviewSucceeds(t *testing.T) {
	f := newFakeAPI(t)
	notFoundEverywhere(f, "withdrawEnvironmentMigrationReview")
	r := &environmentMigrationReview{base{c: goneClient(f)}}
	st := stateOf(t, r, reviewModel())
	resp := &resource.DeleteResponse{State: st}
	r.Delete(context.Background(), resource.DeleteRequest{State: st}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("withdrawing a review that is already gone must succeed: %v", resp.Diagnostics)
	}
	// Any other refusal still fails the destroy (the review may still be waiting for a passkey).
	f.handle("withdrawEnvironmentMigrationReview", func(_ *fakeAPI, _ req) (int, any) {
		return http.StatusConflict, map[string]any{"error": "review_confirming"}
	})
	resp = &resource.DeleteResponse{State: st}
	r.Delete(context.Background(), resource.DeleteRequest{State: st}, resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("a refused withdrawal must still fail")
	}
}

func TestReleaseDecisionEvaluationOfAGoneDeploymentIsRemovedFromState(t *testing.T) {
	f := newFakeAPI(t)
	notFoundEverywhere(f, "getDeployment")
	r := &releaseDecisionEvaluationResource{base{c: goneClient(f)}}
	resp := readRecord(t, r, &releaseDecisionEvaluationModel{
		ID: types.StringValue("dep_0123456789abcdef0123"), Environment: types.StringValue("production"), DeploymentID: types.StringValue("dep_0123456789abcdef0123"),
		Intent: types.StringValue("sha256:" + strings.Repeat("a", 64)), DecisionsJSON: types.StringValue("[]"),
	})
	if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() || !warned(resp.Diagnostics, "Deployment no longer exists") {
		t.Fatalf("an evaluation of a deleted deployment must leave state with a warning: null=%v %v", resp.State.Raw.IsNull(), resp.Diagnostics)
	}
}

// The deployment reconciliation reads getDeployment, which has no rollout: the reconciliation's state is kept.
func TestDeploymentReconciliationReadKeepsItsRolloutState(t *testing.T) {
	f := newFakeAPI(t)
	const dep = "dep_0123456789abcdef0123"
	f.handle("getDeployment", func(_ *fakeAPI, r req) (int, any) {
		return 200, map[string]any{"id": r.P["deployment"], "state": "succeeded", "kind": "deploy", "steps": []any{}}
	})
	r := &deploymentReconciliationResource{base{c: goneClient(f)}}
	resp := readRecord(t, r, &deploymentReconciliationModel{ID: types.StringValue(dep), DeploymentID: types.StringValue(dep), State: types.StringValue("running"), RolloutState: types.StringValue("reconciled")})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got deploymentReconciliationModel
	resp.State.Get(context.Background(), &got)
	if got.State.ValueString() != "succeeded" || got.RolloutState.ValueString() != "reconciled" {
		t.Fatalf("state %q rollout %q", got.State.ValueString(), got.RolloutState.ValueString())
	}
}

// Deliberately not removed: a refresh that forgot a deleted growth review would let the next apply stage a new
// provider disk growth (paid, one-way). The error says how to forget it on purpose.
func TestZonalGrowthRequestGoneStaysInStateWithGuidance(t *testing.T) {
	f := newFakeAPI(t)
	notFoundEverywhere(f, "getDatabaseHetznerVolumeGrowth")
	r := &databaseZonalGrowthRequestResource{base{c: goneClient(f)}}
	resp := readRecord(t, r, &databaseZonalGrowthRequestModel{
		ID: types.StringValue("01234567-89ab-cdef-0123-456789abcdef"), State: types.StringValue("pending"), ApproveURL: types.StringValue("https://console.example.test/x"),
		Environment: types.StringValue("production"), Database: types.StringValue("orders"), ProviderKind: types.StringValue("hetzner"),
		AgentID: types.StringValue("agt_0123456789abcdefgh"), VolumeID: types.StringValue("123"), SizeGB: types.Int64Value(20), SizeGiB: types.Int64Null(),
		IdempotencyKey: types.StringValue("grow-1"),
	})
	if resp.State.Raw.IsNull() || !resp.Diagnostics.HasError() {
		t.Fatalf("a missing growth review must stay in state and fail the refresh: null=%v %v", resp.State.Raw.IsNull(), resp.Diagnostics)
	}
	if !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "state rm") {
		t.Fatalf("the error must say how to forget it on purpose: %v", resp.Diagnostics)
	}
}
