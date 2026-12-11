variable "bucket_name" {
  description = "Globally unique name for a new general-purpose AWS S3 bucket."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,61}[a-z0-9]$", var.bucket_name)) && !startswith(var.bucket_name, "xn--") && !startswith(var.bucket_name, "sthree-") && !startswith(var.bucket_name, "amzn-s3-demo-") && !can(regex("(-s3alias|--ol-s3|--x-s3|--table-s3|-an)$", var.bucket_name))
    error_message = "Use a 3–63 character general-purpose S3 bucket name with lowercase letters, digits and hyphens."
  }
}

variable "region" {
  description = "AWS region for the S3 bucket and the Secrets Manager secrets."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^[a-z]{2}(-[a-z0-9]+)+-[1-9][0-9]*$", var.region))
    error_message = "Supply an AWS region name."
  }
}

variable "cloudformation_role_arn" {
  description = "ARN of the customer-owned CloudFormation service role restricted to this backup deployment."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^arn:aws(-[a-z0-9-]+)?:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]+$", var.cloudformation_role_arn))
    error_message = "Supply the AWS IAM CloudFormation service role ARN."
  }
}

variable "server_ids" {
  description = "Enrolled Unrent servers that need independently revocable access to the same archive."
  type        = set(string)
  nullable    = false
  validation {
    condition     = length(var.server_ids) >= 1 && length(var.server_ids) <= 16 && alltrue([for id in var.server_ids : can(regex("^agt_[a-z0-9]{16,32}$", id))])
    error_message = "Supply 1–16 enrolled Unrent server IDs."
  }
}

variable "credential_generations" {
  description = "Optional per-server credential generation. Increase a server's generation to provision a new key and verify it before retiring the old one."
  type        = map(number)
  nullable    = false
  default     = {}

  validation {
    condition = (
      length(setsubtract(toset(keys(var.credential_generations)), var.server_ids)) == 0 &&
      alltrue([for generation in values(var.credential_generations) :
        try(generation >= 0 && generation <= 999999 && generation == floor(generation), false)
      ])
    )
    error_message = "Use enrolled server IDs with integer credential generations from 0 through 999999."
  }
}
