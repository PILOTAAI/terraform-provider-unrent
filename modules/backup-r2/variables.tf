variable "account_id" {
  description = "Customer Cloudflare account ID for the archive."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^[0-9a-f]{32}$", var.account_id))
    error_message = "Supply a Cloudflare account ID consisting of 32 lowercase hexadecimal digits."
  }
}

variable "bucket_name" {
  description = "Name of the private R2 bucket in the selected account and jurisdiction."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$", var.bucket_name))
    error_message = "Supply a 3–63 character R2 bucket name with lowercase letters, digits and hyphens."
  }
}

variable "jurisdiction" {
  description = "R2 jurisdiction selected at creation."
  type        = string
  nullable    = false
  validation {
    condition     = contains(["default", "eu", "us", "fedramp"], var.jurisdiction)
    error_message = "Select default, eu, us or fedramp."
  }
}

variable "server_ids" {
  description = "Enrolled servers receiving an archive target. Leave empty for the bucket-only apply."
  type        = set(string)
  nullable    = false
  default     = []
  validation {
    condition     = length(var.server_ids) <= 16 && alltrue([for id in var.server_ids : can(regex("^agt_[a-z0-9]{16,32}$", id))])
    error_message = "Supply at most 16 enrolled Unrent server IDs."
  }
}

variable "access_key_ids" {
  description = "Bucket-scoped R2 access key ID for each enrolled server."
  type        = map(string)
  nullable    = false
  default     = {}
  sensitive   = true
  ephemeral   = true
}

variable "secret_access_keys" {
  description = "Bucket-scoped R2 secret access key for each enrolled server."
  type        = map(string)
  nullable    = false
  default     = {}
  sensitive   = true
  ephemeral   = true
}

variable "credential_generations" {
  description = "Per-server credential generation. Increase a generation to verify and install replacement credentials."
  type        = map(number)
  nullable    = false
  default     = {}
  validation {
    condition = (
      length(setsubtract(toset(keys(var.credential_generations)), var.server_ids)) == 0 &&
      alltrue([for generation in values(var.credential_generations) : try(generation >= 0 && generation <= 999999 && generation == floor(generation), false)])
    )
    error_message = "Supply integer credential generations from 0 to 999999 keyed by enrolled servers."
  }
}
