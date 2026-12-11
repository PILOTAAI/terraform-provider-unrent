package provider

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestReleaseObservationResourceSubmitsAndRefreshesScopedEvidence(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const deployment = "dep_0123456789abcdef0123"
	const intent = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const observation = `{"type":"unrent.release-observation/v1","intent":"` + intent + `","sig":"synthetic-signature"}`
	const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	f.handle("submitReleaseObservation", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["deployment"] != deployment || r.Body["observation"] == nil {
			return notFound()
		}
		return 201, map[string]any{"digest": digest, "stored": true}
	})
	f.handle("getDeployment", func(_ *fakeAPI, r req) (int, any) {
		if r.P["deployment"] != deployment {
			return notFound()
		}
		return 200, map[string]any{"id": deployment, "env": "production", "release_intent": map[string]any{"digest": intent}}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `resource "unrent_release_observation" "customer_scan" {
  environment = "production"
  deployment_id = "` + deployment + `"
  observation_json = jsonencode({ type = "unrent.release-observation/v1", intent = "` + intent + `", sig = "synthetic-signature" })
}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_release_observation.customer_scan", "id", digest),
				resource.TestCheckResourceAttr("unrent_release_observation.customer_scan", "digest", digest),
				resource.TestCheckResourceAttr("unrent_release_observation.customer_scan", "environment", "production"),
			),
		}},
	})
	var submissions, deploymentReads int
	for _, call := range f.calls {
		if call == "submitReleaseObservation" {
			submissions++
		}
		if call == "getDeployment" {
			deploymentReads++
		}
	}
	if submissions != 1 || deploymentReads != 1 {
		t.Fatalf("expected exactly one evidence submission and one scoped refresh, got %v", f.calls)
	}
}

func TestReleaseRehearsalResourceStartsAndRefreshesBoundRun(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const deployment = "dep_0123456789abcdef0123"
	const rehearsal = "rhr_aaaaaaaaaaaaaaaaaaaa"
	f.handle("startReleaseRehearsal", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "staging" || r.P["deployment"] != deployment || r.Body["platform"] != "linux/amd64" ||
			r.Body["target_agent"] != "agt_aaaaaaaaaaaaaaaa" || r.Body["request_id"] != "release-rehearsal-test-01" {
			return notFound()
		}
		return 202, map[string]any{"rehearsal": rehearsal, "deployment": deployment, "job_id": "job_01ARZ3NDEKTSV4RRFFQ69G5FAV", "state": "pending_approval"}
	})
	f.handle("getReleaseRehearsal", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "staging" || r.P["deployment"] != deployment || r.P["rehearsal"] != rehearsal {
			return notFound()
		}
		return 200, map[string]any{"rehearsal": map[string]any{"id": rehearsal, "deployment": deployment,
			"job_id": "job_01ARZ3NDEKTSV4RRFFQ69G5FAV", "state": "completed", "eligible": true, "outcome": "passed"}}
	})
	config := f.providerConfig() + `resource "unrent_release_rehearsal" "candidate" {
  environment = "staging"
  deployment_id = "` + deployment + `"
  platform = "linux/amd64"
  target_agent = "agt_aaaaaaaaaaaaaaaa"
  request_id = "release-rehearsal-test-01"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: config,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_release_rehearsal.candidate", "id", rehearsal),
				resource.TestCheckResourceAttr("unrent_release_rehearsal.candidate", "state", "pending_approval"),
				resource.TestCheckResourceAttr("unrent_release_rehearsal.candidate", "eligible", "false"),
				resource.TestCheckNoResourceAttr("unrent_release_rehearsal.candidate", "outcome"),
			),
		}, {
			Config: config,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_release_rehearsal.candidate", "id", rehearsal),
				resource.TestCheckResourceAttr("unrent_release_rehearsal.candidate", "state", "completed"),
				resource.TestCheckResourceAttr("unrent_release_rehearsal.candidate", "eligible", "true"),
				resource.TestCheckResourceAttr("unrent_release_rehearsal.candidate", "outcome", "passed"),
			),
		}},
	})
	starts, reads := 0, 0
	for _, call := range f.calls {
		if call == "startReleaseRehearsal" {
			starts++
		}
		if call == "getReleaseRehearsal" {
			reads++
		}
	}
	if starts != 1 || reads < 1 {
		t.Fatalf("expected exactly one intent-bound start and at least one scoped refresh, got %v", f.calls)
	}
}

func TestReleaseActivationsDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const deployment = "dep_0123456789abcdef0123"
	receipt := json.RawMessage(`{"type":"unrent.release-activation/v1","sig":"synthetic-receipt-for-provider-transport"}`)
	assessment := json.RawMessage(`{"v":1,"components":[{"app":"web","config_version":2,"incomplete":false,"findings":["container.writable_root"]}]}`)
	proof := map[string]any{"type": "unrent.release-effective-config/v1", "activation": "sha256:" + strings.Repeat("a", 64),
		"sig": "synthetic-proof-for-provider-transport", "assessment": assessment}
	activations := []map[string]any{{"receipt": receipt, "signer_key": "synthetic-public-key", "current_key_status": "registered",
		"effective_configuration": assessment, "effective_configuration_proof": proof, "late_final": true}}
	intent := map[string]any{"record": map[string]any{"type": "unrent.release-intent/v1", "operation": deployment},
		"digest": "sha256:" + strings.Repeat("b", 64), "captured_at": int64(1796212800000)}
	decisions := []map[string]any{{"decision": map[string]any{"type": "unrent.release-decision/v1", "outcome": "allow"},
		"bundle": map[string]any{"intent": intent["record"], "observations": []any{}}, "reasons": []any{},
		"current_issuer_status": map[string]any{"source": "control_plane_registry", "signed": false, "checked_at": int64(1796212800000),
			"suites": []map[string]any{{"suite": "sha256:" + strings.Repeat("e", 64), "status": "revoked", "reason_code": "compromised_issuer"}}}}}
	policy := map[string]any{"deployment": deployment, "policy": map[string]any{"type": "unrent.release-policy/v1", "revision": 2},
		"digest": "sha256:" + strings.Repeat("c", 64), "intent_revision": 1, "current_revision": 2, "superseded": true}
	suites := []map[string]any{{"suite": map[string]any{"type": "unrent.customer-regression-suite/v1", "protocol": "http"},
		"digest": "sha256:" + strings.Repeat("d", 64), "registered_by": "usr_owner", "registered_at": int64(1796212800000)}}
	wantIntent, err := json.Marshal(intent)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(activations)
	if err != nil {
		t.Fatal(err)
	}
	wantDecisions, err := json.Marshal(decisions)
	if err != nil {
		t.Fatal(err)
	}
	wantPolicy, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	wantSuites, err := json.Marshal(suites)
	if err != nil {
		t.Fatal(err)
	}
	f.handle("getDeployment", func(_ *fakeAPI, r req) (int, any) {
		if r.P["deployment"] != deployment {
			return notFound()
		}
		return 200, map[string]any{"id": deployment, "release_intent": intent, "release_activations": activations, "release_decisions": decisions,
			"release_policy_current": policy, "release_regression_suites": suites}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `data "unrent_release_activations" "current" { deployment_id = "` + deployment + `" }`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.unrent_release_activations.current", "activations_json", string(want)),
				resource.TestCheckResourceAttr("data.unrent_release_activations.current", "intent_json", string(wantIntent)),
				resource.TestCheckResourceAttr("data.unrent_release_activations.current", "decisions_json", string(wantDecisions)),
				resource.TestCheckResourceAttr("data.unrent_release_activations.current", "policy_json", string(wantPolicy)),
				resource.TestCheckResourceAttr("data.unrent_release_activations.current", "suites_json", string(wantSuites)),
			),
		}},
	})
}

func TestDeploymentReconciliationResource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const deployment = "dep_0123456789abcdef0123"
	f.handle("reconcileDeployment", func(_ *fakeAPI, r req) (int, any) {
		if r.P["deployment"] != deployment || len(r.Body) != 0 {
			return notFound()
		}
		return 200, map[string]any{"id": deployment, "state": "succeeded", "rollout": map[string]any{"state": "reconciled"}}
	})
	// A Deployment, as getDeployment answers it: no rollout (the reconciliation's answer is kept).
	f.handle("getDeployment", func(_ *fakeAPI, r req) (int, any) {
		if r.P["deployment"] != deployment {
			return notFound()
		}
		return 200, map[string]any{"id": deployment, "state": "succeeded", "kind": "deploy", "steps": []any{}}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `resource "unrent_deployment_reconciliation" "recover" {
  deployment_id = "` + deployment + `"
}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_deployment_reconciliation.recover", "id", deployment),
				resource.TestCheckResourceAttr("unrent_deployment_reconciliation.recover", "deployment_id", deployment),
				resource.TestCheckResourceAttr("unrent_deployment_reconciliation.recover", "state", "succeeded"),
				resource.TestCheckResourceAttr("unrent_deployment_reconciliation.recover", "rollout_state", "reconciled"),
			),
		}},
	})
}

func TestDeploymentReconciliationRejectsMismatchedResponse(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const deployment = "dep_0123456789abcdef0123"
	f.handle("reconcileDeployment", func(_ *fakeAPI, r req) (int, any) {
		if r.P["deployment"] != deployment {
			return notFound()
		}
		return 200, map[string]any{"id": "dep_aaaaaaaaaaaaaaaaaaaa", "state": "succeeded", "rollout": map[string]any{"state": "reconciled"}}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `resource "unrent_deployment_reconciliation" "recover" {
  deployment_id = "` + deployment + `"
}`,
			ExpectError: regexp.MustCompile("Invalid reconciliation response"),
		}},
	})
}

func TestSourceSarifDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	commit := strings.Repeat("a", 40)
	const sarif = `{"version":"2.1.0","runs":[],"properties":{"scope":"current_findings","truncated":true}}`
	f.handle("exportSarif", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["name"] != "web" || r.Q.Get("commit") != commit {
			return notFound()
		}
		return 200, json.RawMessage(sarif)
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `data "unrent_source_sarif" "current" {
  environment = "production"
  service = "web"
  commit = "` + commit + `"
}`,
			Check: resource.TestCheckResourceAttr("data.unrent_source_sarif.current", "sarif_json", sarif),
		}},
	})
}

func TestCustomerVexDataSource(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	issuers := `{"scope":{"environment":"production","resource":"web"},"issuers":[]}`
	documents := `{"scope":{"environment":"production","resource":"web"},"documents":[]}`
	f.handle("listCustomerVexIssuers", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["name"] != "web" {
			return notFound()
		}
		return 200, json.RawMessage(issuers)
	})
	f.handle("listCustomerVexDocuments", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["name"] != "web" {
			return notFound()
		}
		return 200, json.RawMessage(documents)
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `data "unrent_customer_vex" "current" {
  environment = "production"
  service = "web"
}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.unrent_customer_vex.current", "issuers_json", issuers),
				resource.TestCheckResourceAttr("data.unrent_customer_vex.current", "documents_json", documents),
			),
		}},
	})
}

