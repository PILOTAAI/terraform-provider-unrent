data "unrent_member_access" "ada" {
  user_id = "usr_0123456789abcdefghij"
}

# A lost laptop: this organisation stops accepting that passkey (sign-in, its sessions, approvals). Revoking and
# restoring (destroy) each wait for an admin's passkey in the console. The passkey itself is never deleted.
resource "unrent_passkey_revocation" "ada_laptop" {
  user_id       = data.unrent_member_access.ada.user_id
  credential_id = data.unrent_member_access.ada.passkeys[0].id
  reason        = "Laptop reported lost"
}
