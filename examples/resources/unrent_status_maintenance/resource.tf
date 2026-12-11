# A maintenance window on the status page: its components read as under maintenance while it runs, and subscribers
# are told when it is scheduled, starts and ends. Changing it cancels it and schedules a new one.
resource "unrent_status_maintenance" "db_upgrade" {
  title      = "Database upgrade"
  body       = "Checkout may be unavailable for up to five minutes."
  components = [unrent_status_component.web.id, unrent_status_component.api.id]
  starts_at  = "2027-01-10T02:00:00Z"
  ends_at    = "2027-01-10T03:00:00Z"
}
