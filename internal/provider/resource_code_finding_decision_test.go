package provider

import (
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func decisionAck(fingerprint, state string, acceptedUntil *int64) codeFindingDecisionAck {
	var ack codeFindingDecisionAck
	ack.Finding.Fingerprint = fingerprint
	ack.Finding.State = state
	ack.Finding.AcceptedUntil = acceptedUntil
	return ack
}

func TestCodeFindingDecisionReceiptFailsClosed(t *testing.T) {
	fingerprint := "sec:aws-access-token:0123456789abcdef0123456789abcdef"
	future := time.Now().Add(48 * time.Hour).UnixMilli()
	tooFar := time.Now().Add(91 * 24 * time.Hour).UnixMilli()
	requestedExpiry := time.UnixMilli(future).UTC().Format(time.RFC3339Nano)
	valid := decisionAck(fingerprint, "accepted", &future)

	tests := []struct {
		name     string
		decision string
		expires  string
		ack      codeFindingDecisionAck
		wantErr  bool
	}{
		{name: "valid bounded acceptance", decision: "accept", expires: requestedExpiry, ack: valid},
		{name: "wrong fingerprint", decision: "accept", expires: requestedExpiry, ack: decisionAck("sec:other-rule:0123456789abcdef0123456789abcdef", "accepted", &future), wantErr: true},
		{name: "wrong state", decision: "accept", expires: requestedExpiry, ack: decisionAck(fingerprint, "open", &future), wantErr: true},
		{name: "missing expiry", decision: "accept", expires: requestedExpiry, ack: decisionAck(fingerprint, "accepted", nil), wantErr: true},
		{name: "expired expiry", decision: "accept", expires: requestedExpiry, ack: decisionAck(fingerprint, "accepted", ptrInt64(time.Now().Add(-time.Second).UnixMilli())), wantErr: true},
		{name: "overlong acceptance", decision: "accept", expires: requestedExpiry, ack: decisionAck(fingerprint, "accepted", &tooFar), wantErr: true},
		{name: "different but bounded expiry", decision: "accept", expires: requestedExpiry, ack: decisionAck(fingerprint, "accepted", ptrInt64(time.UnixMilli(future).Add(time.Hour).UnixMilli())), wantErr: true},
		{name: "valid reopen", decision: "reopen", ack: decisionAck(fingerprint, "open", nil)},
		{name: "reopen with expiry", decision: "reopen", ack: decisionAck(fingerprint, "open", &future), wantErr: true},
		{name: "reopen with accepted state", decision: "reopen", ack: decisionAck(fingerprint, "accepted", &future), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := codeFindingDecisionModel{Fingerprint: types.StringValue(fingerprint), Decision: types.StringValue(tt.decision)}
			if tt.expires != "" {
				m.ExpiresAt = types.StringValue(tt.expires)
			}
			err := m.set(tt.ack)
			if (err != nil) != tt.wantErr {
				t.Fatalf("set() error = %v, wantErr %t", err, tt.wantErr)
			}
			if err == nil && m.State.ValueString() != tt.ack.Finding.State {
				t.Fatalf("state = %q, want %q", m.State.ValueString(), tt.ack.Finding.State)
			}
		})
	}
}

func TestCodeFindingDecisionRequestRequiresBoundedHumanDecision(t *testing.T) {
	fingerprint := "dep:pkg:npm/example@1.2.3"
	future := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	tests := []struct {
		name    string
		m       codeFindingDecisionModel
		wantErr bool
	}{
		{
			name: "valid acceptance",
			m:    codeFindingDecisionModel{Environment: types.StringValue("production"), Service: types.StringValue("web"), Fingerprint: types.StringValue(fingerprint), Decision: types.StringValue("accept"), Reason: types.StringValue("mitigation is deployed and tracked"), ExpiresAt: types.StringValue(future)},
		},
		{
			name:    "short reason",
			m:       codeFindingDecisionModel{Environment: types.StringValue("production"), Service: types.StringValue("web"), Fingerprint: types.StringValue(fingerprint), Decision: types.StringValue("accept"), Reason: types.StringValue("waived"), ExpiresAt: types.StringValue(future)},
			wantErr: true,
		},
		{
			name:    "missing expiry",
			m:       codeFindingDecisionModel{Environment: types.StringValue("production"), Service: types.StringValue("web"), Fingerprint: types.StringValue(fingerprint), Decision: types.StringValue("accept"), Reason: types.StringValue("mitigation is deployed and tracked")},
			wantErr: true,
		},
		{
			name:    "too far in future",
			m:       codeFindingDecisionModel{Environment: types.StringValue("production"), Service: types.StringValue("web"), Fingerprint: types.StringValue(fingerprint), Decision: types.StringValue("accept"), Reason: types.StringValue("mitigation is deployed and tracked"), ExpiresAt: types.StringValue(time.Now().Add(91 * 24 * time.Hour).Format(time.RFC3339))},
			wantErr: true,
		},
		{
			name:    "reopen with reason",
			m:       codeFindingDecisionModel{Environment: types.StringValue("production"), Service: types.StringValue("web"), Fingerprint: types.StringValue(fingerprint), Decision: types.StringValue("reopen"), Reason: types.StringValue("no longer accepted")},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := tt.m.request()
			if (err != nil) != tt.wantErr {
				t.Fatalf("request() error = %v, wantErr %t", err, tt.wantErr)
			}
			if err == nil && tt.m.Decision.ValueString() == "accept" {
				if body["reason"] == "" || !strings.HasPrefix(body["expires_at"].(string), "20") {
					t.Fatalf("acceptance body is incomplete: %#v", body)
				}
			}
		})
	}
}

func ptrInt64(v int64) *int64 { return &v }
