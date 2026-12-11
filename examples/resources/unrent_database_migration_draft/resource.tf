resource "unrent_database_migration_draft" "orders" {
  id                = "dbm_aaaaaaaaaaaaaaaaaaaa"
  database          = "production/orders"
  target_database   = "recovery/orders"
  engine            = "postgres"
  source_site       = "site_aaaaaaaaaaaaaaaaaaaa"
  target_site       = "site_bbbbbbbbbbbbbbbbbbbb"
  residency_policy  = "dbp_cccccccccccccccccccc"
  protection_policy = "dpp_dddddddddddddddddddd"
}
