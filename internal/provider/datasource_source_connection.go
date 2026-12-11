package provider

// P22 B (docs/terraform-v2.md §3.B): unrent_source_connection finds one connected Git provider, for a repository
// service's `repository.connection` (GitLab.com, Bitbucket Cloud, an organisation's own GitLab, Gitea, GHES or
// Bitbucket Data Center) or `repository.installation_id` (an installation of the GitHub App). Connecting or installing
// a provider is an OAuth or app-install flow in the browser, so it stays in the console: this is data, not a resource.

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type sourceConnectionDataSource struct{ dsBase }

func newSourceConnectionDataSource() datasource.DataSource { return &sourceConnectionDataSource{} }

type sourceConnectionModel struct {
	ID             types.String `tfsdk:"id"`
	Provider       types.String `tfsdk:"git_provider"`
	Label          types.String `tfsdk:"label"`
	Web            types.String `tfsdk:"web"`
	Platform       types.Bool   `tfsdk:"platform"`
	Configured     types.Bool   `tfsdk:"configured"`
	AccountLogin   types.String `tfsdk:"account_login"`
	InstallationID types.Int64  `tfsdk:"installation_id"`
	Suspended      types.Bool   `tfsdk:"suspended"`
	UsedBy         types.List   `tfsdk:"used_by"`
}

// sourceConnectionsAPI is GET /source-connections.
type sourceConnectionsAPI struct {
	Connections []struct {
		ID         string `json:"id"`
		Provider   string `json:"provider"`
		Label      string `json:"label"`
		Web        string `json:"web"`
		Platform   bool   `json:"platform"`
		Configured bool   `json:"configured"`
		Account    *struct {
			Login string `json:"login"`
		} `json:"account"`
		UsedBy []string `json:"used_by"`
	} `json:"connections"`
	GitHub struct {
		Configured    bool `json:"configured"`
		Installations []struct {
			ID        int64  `json:"id"`
			Account   string `json:"account"`
			Suspended bool   `json:"suspended"`
		} `json:"installations"`
	} `json:"github"`
}

func (d *sourceConnectionDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_source_connection"
}

func (d *sourceConnectionDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One connected Git provider, found by `id`, `git_provider` and/or `label` (exactly one must match): GitLab.com (`gitlab.com`), Bitbucket Cloud (`bitbucket.org`), an organisation's own instance (`scn_…`), or an installation of the GitHub App (git_provider `github`, label: the GitHub account it is installed on). Its `id` is a repository service's `repository.connection`; a GitHub installation's `installation_id` its `repository.installation_id`. Connecting a provider or installing the app is done in the console (Settings → Git providers).",
		Attributes: map[string]schema.Attribute{
			"id":              schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "`gitlab.com`, `bitbucket.org`, `scn_…`, or `github/<installation id>`."},
			"git_provider":    schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "github, gitlab, bitbucket, gitea, ghes, bitbucket-dc, …"},
			"label":           schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "The connection's name in the console; for GitHub, the account the app is installed on."},
			"web":             schema.StringAttribute{Computed: true, MarkdownDescription: "The provider's web address."},
			"platform":        schema.BoolAttribute{Computed: true, MarkdownDescription: "A provider Unrent connects for every organisation (GitHub, GitLab.com, Bitbucket Cloud)."},
			"configured":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Usable now (a platform provider can be unconfigured on a self-hosted control plane)."},
			"account_login":   schema.StringAttribute{Computed: true, MarkdownDescription: "The account the token's member linked to it (null: none)."},
			"installation_id": schema.Int64Attribute{Computed: true, MarkdownDescription: "GitHub: the installation id (null for other providers)."},
			"suspended":       schema.BoolAttribute{Computed: true, MarkdownDescription: "GitHub: the installation is suspended."},
			"used_by":         schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The services (`<environment>/<name>`) that build from it."},
		},
	}
}

func (d *sourceConnectionDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.AtLeastOneOf(path.MatchRoot("id"), path.MatchRoot("git_provider"), path.MatchRoot("label"))}
}

func (d *sourceConnectionDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var want sourceConnectionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &want)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out sourceConnectionsAPI
	if err := d.c.Get(ctx, client.OpListSourceConnections, nil, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading Git connections failed", err)
		return
	}
	var rows []sourceConnectionModel
	for _, c := range out.Connections {
		row := sourceConnectionModel{ID: types.StringValue(c.ID), Provider: types.StringValue(c.Provider), Label: types.StringValue(c.Label), Web: types.StringValue(c.Web), Platform: types.BoolValue(c.Platform),
			Configured: types.BoolValue(c.Configured), AccountLogin: types.StringNull(), InstallationID: types.Int64Null(), Suspended: types.BoolValue(false), UsedBy: stringList(append([]string{}, c.UsedBy...))}
		if c.Account != nil {
			row.AccountLogin = types.StringValue(c.Account.Login)
		}
		rows = append(rows, row)
	}
	for _, i := range out.GitHub.Installations {
		rows = append(rows, sourceConnectionModel{ID: types.StringValue("github/" + strconv.FormatInt(i.ID, 10)), Provider: types.StringValue("github"), Label: types.StringValue(i.Account), Web: types.StringValue("https://github.com"),
			Platform: types.BoolValue(true), Configured: types.BoolValue(out.GitHub.Configured && !i.Suspended), AccountLogin: types.StringNull(), InstallationID: types.Int64Value(i.ID), Suspended: types.BoolValue(i.Suspended), UsedBy: stringList([]string{})})
	}
	var hits []sourceConnectionModel
	for _, r := range rows {
		if (want.ID.IsNull() || want.ID.Equal(r.ID)) && (want.Provider.IsNull() || want.Provider.Equal(r.Provider)) && (want.Label.IsNull() || strings.EqualFold(want.Label.ValueString(), r.Label.ValueString())) {
			hits = append(hits, r)
		}
	}
	switch len(hits) {
	case 1:
		resp.Diagnostics.Append(resp.State.Set(ctx, &hits[0])...)
	case 0:
		resp.Diagnostics.AddError("No such Git connection", fmt.Sprintf("none matches%s. Connect the provider (or install the GitHub App) in the console under Settings → Git providers.", describeFilter(want)))
	default:
		var ids []string
		for _, h := range hits {
			ids = append(ids, h.ID.ValueString())
		}
		resp.Diagnostics.AddError("More than one Git connection matches", fmt.Sprintf("%d match%s: %s. Narrow it with id, git_provider or label.", len(hits), describeFilter(want), strings.Join(ids, ", ")))
	}
}

func describeFilter(m sourceConnectionModel) string {
	var parts []string
	for k, v := range map[string]types.String{"id": m.ID, "git_provider": m.Provider, "label": m.Label} {
		if !v.IsNull() {
			parts = append(parts, fmt.Sprintf("%s = %q", k, v.ValueString()))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	sort.Strings(parts)
	return " " + strings.Join(parts, ", ")
}
