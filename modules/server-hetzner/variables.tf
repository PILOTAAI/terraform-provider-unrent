variable "name" {
  description = "The server's hostname label (lowercase letters, digits and dashes). Changing it is a new server."
  type        = string

  validation {
    condition     = can(regex("^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$", var.name))
    error_message = "name: a hostname label of lower-case letters, digits and dashes (1–63, not ending in a dash)."
  }
}

variable "connection_id" {
  description = "An existing Hetzner unrent_cloud_connection (pcn_…) to create the server through. null creates one from api_key."
  type        = string
  default     = null

  validation {
    condition     = var.connection_id == null ? true : can(regex("^pcn_[0-9a-f]{20}$", var.connection_id))
    error_message = "connection_id: a cloud connection id (pcn_…)."
  }
}

variable "connection_name" {
  description = "The name of the connection created here (Settings → Providers in the console)."
  type        = string
  default     = "Hetzner"

  validation {
    condition     = can(regex("^[\\p{L}\\p{N} ._-]{1,64}$", var.connection_name))
    error_message = "connection_name: 1 to 64 letters, digits, spaces, dots, dashes or underscores."
  }
}

variable "api_key" {
  description = "A Hetzner Cloud API token (read and write) for the connection created here. Write-only: sent once, checked against Hetzner, kept by Unrent only encrypted, never in the plan or the state. Unused with connection_id."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true

  validation {
    condition     = var.connection_id != null || var.api_key != null
    error_message = "api_key: set it (a Hetzner Cloud API token) when connection_id is null; the module creates the connection from it."
  }
}

variable "api_key_version" {
  description = "Change it to connect with a new key: that is a new connection, and so new servers."
  type        = string
  default     = "1"
}

variable "location" {
  description = "The Hetzner location, e.g. fsn1, nbg1, hel1, ash or hil. Checked against Hetzner's live list at plan time. Changing it is a new server."
  type        = string
  default     = "fsn1"
}

variable "server_type" {
  description = "The Hetzner server type, e.g. cx23. The plan shows its monthly price. Resize an existing server in the console (passkey-approved), then set the new type here."
  type        = string
  default     = "cx23"
}

variable "image" {
  description = "The image, e.g. ubuntu-24.04. Changing it is a new server."
  type        = string
  default     = "ubuntu-24.04"
}

variable "ssh_public_key" {
  description = "An OpenSSH public key line to install when the server is created (Unrent never sets a password)."
  type        = string
  default     = null
}

variable "ssh" {
  description = "SSH when it is created: off, from (the addresses in ssh_from; needs ssh_public_key) or tailscale. Change it later with settings.exposure."
  type        = string
  default     = "off"

  validation {
    condition     = contains(["off", "from", "tailscale"], var.ssh)
    error_message = "ssh: off, from or tailscale."
  }

  validation {
    condition     = var.ssh != "from" || var.ssh_public_key != null
    error_message = "ssh_public_key is required when ssh is set to from."
  }
}

variable "ssh_from" {
  description = "With ssh = \"from\": up to 10 addresses or CIDRs."
  type        = list(string)
  default     = null

  validation {
    condition     = var.ssh_from == null ? true : var.ssh == "from" && length(var.ssh_from) >= 1 && length(var.ssh_from) <= 10
    error_message = "ssh_from requires 1 to 10 addresses or CIDRs when ssh is set to from."
  }
}

variable "web" {
  description = "Ports 80 and 443 when it is created: public (always open), on_demand (open only while a service needs them) or closed (served through a tunnel)."
  type        = string
  default     = "public"

  validation {
    condition     = contains(["public", "on_demand", "closed"], var.web)
    error_message = "web: public, on_demand or closed."
  }
}

variable "settings" {
  description = "The server's settings (unrent_server_settings): the capability ceiling, isolation, the Locked down profile, hardening and TPM key protection. A block left null is not managed. null manages none. Raising the ceiling, isolation, Tailscale and key protection are policy jobs approvers sign with their passkeys."
  type = object({
    mode = optional(string)
    isolation = optional(object({
      privileged_builder = bool
      app_cloud_metadata = bool
      gpu                = optional(bool)
    }))
    exposure = optional(object({
      web      = string
      ssh      = string
      ssh_from = optional(set(string))
    }))
    hardening = optional(object({
      allow_ports = set(number)
    }))
    key_protection = optional(object({
      boot_binding = string
    }))
  })
  default = null
}

variable "tailscale_auth_key" {
  description = "A Tailscale auth key, for settings.exposure.ssh = \"tailscale\": sealed on this machine to the server, never in the plan or the state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "tailscale_auth_key_version" {
  description = "Change it to join the tailnet again with a new tailscale_auth_key."
  type        = string
  default     = null
}
