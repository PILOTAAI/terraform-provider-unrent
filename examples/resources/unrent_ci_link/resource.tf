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
