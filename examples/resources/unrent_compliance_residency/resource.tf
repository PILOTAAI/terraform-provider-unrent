# Personal data stays in the EU; our own vault in Frankfurt is allowed although its zone cannot be proven. Each server
# applies the policy only once approvers sign it with their passkeys.
resource "unrent_compliance_residency" "this" {
  zones = ["eu"]
  exceptions = [{
    host = "vault.internal.example.com"
    zone = "eu"
    note = "Our own rack in Frankfurt"
  }]
}
