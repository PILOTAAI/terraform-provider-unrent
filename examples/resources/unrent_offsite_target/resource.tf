variable "storage_box_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

# The server must hold the backup recipient first (unrent_backup_encryption): add it to depends_on.

# An SFTP destination with a key the server makes: add public_key to the account's authorized_keys.
resource "unrent_offsite_target" "box" {
  server_id = "agt_0123456789abcdefgh"
  target_id = "box"
  protocol  = "sftp"
  host      = "u123456.your-storagebox.de"
  port      = 23
  path      = "backups"
  user      = "u123456"
  host_key  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIICf9svRenC/PLKIL9nk6K/pxQgoiFC41wTNvoIncOxs"
}

# A WebDAV destination: the password is sealed on this machine to the server. Every change is a policy job (passkey).
resource "unrent_offsite_target" "dav" {
  server_id           = "agt_0123456789abcdefgh"
  target_id           = "dav"
  protocol            = "webdav"
  url                 = "https://u123456.your-storagebox.de/backups"
  user                = "u123456"
  password_wo         = var.storage_box_password
  credentials_version = "1"
}

output "box_public_key" {
  value = unrent_offsite_target.box.public_key
}
