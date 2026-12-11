variable "region" {
  description = "Approved AWS region of the enrolled database host."
  type        = string
  validation {
    condition     = can(regex("^[a-z]{2}(-[a-z]+)+-[0-9]+$", var.region))
    error_message = "Use an AWS region name."
  }
}

variable "availability_zone" {
  description = "Approved availability zone of the enrolled database host."
  type        = string
}

variable "instance_id" {
  description = "Exact EC2 instance ID of the enrolled database host."
  type        = string
  validation {
    condition     = can(regex("^i-([0-9a-f]{8}|[0-9a-f]{17})$", var.instance_id))
    error_message = "Use an EC2 instance ID."
  }
}

variable "device_name" {
  description = "Dedicated EC2 data attachment name. Inside the guest, identify the disk by EBS volume ID."
  type        = string
  default     = "/dev/sdf"
  validation {
    condition     = can(regex("^/dev/sd[f-p]$", var.device_name))
    error_message = "Choose a dedicated data attachment from /dev/sdf through /dev/sdp."
  }
}

variable "size_gib" {
  description = "Desired volume size in GiB. Expansion is grow-only."
  type        = number
  validation {
    condition     = var.size_gib >= 16 && var.size_gib <= 16384 && floor(var.size_gib) == var.size_gib
    error_message = "Size must be a whole number between 16 and 16384 GiB."
  }
}

variable "expected_volume_id" {
  description = "The recorded module volume ID, required on subsequent plans. Omit only for initial creation."
  type        = string
  default     = null
  validation {
    condition     = var.expected_volume_id == null ? true : can(regex("^vol-([0-9a-f]{8}|[0-9a-f]{17})$", var.expected_volume_id))
    error_message = "Use an EBS volume ID."
  }
}

variable "database_growth_ref" {
  description = "Optional environment/database identity to opt this exact attached volume into Unrent-reviewed native growth."
  type        = string
  default     = null
  validation {
    condition     = var.database_growth_ref == null ? true : can(regex("^[a-z][a-z0-9-]{1,30}/[a-z][a-z0-9_]{0,62}$", var.database_growth_ref))
    error_message = "Use a database reference in the form environment/database."
  }
}
