# Make the identity where it stays (it restores backups if Unrent is gone), e.g. on an offline machine:
#   age-keygen -o unrent-recovery.key    # prints "Public key: age1…"
# Only that public key goes here; never the AGE-SECRET-KEY line.
# A policy job on every server: the apply waits until approvers approve it with their passkeys.
resource "unrent_backup_encryption" "this" {
  recipient = "age1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq"
  kit_saved = true
}
