package provider

// P22 D: network (docs/terraform-v2.md §3.D): what unrent_tunnel, unrent_port and unrent_ingress share — one server's
// network as GET /servers/{agent}/network answers it (the NetworkServer component), and waiting for the job a change
// issued (held for approver passkeys when it is a policy job: the provider prints the page and waits, never approves).

import (
	"context"
	"encoding/json"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// networkServerAPI is the API's NetworkServer (the fields the provider reads).
type networkServerAPI struct {
	AgentID              string             `json:"agent_id"`
	Recipient            *string            `json:"recipient"`
	RecipientAttestation json.RawMessage    `json:"recipient_attestation"` // docs/agent-keys.md §8.1
	Capable              bool               `json:"capable"`
	Tunnel               *networkTunnelAPI  `json:"tunnel"`
	Ports                []networkPortAPI   `json:"ports"`
	PortsPending         *networkPendingAPI `json:"ports_pending"`
	Ingress              networkIngressAPI  `json:"ingress"`
}

type networkTunnelAPI struct {
	TunnelID  string  `json:"tunnel_id"`
	AccountID *string `json:"account_id"`
	Public    bool    `json:"public"`
	State     string  `json:"state"`
	Error     *string `json:"error"`
	Config    struct {
		State *string `json:"state"`
	} `json:"config"`
}

type networkPortAPI struct {
	Port       int64    `json:"port"`
	PortEnd    *int64   `json:"port_end"`
	Proto      string   `json:"proto"`
	Env        string   `json:"env"`
	Service    string   `json:"service"`
	TargetPort int64    `json:"target_port"`
	AllowFrom  []string `json:"allow_from"`
	// W5-A: absent for the defaults (docs/networking.md §6.4).
	IdleTimeoutS  *int64 `json:"idle_timeout_s"`
	ProxyProtocol string `json:"proxy_protocol"`
}

type networkPendingAPI struct {
	JobID string `json:"job_id"`
	State string `json:"state"`
}

type networkIngressAPI struct {
	Driver    string   `json:"driver"`
	Mode      string   `json:"mode"`
	Listen    *string  `json:"listen"`
	Network   *string  `json:"network"`
	Capable   bool     `json:"capable"`
	Hostnames []string `json:"hostnames"`
}

// networkServerGet reads one server's network (a not-found error when the server is not the organisation's).
func networkServerGet(ctx context.Context, c *client.Client, agent string) (*networkServerAPI, error) {
	var s networkServerAPI
	if err := c.Get(ctx, client.OpGetNetworkServer, client.Params{"agent": agent}, nil, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// networkServerChange sends a change of a server's network and waits for its job: a policy job is held for approver
// passkeys first (the client prints the approval page and waits up to approval_timeout).
func networkServerChange(ctx context.Context, c *client.Client, op client.Operation, agent string, body any) error {
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := c.Do(ctx, op, client.Params{"agent": agent}, body, &out)
	if err != nil {
		return err
	}
	ids := []string{out.JobID}
	if appr != nil {
		ids = appr.JobIDs()
	}
	return c.WaitJobs(ctx, ids)
}
