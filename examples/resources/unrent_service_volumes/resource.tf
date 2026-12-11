resource "unrent_volume" "files" {
  environment    = "production"
  name           = "files"
  server_id      = "agt_0000000000000000"
  storage_id     = "offsite"
  interval_hours = 6
}

resource "unrent_service_volumes" "web" {
  environment = "production"
  service     = "web"

  mounts = [{
    volume = unrent_volume.files.name
    path   = "/var/lib/app"
  }]
}
