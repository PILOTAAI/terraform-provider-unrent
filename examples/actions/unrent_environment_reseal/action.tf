# Terraform 1.14 or later, after cloning production into staging: re-seal the clone's secrets to its own key.
# Always held for approval (one approver, two from a production-tier source). OpenTofu: unrent reseal staging
action "unrent_environment_reseal" "staging" {
  config {
    environment = "staging"
    from        = "production"
    names       = ["web/STRIPE_KEY", "@env/SENTRY_DSN"]
  }
}
