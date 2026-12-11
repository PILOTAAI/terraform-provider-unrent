resource "unrent_release_rehearsal" "candidate" {
  environment   = "staging"
  deployment_id = "dep_0123456789abcdef0123"
  platform      = "linux/amd64"
  target_agent  = "agt_0123456789abcdef"
  request_id    = "release-rehearsal-2026-12-04"
}
