data "unrent_release_activations" "release" {
  deployment_id = "dep_0123456789abcdef0123"
}

output "release_activations" {
  value = jsondecode(data.unrent_release_activations.release.activations_json)
}

output "release_intent" {
  value = data.unrent_release_activations.release.intent_json == null ? null : jsondecode(data.unrent_release_activations.release.intent_json)
}

output "release_decisions" {
  value = jsondecode(data.unrent_release_activations.release.decisions_json)
}
