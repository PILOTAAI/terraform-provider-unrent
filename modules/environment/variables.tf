variable "name" {
  description = "The environment's name, its id on every server (lowercase letters, digits and hyphens)."
  type        = string

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,30}$", var.name))
    error_message = "name: 2–31 lower-case letters, digits or hyphens, starting with a letter (e.g. production)."
  }
}

variable "project_id" {
  description = "The project (prj_…) it belongs to; null for the default project."
  type        = string
  default     = null

  validation {
    condition     = var.project_id == null ? true : can(regex("^prj_[0-9a-z]{7,32}$", var.project_id))
    error_message = "project_id: a project id (prj_…)."
  }
}

variable "tier" {
  description = "production, staging or development. Creating with, or changing to or from, production waits for an admin's passkey in the console."
  type        = string
  default     = "development"

  validation {
    condition     = contains(["production", "staging", "development"], var.tier)
    error_message = "tier: production, staging or development."
  }
}

variable "label" {
  description = "What the console shows instead of the name."
  type        = string
  default     = null

  validation {
    condition     = var.label == null ? true : length(var.label) >= 1 && length(var.label) <= 40
    error_message = "label: 1 to 40 characters."
  }
}

variable "colour" {
  description = "The console's colour for the environment."
  type        = string
  default     = null
}

variable "description" {
  description = "A line about the environment."
  type        = string
  default     = null

  validation {
    condition     = var.description == null ? true : length(var.description) <= 300
    error_message = "description: at most 300 characters."
  }
}

variable "approvals" {
  description = "Approver passkeys a deploy, config change or rollback needs here (0, 1 or 2). Changing it is a policy job approvers sign."
  type        = number
  default     = null

  validation {
    condition     = var.approvals == null ? true : contains([0, 1, 2], var.approvals)
    error_message = "approvals: 0, 1 or 2."
  }
}

variable "clone_from" {
  description = "Create it as a clone of this environment (services and plain variables, never domains or protection)."
  type        = string
  default     = null

  validation {
    condition     = var.clone_from == null ? true : can(regex("^[a-z][a-z0-9-]{1,30}$", var.clone_from))
    error_message = "clone_from: an environment name (2–31 lower-case letters, digits or hyphens)."
  }
}

variable "protection" {
  description = "Deploy protection: which refs and images may reach the environment, waits and freezes. null leaves it unmanaged. Each change is a policy job an approver signs."
  type = object({
    branches              = optional(list(string))
    tags                  = optional(list(string))
    semver                = optional(string)
    images                = optional(string)
    checks                = optional(string)
    promote_from          = optional(list(string))
    wait_timer_minutes    = optional(number)
    bypass_approvals      = optional(number)
    prevent_self_approval = optional(bool)
    freeze = optional(list(object({
      start_cron = string
      end_cron   = string
      timezone   = optional(string)
    })), [])
  })
  default = null
}

variable "variables" {
  description = "Plain variables of the environment's layer (a service's own variable wins)."
  type        = map(string)
  default     = {}
}

variable "secrets" {
  description = "Secret variables of the environment's layer, sealed on this machine to the environment's key; never in the plan or the state. Change secrets_version to send new values."
  type        = map(string)
  default     = {}
  sensitive   = true
  ephemeral   = true

  validation {
    condition     = length(var.secrets) == 0 || var.secrets_version != null
    error_message = "secrets are sent only with a secrets_version: set secrets_version (any string; change it to send new values)."
  }
}

variable "secrets_version" {
  description = "Any string; change it to re-send `secrets`. Leave null when there are no secrets."
  type        = string
  default     = null
}

variable "references" {
  description = "Variables read from a secret manager at start (ref+vault://…, see unrent_secret_source)."
  type        = map(string)
  default     = {}
}
