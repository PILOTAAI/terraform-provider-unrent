# The organisation's own job-signing key. On a machine you control: `unrent-signer keygen --key acme-1.key` prints the
# key id and PUBLIC key (the private key never leaves that machine). Apply once with active = false, put client_key in
# the signer's control_plane_keys, start the signer, then set active = true: every server switches with a passkey.
resource "unrent_byok_signer" "this" {
  url        = "https://signer.acme.example"
  key_id     = "acme-1"
  public_key = "dGhpcy1pcy1hLXB1YmxpYy1rZXktZXhhbXBsZS0wMDA"
  active     = true
}

output "unrent_signer_control_plane_key" {
  value = unrent_byok_signer.this.client_key
}
