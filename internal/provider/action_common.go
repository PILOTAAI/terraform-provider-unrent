package provider

// P22 F (docs/terraform-v2.md §2, §3.F): actions for Terraform 1.14 or later, the imperative operations that are not
// configuration: restart, rollback, backup, drill and re-seal. Each calls the same /v1 operation as the CLI, the API
// and MCP, so it is refused whenever they are. A job held for a person's passkey is never approved here: the action
// prints the approval page and waits for it (approval_timeout), exactly as a resource does, then follows the job or
// the deployment to its end (job_timeout). OpenTofu has no actions yet (opentofu/opentofu#3787): use the CLI.

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/diag"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// actionBase holds the configured API client of an action.
type actionBase struct {
	c *client.Client
}

func (a *actionBase) Configure(_ context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	var b base
	b.configure(req.ProviderData, &resp.Diagnostics)
	a.c = b.c
}

// actionStarted is what an imperative operation answers: a deployment (restart, rollback) or jobs.
type actionStarted struct {
	Deployment *deployment `json:"deployment"`
	JobID      string      `json:"job_id"`
	Jobs       []struct {
		JobID string `json:"job_id"`
	} `json:"jobs"`
}

// actionInvoke runs one operation and follows what it started to its end. A held job waits for its passkey
// approval (client.Do never approves); refused, expired or not approved in time is an error naming the page.
func actionInvoke(ctx context.Context, c *client.Client, op client.Operation, p client.Params, body any, what string, resp *action.InvokeResponse) {
	if c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "An action needs the provider's API client.")
		return
	}
	progress := func(f string, a ...any) {
		if resp.SendProgress != nil {
			resp.SendProgress(action.InvokeProgressEvent{Message: fmt.Sprintf(f, a...)})
		}
	}
	progress("%s: asking the API", what)
	var out actionStarted
	appr, err := c.Do(ctx, op, p, body, &out)
	if err != nil {
		actionFail(&resp.Diagnostics, what, err)
		return
	}
	depID, jobs := "", []string{}
	if out.Deployment != nil {
		depID = out.Deployment.ID
	}
	if out.JobID != "" {
		jobs = append(jobs, out.JobID)
	}
	for _, j := range out.Jobs {
		if j.JobID != "" && j.JobID != out.JobID {
			jobs = append(jobs, j.JobID)
		}
	}
	if appr != nil {
		progress("%s: approved (%s)", what, appr.Kind)
		depID, jobs = appr.DeploymentID, nil
		if depID == "" {
			jobs = appr.JobIDs()
		}
	}
	if depID != "" {
		progress("%s: following deployment %s", what, depID)
		if _, err := waitDeployment(ctx, c, depID); err != nil {
			actionFail(&resp.Diagnostics, what, err)
			return
		}
	} else if len(jobs) > 0 {
		progress("%s: following job(s) %v", what, jobs)
		if err := c.WaitJobs(ctx, jobs); err != nil {
			actionFail(&resp.Diagnostics, what, err)
			return
		}
	}
	progress("%s: done", what)
}

func actionFail(diags *diag.Diagnostics, what string, err error) {
	var ae *client.ApprovalError
	if errors.As(err, &ae) {
		diags.AddError("Approval required: "+what, ae.Error())
		return
	}
	fail(diags, what+" failed", err)
}
