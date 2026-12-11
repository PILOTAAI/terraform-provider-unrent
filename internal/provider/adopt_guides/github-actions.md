---
page_title: "GitHub Actions: plan and apply with OIDC, no stored secret"
subcategory: "Guides"
description: |-
  Run OpenTofu or Terraform from a GitHub Actions workflow through a CI link: the job's OIDC token is exchanged for a ten-minute Unrent token bound to one environment.
---

# GitHub Actions: plan and apply with OIDC, no stored secret

A workflow does not need an Unrent token in its secrets. GitHub gives every job an OIDC token that says which
repository, ref and GitHub environment it runs for; Unrent exchanges it for a ten-minute token bound to **one** Unrent
environment, through a **CI link** you create once. The provider does the exchange itself (the `github_actions`
block) and renews the token when it expires during a long apply.

## 1. Link the repository (once)

A CI link names the repository (by its numeric id, so a renamed or re-created repository does not inherit it), the
Unrent environment, the refs that may use it (e.g. `refs/heads/main`), optionally the GitHub environments, and the
scopes its tokens get: `read`, `deploy`, `operate` and `manage`. Plans need `read`; an apply that changes
configuration (a service's spec, its variables, a domain) needs `manage`. Without `manage` the provider warns at
configure time, plans work, and every change is refused with `insufficient_scope`.

**`manage` waits for an admin's passkey.** That scope lets every run of the workflow change configuration without a
person at the keyboard, so no token may grant it alone. Creating a link with `manage`, or adding `manage` to one,
from `unrent_ci_link` (or the API) only asks: the API answers `202 passkey_required` with a page in the console
(`…/settings/ci/cmr_…`) where an org admin confirms it with **their own** passkey, and the link is made or changed only
then. The provider prints that page and waits up to `approval_timeout`; it never confirms. If nobody confirms in time,
the apply fails with the page, and the next apply waits for the same request. The console's own **Settings → CI**
asks for the same passkey step-up. Dropping `manage` is at once. Even so, a `manage` link is a standing grant: give it
only to the environment and the refs that need it, and require a GitHub environment with reviewers
(`github_environments`).

A link without `manage`, from a configuration you run with a personal token (an org admin's, with `read` and `manage`):

```terraform
resource "unrent_ci_link" "web_staging" {
  repository_id       = "123456789" # gh api repos/acme/web --jq .id
  repository          = "acme/web"  # for people; never matched on
  environment         = "staging"
  refs                = ["refs/heads/main"]
  github_environments = ["staging"]
  scopes              = ["read", "deploy"] # plans, and deployments; changes to configuration are refused
}
```

A link that may apply configuration. The apply that creates it waits until an org admin confirms the grant with their
passkey in the console:

```terraform
resource "unrent_ci_link" "web_production" {
  repository_id       = "123456789"
  repository          = "acme/web"
  environment         = "production"
  refs                = ["refs/heads/main"]
  github_environments = ["production"]               # GitHub's own reviewers approve the job first
  scopes              = ["read", "deploy", "manage"] # manage: held for an admin's passkey
}
```

A link made in the console can be adopted with an `import` block (`id = "cil_…"`, from **Settings → CI**) and kept as
it is.

Changing `refs`, `github_environments` or `scopes` takes effect at once, also for tokens already issued; changing
`repository_id` or `environment` replaces the link. This is the one bootstrap step: after it, CI holds no Unrent
secret.

### GitHub Enterprise Server

A repository on your own GitHub Enterprise Server is linked the same way, with `github_host` naming the server:

```terraform
resource "unrent_ci_link" "web_ghes" {
  github_host   = "ghe.example.com"
  repository_id = "4242" # gh api repos/acme/web --hostname ghe.example.com --jq .id
  repository    = "acme/web"
  environment   = "production"
  refs          = ["refs/heads/main"]
}
```

The server's Actions tokens carry the issuer `https://ghe.example.com/_services/token`. Unrent verifies them against
the keys at `https://ghe.example.com/_services/token/.well-known/jwks`, and fetches those keys only once a link names
the host. It fetches them over HTTPS on port 443, only when the host resolves to public addresses, and never follows
a redirect. A server on a private network is reached through your Cloudflare Tunnel hostname. Repository ids are per
server, so repository 4242 on your server never matches repository 4242 on github.com. The workflow below runs
unchanged on a GHES runner: the job's token comes from the runner, whatever server it belongs to. Changing
`github_host` replaces the link. `manage` on a GHES link waits for an admin's passkey exactly as above: the request
names the server and the repository on it, so the passkey confirms that server's repository and no other.

## 2. The workflow

`.github/workflows/infra.yml`:

```yaml
name: infra
on:
  push:
    branches: [main] # a ref the CI link lists

permissions:
  contents: read
  id-token: write # the OIDC token Unrent exchanges; nothing else is stored

jobs:
  tofu:
    runs-on: ubuntu-latest
    environment: production # optional: a GitHub environment the CI link requires
    steps:
      - uses: actions/checkout@v4
      - uses: opentofu/setup-opentofu@v1
        with:
          tofu_version: 1.11.2
      - run: tofu init -input=false
      - run: tofu plan -input=false -out=plan.tfplan
      - run: tofu apply -input=false plan.tfplan
```

The provider block:

```terraform
provider "unrent" {
  org = "org_…" # your organisation's id, as in the console's address (app.unrent.dev/org_…)

  github_actions {
    environment = "production" # the environment the CI link is for
  }
}
```

Pin the actions to a commit in your own workflows. With Terraform instead of OpenTofu, use `hashicorp/setup-terraform`
and the `terraform` commands; the provider block is the same.

## What the CI token can and cannot do

- It reaches **one** environment: its services, databases, domains, variables and protection. Organisation-wide
  objects (projects, members, registries, storage targets, notification channels) are refused; manage those from a
  run with a personal token, or with a second configuration.
- It acts with the developer role, as the member who made the link, and the API refuses whatever the console refuses
  for that role. It has only the link's scopes: without `manage`, every change is refused.
- It never approves anything. A change that needs a passkey (a destroy, a policy job, a production tier) prints one
  approval page for the run and waits up to `approval_timeout`; an approver signs it on their phone and the job
  continues. If nobody does, that resource fails, named in the error; the rest of the run proceeds as Terraform orders it.
- Writes from the workflow are recorded in the audit log with the provider and engine versions (its User-Agent), and
  the console shows **Managed by Terraform** on the objects it changed.

## Pull requests

A link lists branch and tag refs only (`refs/heads/…`, `refs/tags/…`, a trailing `*` for a prefix). A `pull_request`
run's token names `refs/pull/<n>/merge`, so the exchange is refused for every pull request, from a fork or not: no
pull request can plan or apply through the link. Plan on a push to a branch the link lists instead (for example a
`staging` branch linked to the staging environment).
