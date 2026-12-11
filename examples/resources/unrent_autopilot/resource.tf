# Security updates install by themselves in staging, one server at a time, and reboots happen on Sunday at 03:00 UTC
# with nobody present: the window is signed into each server's local policy (apply waits for approvers' passkeys).
resource "unrent_autopilot" "staging" {
  environment  = "staging"
  unattended   = true
  scope        = "security"
  soak_seconds = 900
  wave_size    = 1
  reboot_window = {
    days           = ["sun"]
    start_hour     = 3
    duration_hours = 2
  }
  sign_reboot_window = true
}
