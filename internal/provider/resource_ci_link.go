package provider

// P22 D: ci-policy (docs/terraform-v2.md §3.D): unrent_ci_link, a GitHub repository (by its immutable repository_id)
// allowed to deploy to one environment from GitHub Actions, through OIDC: the workflow exchanges the job's GitHub token
// for a ten-minute Unrent token (the provider's `github_actions` block), so CI stores no Unrent secret. The refs, the
// GitHub environments, the scopes and the display name change in place (tokens the new rules would refuse end at
// once); the repository id and the environment name the link, so changing either replaces it. Needs an org admin.
//
// P22 gaps: ci-manage: granting the `manage` scope (a new link with it, or adding it) is a passkey decision. The API
// answers 202 passkey_required with a request an org admin confirms with their own passkey in the console; the
// provider prints the page, waits for it like any approval (approval_timeout) and never confirms it. Keeping or
// dropping manage is at once. A GitHub Enterprise Server link takes the same step (the request names its host).
//
// P22 gaps: ghes: github_host (default github.com) names the GitHub server; a GitHub Enterprise Server host makes the
// link accept that server's Actions tokens (issuer https://<host>/_services/token). It names the link: changing it
// replaces the link.
//
// Link policy (docs/api.md §4): `events` (the GitHub events whose runs may exchange; workflow_run only when listed),
// `workflows` (the workflow files that may) and `github_hosted_only`. On a link with manage or sealed imports, a
// change that widens any of them (or adds a ref, GitHub environment or scope) waits for a passkey like manage itself.

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// The API's patterns (src/api-v1/routes-ci-policy.ts CI_POLICY_PATTERNS).
var (
	ciLinkIDRe     = regexpMust(`^cil_[0-9a-z]{24}$`)
	ciLinkRepoIDRe = regexpMust(`^[1-9][0-9]{0,19}$`)
	ciLinkRepoRe   = regexpMust(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)
	ciLinkRefRe    = regexpMust(`^refs/(heads|tags)/[A-Za-z0-9._/-]{1,200}\*?$`)
	ciLinkGhEnvRe  = regexpMust(`^[A-Za-z0-9._ -]{1,100}$`)
	ciWorkflowRe   = regexpMust(`^\.github/workflows/[A-Za-z0-9_-][A-Za-z0-9._-]{0,99}\.ya?ml$`)
)

// ciLinkEvents: what `events` may list (src/api-v1/ci.ts CI_LINK_EVENTS); ciDefaultEvents: a link's events unless it
// narrows them (every one but workflow_run, which is opt-in only).
var (
	ciDefaultEvents = []string{"push", "workflow_dispatch", "release", "schedule", "merge_group", "repository_dispatch", "deployment"}
	ciLinkEvents    = append(append([]string{}, ciDefaultEvents...), "workflow_run")
)

