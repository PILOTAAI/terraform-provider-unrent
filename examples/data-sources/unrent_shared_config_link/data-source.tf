data "unrent_shared_config_link" "billing" {
  environment    = "production"
  service        = "web"
  group_id       = "cfggrp_0123456789abcdef0123456789abcdef"
  entry          = "PAYMENTS_TOKEN"
  alias          = "API_TOKEN"
  pinned_version = 4
}
