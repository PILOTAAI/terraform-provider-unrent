variable "org_id" {
  type        = string
  description = "Unrent organisation that owns these networks."
  validation {
    condition     = can(regex("^org_[a-z0-9]{12,32}$", var.org_id))
    error_message = "Supply a full Unrent organisation ID."
  }
}

variable "connection_id" {
  type        = string
  description = "Unrent connection intent for the two Azure sites."
  validation {
    condition     = can(regex("^cni_[0-9a-f]{20}$", var.connection_id))
    error_message = "Supply a full Unrent connection intent ID."
  }
}

variable "database_port" {
  type        = number
  description = "The sole TCP port permitted between the two networks."
  validation {
    condition     = var.database_port >= 1 && var.database_port <= 65535 && var.database_port == floor(var.database_port)
    error_message = "Supply one TCP port between 1 and 65535."
  }
}

variable "sites" {
  description = "Existing resource groups in one subscription and the dedicated IPv4 ranges and planned static database NIC addresses."
  type = object({
    source = object({ resource_group = string, region = string, cidr = string, ip = string })
    target = object({ resource_group = string, region = string, cidr = string, ip = string })
  })
  validation {
    condition = try(alltrue([
      for site in [var.sites.source, var.sites.target] :
      can(regex("^[A-Za-z0-9_()-][A-Za-z0-9_.()-]{0,88}[A-Za-z0-9_()-]$|^[A-Za-z0-9_()-]$", site.resource_group)) &&
      can(regex("^[a-z][a-z0-9]{1,39}$", site.region)) &&
      can(regex("/(1[6-9]|2[0-9])$", site.cidr)) &&
      cidrhost(site.cidr, 0) == split("/", site.cidr)[0] &&
      can(cidrnetmask(site.cidr)) &&
      can(regex("^(10\\.|172\\.(1[6-9]|2[0-9]|3[01])\\.|192\\.168\\.)", site.cidr)) &&
      cidrhost("${site.ip}/32", 0) == site.ip &&
      cidrhost("${site.ip}/${split("/", site.cidr)[1]}", 0) == cidrhost(site.cidr, 0) &&
      !contains([for index in [0, 1, 2, 3, -1] : cidrhost(site.cidr, index)], site.ip)
      ]) && alltrue([
      for pair in [[var.sites.source, var.sites.target], [var.sites.target, var.sites.source]] :
      cidrhost("${split("/", pair[0].cidr)[0]}/${split("/", pair[1].cidr)[1]}", 0) != cidrhost(pair[1].cidr, 0)
    ]), false)
    error_message = "Supply nonoverlapping canonical RFC 1918 /16 to /29 networks, canonical Azure regions and usable static endpoint addresses inside their own subnet."
  }
}
