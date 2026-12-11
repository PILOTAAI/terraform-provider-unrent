# Whoever requests a job cannot approve it. Each server's policy job waits for another approver's passkey.
resource "unrent_policy" "this" {
  two_person = true
}
