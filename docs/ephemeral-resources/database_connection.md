---
page_title: "unrent_database_connection Ephemeral Resource - unrent"
subcategory: ""
description: |-
  The external connection of a database (Postgres, MySQL, MariaDB, Valkey or Redis) with external access on, for another provider to use.
---

# unrent_database_connection (Ephemeral Resource)

The external connection of a database (Postgres, MySQL, MariaDB, Valkey or Redis) with external access on, for another provider to use. It is never stored: an ephemeral resource (Terraform 1.10+, OpenTofu 1.11+) is opened on every plan and apply and is never in the plan or the state. **Each open waits for a person's passkey** (the password reveal is a destructive job, approved in the console on a one-time key this provider makes for that open; the provider never approves). The server seals the external user's password to that key, the API hands it out once to this token only (a CI token only in its own environment) and audits it (`database.connection.read`). Turn external access on in the console first (Databases → External access); the user is the dedicated `<db>_ext` user with the access chosen there, reachable only from the listed networks, over TLS.

## Example Usage

```terraform
# External access must be on for the database (console: Databases → External access). Each plan and apply asks for
# the password again and waits for an approver's passkey; nothing of it is stored in the plan or the state.
ephemeral "unrent_database_connection" "shop" {
  environment = "production"
  name        = unrent_database.shop.name
}

# Pass `url` to integrations that accept a database URL. It contains mandatory hostname and certificate
# verification plus the provider-managed short-lived CA path. For integrations configured from individual
# fields, use `ca_certificate` and require the equivalent of verify-full / VERIFY_IDENTITY.
#
# A write-only attribute is never stored:
#
# resource "unrent_service_variables" "reporting" {
#   environment = "production"
#   service     = "reporting"
#   secrets_wo  = { SHOP_DATABASE_URL = ephemeral.unrent_database_connection.shop.url }
# }
```

## Schema

### Required

- `environment` (String)
- `name` (String) The database's name.

### Read-Only

- `access` (String) `read_only` or `read_write`, as set in the console.
- `ca_certificate` (String) The PEM certificate the engine presents. The provider also writes it to a mode-0600 temporary file for the lifetime of this ephemeral resource and removes it on close.
- `database_name` (String) The database to connect to (Postgres, MySQL, MariaDB; null for Valkey and Redis).
- `engine` (String) postgres, mysql, mariadb, valkey or redis.
- `fingerprint_sha256` (String) The certificate's SHA-256 fingerprint.
- `host` (String) The server's first public address.
- `hosts` (List[String]) Every public address of the server.
- `password` (String, Sensitive) The external user's password, opened in the provider's memory.
- `port` (Number) The external port.
- `url` (String, Sensitive) A connection URL with the password and a provider-managed, short-lived CA file. Hostname and certificate verification are mandatory (`sslmode=verify-full`, `ssl-mode=VERIFY_IDENTITY`, or the equivalent for Redis).
- `user` (String) The dedicated external user (`<db>_ext`).
