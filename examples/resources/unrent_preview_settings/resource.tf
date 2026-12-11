# Each pull request against the api's branch gets a preview pr-<number>, configured like staging, which may receive
# only the Stripe test key of all its secrets.
resource "unrent_preview_settings" "api" {
  environment   = unrent_service.api.environment
  service       = unrent_service.api.name
  config_from   = "staging"
  allow_secrets = ["STRIPE_TEST_KEY"]
}
