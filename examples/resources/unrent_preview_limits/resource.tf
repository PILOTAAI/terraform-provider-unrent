# The organisation's previews: at most 3 open at once, each service with 1 GiB and its build with 2 GiB.
resource "unrent_preview_limits" "this" {
  max_open        = 3
  memory_mb       = 1024
  build_memory_mb = 2048
}
