variable "binding" {
  description = "Selected database member and independently approved provider capacity in GB."
  type = object({
    volume_id  = string
    server_id  = string
    location   = string
    env        = string
    database   = string
    minimum_gb = number
  })
  validation {
    condition = (
      can(regex("^[1-9][0-9]{0,15}$", var.binding.volume_id)) &&
      can(regex("^[1-9][0-9]{0,15}$", var.binding.server_id)) &&
      can(regex("^[a-z0-9]+(-[a-z0-9]+)*$", var.binding.location)) &&
      can(regex("^[a-z][a-z0-9-]{1,30}$", var.binding.env)) &&
      can(regex("^[a-z][a-z0-9_]{0,62}$", var.binding.database)) &&
      var.binding.minimum_gb >= 10 && var.binding.minimum_gb <= 10000 &&
      floor(var.binding.minimum_gb) == var.binding.minimum_gb
    )
    error_message = "Use an exact Hetzner database attachment and whole-GB capacity between 10 and 10000."
  }
}
