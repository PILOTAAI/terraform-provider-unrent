# A contractor who sees only what they are granted (docs/members.md §3–§4).
resource "unrent_member" "contractor" {
  user_id    = "usr_abcdefghij0123456789"
  role       = "developer"
  restricted = true
}

# Developer in staging, may set secrets there but never read them, until the end of March. Creating a grant waits for
# an admin's passkey in the console; destroying it revokes it at once.
resource "unrent_access_grant" "contractor_staging" {
  user_id    = unrent_member.contractor.user_id
  scope_kind = "environment"
  scope      = "staging"
  role       = "developer"
  secrets    = "write" # none, write or reveal
  expires_at = "2027-03-31T23:59:59Z"
  reason     = "Checkout redesign"
}

# Read-only on one production service.
resource "unrent_access_grant" "contractor_web_logs" {
  user_id    = unrent_member.contractor.user_id
  scope_kind = "service"
  scope      = "production/web"
  role       = "viewer"
}
