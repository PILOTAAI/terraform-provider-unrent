package provider

// P22 F (docs/terraform-v2.md §3.F): the provider's functions (every engine that has provider functions: Terraform
// 1.8+, OpenTofu 1.7+), and its list resources and actions (Terraform 1.14+; OpenTofu does not have them yet,
// opentofu/opentofu#3787, and uses the CLI for the same operations: `unrent export`, `unrent restart`, …).

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/function"
	fwlist "github.com/hashicorp/terraform-plugin-framework/list"
	"github.com/hashicorp/terraform-plugin-framework/provider"
)

var (
	_ provider.ProviderWithFunctions     = (*unrentProvider)(nil)
	_ provider.ProviderWithListResources = (*unrentProvider)(nil)
	_ provider.ProviderWithActions       = (*unrentProvider)(nil)
)

func (p *unrentProvider) Functions(_ context.Context) []func() function.Function {
	return []func() function.Function{
		func() function.Function { return &parseIDFunction{resources: p.Resources} },
		func() function.Function { return &sealFunction{} },
	}
}

// ListResources: each has the type name of the managed resource it lists (and that resource's identity).
func (p *unrentProvider) ListResources(_ context.Context) []func() fwlist.ListResource {
	return []func() fwlist.ListResource{
		newServiceListResource,
		newDatabaseListResource,
		newDomainListResource,
	}
}

func (p *unrentProvider) Actions(_ context.Context) []func() action.Action {
	return []func() action.Action{
		newServiceRestartAction,
		newServiceRollbackAction,
		newDatabaseBackupAction,
		newDatabaseDrillAction,
		newVolumeBackupAction,
		newVolumeDrillAction,
		newEnvironmentResealAction,
	}
}