func TestCustomerVexSubmissionResourceSubmitsAndRefreshesImmutableReceipt(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const documentID = "vex_0123456789abcdef0123"
	f.handle("submitCustomerVexDocument", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["name"] != "web" || r.Body["envelope"] == nil {
			return notFound()
		}
		return 201, map[string]any{"document_id": documentID, "digest": digest, "accepted_at": int64(1796212800000), "stored": true}
	})
	f.handle("listCustomerVexDocuments", func(_ *fakeAPI, r req) (int, any) {
		if r.P["env"] != "production" || r.P["name"] != "web" {
			return notFound()
		}
		return 200, map[string]any{"scope": map[string]any{"environment": "production", "resource": "web"}, "documents": []any{
			map[string]any{"document_id": documentID, "digest": digest, "issuer": "issuer_example", "key_id": "key_example", "accepted_at": int64(1796212800000), "accepted_by": "usr_example"},
		}}
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `resource "unrent_customer_vex_submission" "statement" {
  environment = "production"
  service = "web"
  envelope_json = jsonencode({ type = "unrent.customer-openvex/v1", signature_context = "unrent-customer-openvex/v1", sig = "synthetic-signature" })
}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_customer_vex_submission.statement", "id", digest),
				resource.TestCheckResourceAttr("unrent_customer_vex_submission.statement", "document_id", documentID),
				resource.TestCheckResourceAttr("unrent_customer_vex_submission.statement", "digest", digest),
			),
		}},
	})
}

func TestCodeFindingDecisionResourceCreatesAndRefreshesAuditedDecision(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	const fingerprint = "sec:gitleaks:0123456789abcdef"
	until := time.Now().Add(48 * time.Hour).UnixMilli()
	f.handle("decideCodeFinding", func(_ *fakeAPI, r req) (int, any) {
		if r.Body["env"] != "production" || r.Body["service"] != "web" || r.Body["fingerprint"] != fingerprint || r.Body["decision"] != "accept" || r.Body["reason"] == "" {
			return notFound()
		}
		return 200, map[string]any{"finding": map[string]any{"fingerprint": fingerprint, "state": "accepted", "accepted_until": until}}
	})
	f.handle("listCodeFindings", func(_ *fakeAPI, r req) (int, any) {
		if r.Q.Get("env") != "production" || r.Q.Get("service") != "web" {
			return notFound()
		}
		return 200, map[string]any{"findings": []any{map[string]any{"fingerprint": fingerprint, "state": "accepted", "accepted_until": until}}}
	})
	expires := time.UnixMilli(until).UTC().Format(time.RFC3339Nano)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + `resource "unrent_code_finding_decision" "accepted" {
  environment = "production"
  service = "web"
  fingerprint = "` + fingerprint + `"
  decision = "accept"
  reason = "temporary mitigation is deployed and tracked"
  expires_at = "` + expires + `"
}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("unrent_code_finding_decision.accepted", "id", fingerprint),
				resource.TestCheckResourceAttr("unrent_code_finding_decision.accepted", "state", "accepted"),
				resource.TestCheckResourceAttr("unrent_code_finding_decision.accepted", "accepted_until", fmt.Sprint(until)),
			),
		}},
	})
}
