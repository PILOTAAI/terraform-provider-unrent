---
page_title: "unrent_source_connection Data Source - unrent"
subcategory: ""
description: |-
  One connected Git provider, found by `id`, `git_provider` and/or `label` (exactly one must match): GitLab.com (`gitlab.com`), Bitbucket Cloud (`bitbucket.org`), an organisation's own instance (`scn_…`), or an installation of the GitHub App (git_provider `github`, label: the GitHub account it is installed on).
---

# unrent_source_connection (Data Source)

One connected Git provider, found by `id`, `git_provider` and/or `label` (exactly one must match): GitLab.com (`gitlab.com`), Bitbucket Cloud (`bitbucket.org`), an organisation's own instance (`scn_…`), or an installation of the GitHub App (git_provider `github`, label: the GitHub account it is installed on). Its `id` is a repository service's `repository.connection`; a GitHub installation's `installation_id` its `repository.installation_id`. Connecting a provider or installing the app is done in the console (Settings → Git providers).

## Example Usage

```terraform
# GitLab.com, as connected under Settings → Git providers: its id is a repository service's connection.
data "unrent_source_connection" "gitlab" {
  id = "gitlab.com"
}

# The GitHub App's installation on an account: its installation_id is a GitHub repository service's.
data "unrent_source_connection" "github" {
  git_provider = "github"
  label        = "acme"
}

output "github_installation" {
  value = data.unrent_source_connection.github.installation_id
}
```

## Schema

### Optional

- `git_provider` (String) github, gitlab, bitbucket, gitea, ghes, bitbucket-dc, …
- `id` (String) `gitlab.com`, `bitbucket.org`, `scn_…`, or `github/<installation id>`.
- `label` (String) The connection's name in the console; for GitHub, the account the app is installed on.

### Read-Only

- `account_login` (String) The account the token's member linked to it (null: none).
- `configured` (Bool) Usable now (a platform provider can be unconfigured on a self-hosted control plane).
- `installation_id` (Number) GitHub: the installation id (null for other providers).
- `platform` (Bool) A provider Unrent connects for every organisation (GitHub, GitLab.com, Bitbucket Cloud).
- `suspended` (Bool) GitHub: the installation is suspended.
- `used_by` (List[String]) The services (`<environment>/<name>`) that build from it.
- `web` (String) The provider's web address.
