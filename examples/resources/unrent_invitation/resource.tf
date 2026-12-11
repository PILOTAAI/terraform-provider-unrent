# Created pending: an admin confirms it with their passkey in the console, then the invitation is mailed
# (a single-use link valid for 7 days). Once they join, manage their role with unrent_member.
resource "unrent_invitation" "grace" {
  email = "grace@example.com"
  role  = "developer"
}
