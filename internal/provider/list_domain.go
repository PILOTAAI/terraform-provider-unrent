package provider

// P22 F: list "unrent_domain" for `terraform query` (list_import.go). A www.<apex> that the apex routes with
// `www = true` is part of the apex's unrent_domain, so it is not listed on its own.

import (
	"context"

	fwlist "github.com/hashicorp/terraform-plugin-framework/list"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

func newDomainListResource() fwlist.ListResource {
	return &listImportResource{
		suffix:      "_domain",
		description: "Every custom domain (`terraform query`, Terraform 1.14 or later), as `unrent_domain` imports it; a `www.` host routed by its apex is part of the apex. OpenTofu: `unrent export`.",
		newResource: newDomainResource,
		find: func(ctx context.Context, c *client.Client, env string) ([]listImportItem, error) {
			var out struct {
				Domains []domainAPI `json:"domains"`
			}
			if err := c.Get(ctx, client.OpListDomains, nil, listImportQuery(env), &out); err != nil {
				return nil, err
			}
			pairedWWW := map[string]bool{}
			for _, d := range out.Domains {
				if d.Pair != nil && *d.Pair == "www."+d.Host {
					pairedWWW[*d.Pair] = true
				}
			}
			items := make([]listImportItem, 0, len(out.Domains))
			for _, d := range out.Domains {
				if pairedWWW[d.Host] {
					continue
				}
				items = append(items, listImportItem{identity: map[string]string{"host": d.Host}, importID: d.Host})
			}
			return items, nil
		},
	}
}
