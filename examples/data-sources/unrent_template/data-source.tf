data "unrent_template" "umami" {
  id = "umami"
}

# The variables a deploy must be given (secrets the server generates are not among them).
output "umami_required_variables" {
  value = [for v in data.unrent_template.umami.variables : v.name if v.required || (v.secret && !v.generated)]
}
