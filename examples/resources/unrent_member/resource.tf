# Someone who already joined (unrent_invitation, or SSO). Every change waits for an admin's passkey in the console:
# the apply prints the page and waits (approval_timeout), and never confirms it itself.
resource "unrent_member" "ada" {
  user_id  = "usr_0123456789abcdefghij"
  role     = "admin"
  approver = true # they need a registered passkey first

  # Destroying this resource removes them from the organisation.
  lifecycle {
    prevent_destroy = true
  }
}

# Suspended: signed out and refused everywhere until status = "active" again; role, project roles and tokens are kept.
resource "unrent_member" "suspended_contractor" {
  user_id = "usr_klmnopqrst0123456789"
  status  = "suspended"
  reason  = "Contract paused until March"
}

# Restricted: sees and does nothing beyond their project roles and unrent_access_grant (docs/members.md §3).
# Restricting applies at once; lifting it waits for an admin's passkey.
resource "unrent_member" "auditor" {
  user_id    = "usr_9876543210abcdefghij"
  role       = "viewer"
  restricted = true
}
