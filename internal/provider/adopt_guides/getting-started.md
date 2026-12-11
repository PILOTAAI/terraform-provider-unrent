---
page_title: "Getting started: from sign-up to tofu apply in 10 minutes"
subcategory: "Guides"
description: |-
  Sign up, add a server, make a token, and deploy an app with a domain and a database from OpenTofu or Terraform.
---

# Getting started: from sign-up to `tofu apply` in 10 minutes

You need a server you can SSH into (any Linux VPS with 2 GB of memory; Ubuntu 24.04 or Debian 12 are tested most),
OpenTofu or Terraform 1.11 or later, and a passkey (Face ID, Touch ID, Windows Hello or a security key).

The first three steps happen once, in a browser, on purpose: they are the human steps Terraform never does for you
(the organisation, the first passkey, the first credential).

## 1. Sign up (2 minutes)

Open [app.unrent.dev](https://app.unrent.dev), sign up with your email, create your organisation and register your
passkey. Every destructive or policy change later waits for an approver's passkey; you are the first approver.

## 2. Add a server (3 minutes)

In **Servers → Add server**, copy the one-line install command and run it on your server as root. The agent enrols
with a one-time token and connects out to Unrent (no inbound port is opened for the control plane). The server
appears as connected within a minute.

## 3. Make a token (1 minute)

In **Settings → API tokens**, create a token with the scopes `read`, `deploy` and `manage`, and export it:

```shell
export UNRENT_TOKEN=…   # shown once; keep it in your password manager
```

In CI, use a CI link and OIDC instead, with no stored secret: see the GitHub Actions guide.

## 4. Write the configuration (2 minutes)

`main.tf`:

```terraform
terraform {
  required_providers {
    unrent = { source = "pilotaai/unrent" }
  }
}

provider "unrent" {} # reads UNRENT_TOKEN

data "unrent_servers" "all" {}

module "shop" {
  source = "git::https://github.com/PILOTAAI/terraform-provider-unrent.git//modules/app?ref=v0.5.0"

  environment       = "production"
  name              = "shop"
  server_id         = data.unrent_servers.all.servers[0].id
  image             = "ghcr.io/acme/shop:1.4.2"
  port              = 8080
  health_check_path = "/healthz"
  domains           = ["shop.example.com"]
  variables         = { LOG_LEVEL = "info" }
  database          = { version = "17" }
}

output "dns" {
  value = module.shop.domain_records
}
```

The `app` module is a service, its domains, its variables and a linked Postgres database; the `environment` module
is an environment with its protection and variables. Both are plain resources underneath: use the resources directly
when you need more (every resource's page says which fields are Terraform's and what needs approval).

## 5. Apply (2 minutes)

```shell
tofu init
tofu plan
tofu apply
```

The service is created and deployed in one step, the database is created with verified backups, and its connection
variables (`DATABASE_URL`, …) are set on the service. Create the DNS records the `dns` output lists at your DNS
provider; the domain serves with TLS once they verify. `tofu plan` is then empty.

Open the service in the console: it shows **Managed by Terraform**, and the console asks before you change it there,
because the next plan would show the change as drift and the next apply would change it back.

## What waits for a person

The provider never approves anything. A change that needs a passkey (deleting a service or dropping a database,
storage targets, protection, the approval floor of an environment, a production tier) prints one approval page for the
whole apply and waits (`approval_timeout`, 15 minutes by default) while an approver signs it with a passkey, on a phone
if they like. Try it: `tofu destroy` prints the page, and nothing is deleted until someone approves.

## Next

- Bring what you already clicked under Terraform with `import` blocks: every resource page lists its import id and
  identity.
- Run Terraform from GitHub Actions with no stored secret: the GitHub Actions guide.
- Check which tool owns which field before you adopt a service that has an `unrent.toml`: the "Who owns what" guide.
