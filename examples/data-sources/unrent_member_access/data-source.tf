# Whether a member is restricted, their grants in force, and their passkeys.
data "unrent_member_access" "contractor" {
  user_id = "usr_abcdefghij0123456789"
}

output "contractor_grants" {
  value = [for g in data.unrent_member_access.contractor.grants : "${g.scope_kind} ${g.scope}: ${g.role} until ${coalesce(g.expires_at, "revoked")}"]
}