// P22 gaps: ghes: the API's ghesHost pattern; github.com is the default.
var ghesHostRe = regexpMust(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

const ghesGithubCom = "github.com"

// ciLinkAPI is the CiLink component.
type ciLinkAPI struct {
	ID             string   `json:"id"`
	Provider       string   `json:"provider"`
	GithubHost     string   `json:"github_host"`
	RepositoryID   string   `json:"repository_id"`
	Repository     string   `json:"repository"`
	Environment    string   `json:"environment"`
	Refs           []string `json:"refs"`
	GhEnvironments []string `json:"gh_environments"`
	Scopes         []string `json:"scopes"`
	Events         []string `json:"events"`
	Workflows      []string `json:"workflows"`
	GithubHosted   bool     `json:"github_hosted_only"`
	CreatedBy      string   `json:"created_by"`
}

type ciLinkOut struct {
	Link ciLinkAPI `json:"link"`
}

// P22 gaps: ci-manage
// ciManageOut is createCiLink's or updateCiLink's answer: the link (201/200), or a manage grant held for an admin's
// passkey (202 CiManageRequestAccepted).
type ciManageOut struct {
	Link    *ciLinkAPI        `json:"link"`
	Status  string            `json:"status"`
	Request *memberRequestAPI `json:"request"`
}

// ciManageRequestWait waits for a held manage grant to be confirmed in the console (never confirming it) and returns
// the link the confirmed change made or changed.
func ciManageRequestWait(ctx context.Context, c *client.Client, r *memberRequestAPI) (*ciLinkAPI, error) {
	res, err := memberRequestPoll(ctx, c, r, client.OpGetCiManageRequest, "cimanagerequest")
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(res)
	var out ciLinkOut
	if err := json.Unmarshal(b, &out); err != nil || out.Link.ID == "" {
		return nil, errorf("the confirmed request %s did not name its link", r.ID)
	}
	return &out.Link, nil
}

// ciManageSettle turns either answer into the link, waiting for the passkey when the grant is held.
func ciManageSettle(ctx context.Context, c *client.Client, out *ciManageOut) (*ciLinkAPI, error) {
	if out.Request != nil {
		return ciManageRequestWait(ctx, c, out.Request)
	}
	if out.Link == nil {
		return nil, errorf("the API answered without the link")
	}
	return out.Link, nil
}

type ciLinkResource struct{ base }

func newCiLinkResource() resource.Resource { return &ciLinkResource{} }

type ciLinkModel struct {
	ID                 types.String `tfsdk:"id"`
	GithubHost         types.String `tfsdk:"github_host"`
	RepositoryID       types.String `tfsdk:"repository_id"`
	Repository         types.String `tfsdk:"repository"`
	Environment        types.String `tfsdk:"environment"`
	Refs               types.Set    `tfsdk:"refs"`
	GithubEnvironments types.Set    `tfsdk:"github_environments"`
	Scopes             types.Set    `tfsdk:"scopes"`
	Events             types.Set    `tfsdk:"events"`
	Workflows          types.Set    `tfsdk:"workflows"`
	GithubHostedOnly   types.Bool   `tfsdk:"github_hosted_only"`
	CreatedBy          types.String `tfsdk:"created_by"`
}

func (r *ciLinkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ci_link"
}

func (r *ciLinkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Links a GitHub repository to one environment for GitHub Actions through OIDC: a workflow with `permissions: id-token: write` exchanges its GitHub token for a ten-minute Unrent token bound to this organisation, environment, repository, ref and GitHub environment (the provider's `github_actions` block does this), so CI stores no Unrent secret. The repository is matched by its immutable `repository_id`, never by name. `refs`, `github_environments`, `scopes` and `repository` change in place, and tokens the new rules would refuse stop at once; changing `repository_id` or `environment` replaces the link. Granting the `manage` scope (a new link with it, or adding it) waits for an org admin's passkey in the console: the provider prints the page and waits up to `approval_timeout`, and never confirms; keeping or dropping it is at once. `github_host` names a GitHub Enterprise Server instead of github.com: that server's Actions tokens (issuer `https://<host>/_services/token`) are verified against its published keys, which Unrent fetches only from a public address; such a link takes the same passkey step for `manage`. Needs an org admin.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`cil_…`", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"github_host": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(ghesGithubCom), PlanModifiers: replace,
				MarkdownDescription: "The GitHub server: `github.com` (default) or a GitHub Enterprise Server host such as `ghe.example.com` (no scheme or path). Its keys are fetched from `https://<host>/_services/token/.well-known/jwks`, only when the host resolves to public addresses (publish a private instance through a Cloudflare Tunnel). Changing it replaces the link.",
				Validators:          []validator.String{stringvalidator.LengthAtMost(253), stringvalidator.RegexMatches(ghesHostRe, "a lower-case host name such as ghe.example.com")},
			},
			"repository_id": schema.StringAttribute{
				Required: true, PlanModifiers: replace,
				MarkdownDescription: "GitHub's numeric repository id (the OIDC `repository_id` claim; `gh api repos/OWNER/NAME --jq .id`, with `--hostname` for GitHub Enterprise Server). Changing it replaces the link.",
				Validators:          []validator.String{stringvalidator.RegexMatches(ciLinkRepoIDRe, "the repository's numeric id")},
			},
			"repository": schema.StringAttribute{
				Required: true, MarkdownDescription: "`owner/name`, for people (never matched on: a repository can be renamed or re-registered).",
				Validators: []validator.String{stringvalidator.RegexMatches(ciLinkRepoRe, "owner/name")},
			},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The Unrent environment the CI token is bound to. Changing it replaces the link.", Validators: []validator.String{envValidator()}},
			"refs": schema.SetAttribute{
				Required: true, ElementType: types.StringType,
				MarkdownDescription: "1–10 refs allowed to deploy, e.g. `refs/heads/main` or `refs/tags/v*` (a trailing `*` matches a prefix).",
				Validators:          []validator.Set{setvalidator.SizeBetween(1, 10), setvalidator.ValueStringsAre(stringvalidator.RegexMatches(ciLinkRefRe, "refs/heads/… or refs/tags/…, optionally ending in *"))},
			},
			"github_environments": schema.SetAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "GitHub environments the job must run in (up to 10; unset: none required). Pair with GitHub's own environment protection rules for reviewers.",
				Validators:          []validator.Set{setvalidator.SizeBetween(1, 10), setvalidator.ValueStringsAre(stringvalidator.RegexMatches(ciLinkGhEnvRe, "a GitHub environment name"))},
			},
			"scopes": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				MarkdownDescription: "What the CI tokens may do: `read` (always included) plus `deploy`, `operate` and `manage` (default `read` and `deploy`). Adding `manage` waits for an org admin's passkey in the console (the provider waits up to `approval_timeout` and never confirms); removing it does not.",
				Validators:          []validator.Set{setvalidator.ValueStringsAre(stringvalidator.OneOf("read", "deploy", "operate", "manage"))},
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"events": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				MarkdownDescription: "The GitHub events whose runs may exchange (default `push`, `workflow_dispatch`, `release`, `schedule`, `merge_group`, `repository_dispatch` and `deployment`). `workflow_run` is accepted only when listed: its workflow must never run the triggering run's artifacts or code, which an outsider's pull request can start. To go back to the default, list it in full.",
				Validators:          []validator.Set{setvalidator.SizeBetween(1, len(ciLinkEvents)), setvalidator.ValueStringsAre(stringvalidator.OneOf(ciLinkEvents...))},
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"workflows": schema.SetAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Workflow files of the repository allowed to exchange, such as `.github/workflows/deploy.yml` (matched on the token's `workflow_ref`; unset: any workflow).",
				Validators:          []validator.Set{setvalidator.SizeBetween(1, 10), setvalidator.ValueStringsAre(stringvalidator.RegexMatches(ciWorkflowRe, ".github/workflows/<file>.yml"))},
			},
			"github_hosted_only": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Only jobs on GitHub-hosted runners may exchange (default `false`).",
			},
			"created_by": schema.StringAttribute{Computed: true, MarkdownDescription: "The member who linked it (the CI tokens act as them, with the developer role).", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

// ValidateConfig: read is always granted, so a configuration without it would never match the API's answer.
func (r *ciLinkResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m ciLinkModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !known(m.Scopes) {
		return
	}
	for _, s := range stringSet(ctx, m.Scopes) {
		if s == "read" {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(path.Root("scopes"), "scopes must include read", "Every CI token can read: list \"read\" with the other scopes.")
}

func (r *ciLinkResource) set(m *ciLinkModel, a *ciLinkAPI) {
	m.ID = types.StringValue(a.ID)
	if a.GithubHost == "" {
		m.GithubHost = types.StringValue(ghesGithubCom)
	} else {
		m.GithubHost = types.StringValue(a.GithubHost)
	}
	m.RepositoryID = types.StringValue(a.RepositoryID)
	m.Repository = types.StringValue(a.Repository)
	m.Environment = types.StringValue(a.Environment)
	refs := append([]string{}, a.Refs...)
	sort.Strings(refs)
	m.Refs = stringsToSet(refs)
	if len(a.GhEnvironments) == 0 {
		m.GithubEnvironments = types.SetNull(types.StringType)
	} else {
		m.GithubEnvironments = stringsToSet(a.GhEnvironments)
	}
	m.Scopes = stringsToSet(a.Scopes)
	events := append([]string{}, a.Events...)
	if len(events) == 0 {
		events = append(events, ciDefaultEvents...) // a control plane from before link policy
	}
	m.Events = stringsToSet(events)
	if len(a.Workflows) == 0 {
		m.Workflows = types.SetNull(types.StringType)
	} else {
		m.Workflows = stringsToSet(a.Workflows)
	}
	m.GithubHostedOnly = types.BoolValue(a.GithubHosted)
	m.CreatedBy = types.StringValue(a.CreatedBy)
}

func (r *ciLinkResource) body(ctx context.Context, m *ciLinkModel, create bool) map[string]any {
	b := map[string]any{"repository": m.Repository.ValueString(), "refs": stringSet(ctx, m.Refs), "gh_environments": stringSet(ctx, m.GithubEnvironments)}
	if create {
		b["provider"] = "github"
		if h := m.GithubHost.ValueString(); h != "" && h != ghesGithubCom {
			b["provider"] = "ghes"
			b["github_host"] = h
		}
		b["repository_id"] = m.RepositoryID.ValueString()
		b["environment"] = m.Environment.ValueString()
	}
	if known(m.Scopes) {
		b["scopes"] = stringSet(ctx, m.Scopes)
	}
	if known(m.Events) {
		b["events"] = stringSet(ctx, m.Events)
	}
	b["workflows"] = stringSet(ctx, m.Workflows)
	if !m.GithubHostedOnly.IsNull() && !m.GithubHostedOnly.IsUnknown() {
		b["github_hosted_only"] = m.GithubHostedOnly.ValueBool()
	}
	return b
}

func (r *ciLinkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m ciLinkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out ciManageOut
	if _, err := r.c.Do(ctx, client.OpCreateCiLink, nil, r.body(ctx, &m, true), &out); err != nil {
		fail(&resp.Diagnostics, "Linking the repository failed", err)
		return
	}
	link, err := ciManageSettle(ctx, r.c, &out)
	if err != nil {
		memberRequestFail(&resp.Diagnostics, "Linking the repository failed", err)
		return
	}
	r.set(&m, link)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ciLinkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m ciLinkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out ciLinkOut
	err := r.c.Get(ctx, client.OpGetCiLink, client.Params{"cilink": m.ID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the CI link failed", err)
		return
	}
	r.set(&m, &out.Link)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ciLinkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m ciLinkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out ciManageOut
	if _, err := r.c.Do(ctx, client.OpUpdateCiLink, client.Params{"cilink": m.ID.ValueString()}, r.body(ctx, &m, false), &out); err != nil {
		fail(&resp.Diagnostics, "Changing the CI link failed", err)
		return
	}
	link, err := ciManageSettle(ctx, r.c, &out)
	if err != nil {
		memberRequestFail(&resp.Diagnostics, "Changing the CI link failed", err)
		return
	}
	r.set(&m, link)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ciLinkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m ciLinkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.c.Do(ctx, client.OpDeleteCiLink, client.Params{"cilink": m.ID.ValueString()}, nil, nil); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Unlinking the repository failed", err)
	}
}

func (r *ciLinkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !ciLinkIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected cil_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
