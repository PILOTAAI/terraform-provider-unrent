data "unrent_sandbox" "task" {
  id = "sbx_0123456789abcdef0123"
}

output "sandbox_live_urls" {
  value = [for s in data.unrent_sandbox.task.services : s.url if s.live]
}
