package provider

// P22 F: list "unrent_database" for `terraform query` (list_import.go).

import (
	"context"

	fwlist "github.com/hashicorp/terraform-plugin-framework/list"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

func newDatabaseListResource() fwlist.ListResource {
	return &listImportResource{
		suffix:      "_database",
		description: "Every database (`terraform query`, Terraform 1.14 or later), as `unrent_database` imports it. OpenTofu: `unrent export`.",
		newResource: newDatabaseResource,
		find: func(ctx context.Context, c *client.Client, env string) ([]listImportItem, error) {
			var out struct {
				Databases []struct {
					Env  string `json:"env"`
					Name string `json:"name"`
				} `json:"databases"`
			}
			if err := c.Get(ctx, client.OpListDatabases, nil, listImportQuery(env), &out); err != nil {
				return nil, err
			}
			items := make([]listImportItem, 0, len(out.Databases))
			for _, d := range out.Databases {
				items = append(items, listImportItem{identity: map[string]string{"environment": d.Env, "name": d.Name}, importID: d.Env + "/" + d.Name})
			}
			return items, nil
		},
	}
}
