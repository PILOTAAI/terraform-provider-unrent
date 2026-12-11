package client

// P22 E (docs/terraform-v2.md §3.E): deleting a server Unrent created at a cloud. It is not a job: the control plane
// keeps a canonical deletion request, and an approver signs its digest with a passkey in the console (Servers page).
// deleteCloudServer only asks (202 deletion_pending); the provider prints the page and the digest and waits until the
// server is gone — it never approves anything, and no API route would let it.

import (
	"context"
	"fmt"
	"time"
)

// CloudServerDeletion is deleteCloudServer's 202 deletion_pending answer.
type CloudServerDeletion struct {
	Status     string `json:"status"`
	ServerID   string `json:"server_id"`
	Kind       string `json:"kind"`
	Class      string `json:"class"`
	Digest     string `json:"digest"`
	ApproveURL string `json:"approve_url"`
	ExpiresAt  int64  `json:"expires_at"`
	Approvals  struct {
		Required int `json:"required"`
		Given    int `json:"given"`
	} `json:"approvals"`
}

// CloudServerApprovalError: a server's deletion was not approved (in time, or at all).
type CloudServerApprovalError struct {
	Deletion CloudServerDeletion
	Reason   string
}

func (e *CloudServerApprovalError) Error() string {
	d := e.Deletion
	exp := ""
	if d.ExpiresAt > 0 {
		exp = "; the request expires at " + time.UnixMilli(d.ExpiresAt).UTC().Format(time.RFC3339)
	}
	return fmt.Sprintf("%s (%s %s) needs %d approver passkey(s): %s. Approve it at %s (the passkey signs digest %s%s), then run the destroy again.",
		d.Kind, d.Class, d.ServerID, max(d.Approvals.Required, 1), e.Reason, d.ApproveURL, d.Digest, exp)
}

// cloudServerState is the part of getCloudServer the wait reads.
type cloudServerState struct {
	Server struct {
		Status   string `json:"status"`
		Error    string `json:"error"`
		Deletion *struct {
			ExpiresAt int64 `json:"expires_at"`
		} `json:"deletion"`
	} `json:"server"`
}

// WaitCloudServerGone follows a server until it is deleted (getCloudServer answers 404). With d, a deletion request
// waits for its passkey first, up to ApprovalTimeout; once approved the server is deleted at the vendor, up to
// JobTimeout. Without d the deletion is already under way.
func (c *Client) WaitCloudServerGone(ctx context.Context, id string, d *CloudServerDeletion) error {
	approving := d != nil
	if approving {
		c.log(ctx, "%s %s needs approval: open %s and approve it with your passkey (digest %s); waiting up to %s", d.Kind, id, d.ApproveURL, d.Digest, c.ApprovalTimeout)
		if c.ApprovalTimeout <= 0 {
			return &CloudServerApprovalError{Deletion: *d, Reason: "not approved yet (approval_timeout is 0: the provider does not wait)"}
		}
	}
	deadline := c.now().Add(c.ApprovalTimeout)
	if !approving {
		deadline = c.now().Add(c.JobTimeout)
	}
	for {
		var s cloudServerState
		err := c.Get(ctx, OpGetCloudServer, Params{"cloudserver": id}, nil, &s)
		if IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case s.Server.Status == "deleted":
			return nil
		case s.Server.Status == "deleting":
			if approving {
				approving = false
				c.log(ctx, "%s %s approved; deleting it at the cloud", d.Kind, id)
				deadline = c.now().Add(c.JobTimeout)
			}
		case approving && s.Server.Deletion == nil:
			return &CloudServerApprovalError{Deletion: *d, Reason: "the request expired without enough approvals"}
		case !approving:
			return fmt.Errorf("server %s is %s, not being deleted: %s", id, s.Server.Status, s.Server.Error)
		}
		if !c.now().Before(deadline) {
			if approving {
				return &CloudServerApprovalError{Deletion: *d, Reason: fmt.Sprintf("not approved within %s; it keeps waiting in the console until it expires", c.ApprovalTimeout)}
			}
			return fmt.Errorf("server %s was not deleted within job_timeout (%s); Unrent keeps deleting it", id, c.JobTimeout)
		}
		if err := c.sleep(ctx, c.poll()); err != nil {
			return err
		}
	}
}
