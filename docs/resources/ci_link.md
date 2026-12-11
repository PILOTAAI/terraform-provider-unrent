---
page_title: "unrent_ci_link Resource - unrent"
subcategory: ""
description: |-
  Links a GitHub repository to one environment for GitHub Actions through OIDC: a workflow with `permissions: id-token: write` exchanges its GitHub token for a ten-minute Unrent token bound to this organisation, environment, repository, ref and GitHub environment (the provider's `github_actions` block does this), so CI stores no Unrent secret.
---

# unrent_ci_link (Resource)

Links a GitHub repository to one environment for GitHub Actions through OIDC: a workflow with `permissions: id-token: write` exchanges its GitHub token for a ten-minute Unrent token bound to this organisation, environment, repository, ref and GitHub environment (the provider's `github_actions` block does this), so CI stores no Unrent secret. The repository is matched by its immutable `repository_id`, never by name. `refs`, `github_environments`, `scopes` and `repository` change in place, and tokens the new rules would refuse stop at once; changing `repository_id` or `environment` replaces the link. Granting the `manage` scope (a new link with it, or adding it) waits for an org admin's passkey in the console: the provider prints the page and waits up to `approval_timeout`, and never confirms; keeping or dropping it is at once. `github_host` names a GitHub Enterprise Server instead of github.com: that server's Actions tokens (issuer `https://<host>/_services/token`) are verified against its published keys, which Unrent fetches only from a public address; such a link takes the same passkey step for `manage`. Needs an org admin.

## Example Usage

```terraform
# GitHub Actions deploys to production with no stored Unrent secret: the workflow (permissions: id-token: write)
# exchanges its GitHub OIDC token for a ten-minute token bound to this environment, repository, ref and GitHub
# environment. In that workflow: provider "unrent" { org = "org_…"  github_actions { environment = "production" } }.
resource "unrent_ci_link" "web" {
  repository_id       = "123456789" # gh api repos/acme/web --jq .id
  repository          = "acme/web"
  environment         = unrent_environment.production.name
  refs                = ["refs/heads/main", "refs/tags/v*"]
  github_environments = ["production"] # GitHub's own environment protection (reviewers) applies too
  scopes              = ["read", "deploy"]
}

# The same from a GitHub Enterprise Server: its Actions tokens (issuer https://ghe.example.com/_services/token) are
# verified against that server's keys, which Unrent fetches only from a public address. Repository ids are per server.
resource "unrent_ci_link" "web_ghes" {
  github_host   = "ghe.example.com"
  repository_id = "4242" # gh api repos/acme/web --hostname ghe.example.com --jq .id
  repository    = "acme/web"
  environment   = unrent_environment.production.name
  refs          = ["refs/heads/main"]
}
```

## Schema

### Required

- `environment` (String) The Unrent environment the CI token is bound to. Changing it replaces the link.
- `refs` (Set[String]) 1–10 refs allowed to deploy, e.g. `refs/heads/main` or `refs/tags/v*` (a trailing `*` matches a prefix).
- `repository` (String) `owner/name`, for people (never matched on: a repository can be renamed or re-registered).
- `repository_id` (String) GitHub's numeric repository id (the OIDC `repository_id` claim; `gh api repos/OWNER/NAME --jq .id`, with `--hostname` for GitHub Enterprise Server). Changing it replaces the link.

### Optional

- `events` (Set[String]) The GitHub events whose runs may exchange (default `push`, `workflow_dispatch`, `release`, `schedule`, `merge_group`, `repository_dispatch` and `deployment`). `workflow_run` is accepted only when listed: its workflow must never run the triggering run's artifacts or code, which an outsider's pull request can start. To go back to the default, list it in full.
- `github_environments` (Set[String]) GitHub environments the job must run in (up to 10; unset: none required). Pair with GitHub's own environment protection rules for reviewers.
- `github_host` (String) The GitHub server: `github.com` (default) or a GitHub Enterprise Server host such as `ghe.example.com` (no scheme or path). Its keys are fetched from `https://<host>/_services/token/.well-known/jwks`, only when the host resolves to public addresses (publish a private instance through a Cloudflare Tunnel). Changing it replaces the link.
- `github_hosted_only` (Bool) Only jobs on GitHub-hosted runners may exchange (default `false`).
- `scopes` (Set[String]) What the CI tokens may do: `read` (always included) plus `deploy`, `operate` and `manage` (default `read` and `deploy`). Adding `manage` waits for an org admin's passkey in the console (the provider waits up to `approval_timeout` and never confirms); removing it does not.
- `workflows` (Set[String]) Workflow files of the repository allowed to exchange, such as `.github/workflows/deploy.yml` (matched on the token's `workflow_ref`; unset: any workflow).

### Read-Only

- `created_by` (String) The member who linked it (the CI tokens act as them, with the developer role).
- `id` (String) `cil_…`

## Who owns each field

| Field | Owner |
|---|---|
| `created_by` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `events` | Terraform when set; left as it is (the console's or the default) when not |
| `github_environments` | Terraform |
| `github_host` | Terraform when set; left as it is (the console's or the default) when not |
| `github_hosted_only` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `refs` | Terraform |
| `repository` | Terraform |
| `repository_id` | Terraform |
| `scopes` | Terraform when set; left as it is (the console's or the default) when not |
| `workflows` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Granting the `manage` scope (a new link with it, or adding it) waits for an org admin's passkey in the console: the provider prints the page and waits up to `approval_timeout`, and never confirms; keeping or dropping it is at once.
- `github_host` names a GitHub Enterprise Server instead of github.com: that server's Actions tokens (issuer `https://<host>/_services/token`) are verified against its published keys, which Unrent fetches only from a public address; such a link takes the same passkey step for `manage`.
- `scopes`: Adding `manage` waits for an org admin's passkey in the console (the provider waits up to `approval_timeout` and never confirms); removing it does not.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_ci_link.example cil_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_ci_link.example
  identity = {
    id = "…"
  }
}
```
