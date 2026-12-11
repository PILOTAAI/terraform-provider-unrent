package provider

// P22 F: list "unrent_service" for `terraform query` (list_import.go).

import (
	"context"

	fwlist "github.com/hashicorp/terraform-plugin-framework/list"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

func newServiceListResource() fwlist.ListResource {
	return &listImportResource{
		suffix:      "_service",
		description: "Every service (`terraform query`, Terraform 1.14 or later), as `unrent_service` imports it. OpenTofu: `unrent export`.",
		newResource: newServiceResource,
		find: func(ctx context.Context, c *client.Client, env string) ([]listImportItem, error) {
			var out struct {
				Services []struct {
					Env  string `json:"env"`
					Name string `json:"name"`
				} `json:"services"`
			}
			if err := c.Get(ctx, client.OpListServices, nil, listImportQuery(env), &out); err != nil {
				return nil, err
			}
			items := make([]listImportItem, 0, len(out.Services))
			for _, s := range out.Services {
				items = append(items, listImportItem{identity: map[string]string{"environment": s.Env, "name": s.Name}, importID: s.Env + "/" + s.Name})
			}
			return items, nil
		},
	}
}
