variable "environment" {
  description = "The Unrent environment the app runs in, e.g. production."
  type        = string

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,30}$", var.environment))
    error_message = "environment: 2–31 lower-case letters, digits or hyphens, starting with a letter (e.g. production)."
  }
}

variable "name" {
  description = "The service's name (lowercase letters, digits and hyphens)."
  type        = string

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,40}$", var.name))
    error_message = "name: 2–41 lower-case letters, digits or hyphens, starting with a letter."
  }
}

variable "server_id" {
  description = "The server (agt_…) the service and its database run on (data source unrent_servers)."
  type        = string

  validation {
    condition     = can(regex("^agt_[0-9a-z]{16,32}$", var.server_id))
    error_message = "server_id: a server id (agt_…, see the unrent_servers data source)."
  }
}

variable "image" {
  description = "The image to run. Set this or repository."
  type        = string
  default     = null

  validation {
    condition     = (var.image == null) != (var.repository == null)
    error_message = "Set exactly one of image and repository."
  }

  validation {
    condition     = var.image == null ? true : length(var.image) >= 1 && length(var.image) <= 512
    error_message = "image: 1 to 512 characters."
  }
}

variable "repository" {
  description = "Build from a repository instead of running an image: the `repository` object of unrent_service (type, installation_id, repo_id, branch, root_dir, …)."
  type        = any
  default     = null
}

variable "port" {
  description = "The port the container listens on."
  type        = number

  validation {
    condition     = var.port == floor(var.port) && var.port >= 1 && var.port <= 65535
    error_message = "port: a whole number from 1 to 65535."
  }
}

variable "health_check_path" {
  description = "An HTTP path that answers 2xx when the app is healthy; null checks the TCP port."
  type        = string
  default     = null

  validation {
    condition     = var.health_check_path == null ? true : can(regex("^/[A-Za-z0-9._~/?=&%-]{0,200}$", var.health_check_path))
    error_message = "health_check_path: a path starting with / (letters, digits and ._~/?=&%-, up to 201 characters)."
  }
}

variable "memory_mb" {
  description = "Memory limit per container in MB; null keeps the platform default."
  type        = number
  default     = null

  validation {
    condition     = var.memory_mb == null ? true : var.memory_mb == floor(var.memory_mb) && var.memory_mb >= 64 && var.memory_mb <= 262144
    error_message = "memory_mb: a whole number of MiB from 64 to 262144."
  }
}

variable "replicas" {
  description = "Containers to run; null keeps one."
  type        = number
  default     = null

  validation {
    condition     = var.replicas == null ? true : var.replicas == floor(var.replicas) && var.replicas >= 1 && var.replicas <= 20
    error_message = "replicas: a whole number from 1 to 20."
  }
}

variable "domains" {
  description = "Hostnames to serve the app on. Each one's DNS records are in the domain_records output."
  type        = list(string)
  default     = []

  validation {
    condition     = alltrue([for d in var.domains : can(regex("^(\\*\\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z]{2,63}$", d))]) && length(distinct(var.domains)) == length(var.domains)
    error_message = "domains: distinct lower-case domain names such as app.example.com, or *.example.com."
  }
}

variable "www" {
  description = "Also serve www.<host> (redirected to the host) for each domain."
  type        = bool
  default     = false
}

variable "variables" {
  description = "Plain environment variables of the service (Terraform owns these keys only; a database link's and the console's are left alone)."
  type        = map(string)
  default     = {}
}

variable "secrets" {
  description = "Secret variables. Sealed to the service's server on this machine, never in the plan or the state. Change secrets_version to send new values."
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

variable "database" {
  description = "A database on the same server, linked to the service (its connection variables, e.g. DATABASE_URL, are set on the service). null for none. Dropping it waits for an approver's passkey."
  type = object({
    name       = optional(string)
    engine     = optional(string, "postgres")
    version    = optional(string)
    storage_id = optional(string)
    memory_mb  = optional(number)
  })
  default = null

  validation {
    condition     = var.database == null ? true : contains(["postgres", "mysql", "mariadb", "valkey", "redis", "clickhouse", "meilisearch", "opensearch", "nats", "rabbitmq", "mongodb", "documentdb", "postgres-supabase"], var.database.engine)
    error_message = "database.engine: one of postgres, mysql, mariadb, valkey, redis, clickhouse, meilisearch, opensearch, nats, rabbitmq, mongodb, documentdb, postgres-supabase."
  }

  validation {
    condition     = var.database == null ? true : var.database.name == null ? true : can(regex("^[a-z][a-z0-9_]{0,62}$", var.database.name))
    error_message = "database.name: lower-case letters, digits and _, starting with a letter (no hyphen)."
  }

  validation {
    condition     = var.database == null ? true : var.database.memory_mb == null ? true : var.database.memory_mb == floor(var.database.memory_mb) && var.database.memory_mb >= 256 && var.database.memory_mb <= 262144
    error_message = "database.memory_mb: a whole number of MiB from 256 to 262144."
  }
}
