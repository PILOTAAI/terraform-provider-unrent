data "unrent_members" "all" {}

output "approvers" {
  value = [for m in data.unrent_members.all.members : m.email if m.approver]
}
