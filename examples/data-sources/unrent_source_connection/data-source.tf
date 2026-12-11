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
