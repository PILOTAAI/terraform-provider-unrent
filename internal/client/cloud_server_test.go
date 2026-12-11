package client

// P22 E: waiting for a cloud server's deletion. The provider only waits: an approver approves it in the console.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestWaitCloudServerGone(t *testing.T) {
	const id = "psv_0123456789abcdef0123"
	path := "GET /v1/orgs/org_aaaaaaaaaaaaaaaa/cloud-servers/" + id
	d := &CloudServerDeletion{Status: "deletion_pending", ServerID: id, Kind: "provider.server.delete", Class: "destructive", Digest: "dg", ApproveURL: "https://app.unrent.dev/org_aaaaaaaaaaaaaaaa/servers"}
	d.Approvals.Required = 1

	t.Run("approved, then deleted at the cloud", func(t *testing.T) {
		f, c := newFake(t)
		answers := []string{`{"server":{"status":"connected","deletion":{"expires_at":1}}}`, `{"server":{"status":"deleting","deletion":null}}`}
		f.routes[path] = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			if len(answers) == 0 {
				w.WriteHeader(404)
				_, _ = w.Write([]byte(`{"error":"not found"}`))
				return
			}
			_, _ = w.Write([]byte(answers[0]))
			answers = answers[1:]
		}
		if err := c.WaitCloudServerGone(context.Background(), id, d); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the request expires without approvals", func(t *testing.T) {
		f, c := newFake(t)
		f.routes[path] = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			_, _ = w.Write([]byte(`{"server":{"status":"connected","deletion":null}}`))
		}
		err := c.WaitCloudServerGone(context.Background(), id, d)
		var ae *CloudServerApprovalError
		if !errors.As(err, &ae) || !strings.Contains(err.Error(), "expired") || !strings.Contains(err.Error(), d.ApproveURL) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("not approved in time: fails with the page and the digest", func(t *testing.T) {
		f, c := newFake(t)
		f.routes[path] = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			_, _ = w.Write([]byte(`{"server":{"status":"connected","deletion":{"expires_at":1}}}`))
		}
		err := c.WaitCloudServerGone(context.Background(), id, d)
		if err == nil || !strings.Contains(err.Error(), "not approved within") || !strings.Contains(err.Error(), "digest dg") {
			t.Fatalf("got %v", err)
		}
		c.ApprovalTimeout = 0
		if err := c.WaitCloudServerGone(context.Background(), id, d); err == nil || !strings.Contains(err.Error(), "does not wait") {
			t.Fatalf("got %v", err)
		}
	})
}
