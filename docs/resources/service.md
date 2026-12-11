---
page_title: "unrent_service Resource - unrent"
subcategory: ""
description: |-
  A service: a container from a public or private image, or built from a repository (GitHub, GitLab, Bitbucket, Gitea or any SSH Git URL), on one server.
---

# unrent_service (Resource)

A service: a container from a public or private image, or built from a repository (GitHub, GitLab, Bitbucket, Gitea or any SSH Git URL), on one server. Created and deployed in one step. Changing the image redeploys it. Destroying it is a destructive job: the provider prints the approval page and waits for an approver's passkey. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
# From an image: two containers on its server, autoscaled up to four, in the strict isolation profile.
resource "unrent_service" "web" {
  environment       = "production"
  name              = "web"
  server_id         = "agt_0123456789abcdefgh"
  image             = "ghcr.io/acme/web:1.4.2"
  port              = 8080
  health_check_path = "/healthz"
  replicas          = 2
  autoscale = {
    min    = 2
    max    = 4
    cpu_up = 70
  }
  isolation = "strict"
}

# From a private registry (see unrent_registry_credential), on a GPU.
resource "unrent_service" "inference" {
  environment            = "production"
  name                   = "inference"
  server_id              = "agt_0123456789abcdefgh"
  image                  = "registry.example.com/acme/inference:2.0"
  registry_credential_id = unrent_registry_credential.acme.id
  port                   = 8000
  gpu = {
    count        = "1"
    capabilities = ["compute", "utility"]
  }
}

# Built from a GitHub repository (the GitHub App installed, and your GitHub account connected in the console),
# rebuilt only when a push touches services/api, with Railpack.
resource "unrent_service" "api" {
  environment = "production"
  name        = "api"
  server_id   = "agt_0123456789abcdefgh"
  port        = 3000
  repository = {
    type            = "github"
    installation_id = data.unrent_source_connection.github.installation_id # examples/data-sources/unrent_source_connection
    repo_id         = "98765432"
    branch          = "main"
    root_dir        = "services/api"
  }
  watch_paths = ["services/api/**"]
  builder     = "railpack"
}
```

## Schema

### Required

- `environment` (String)
- `name` (String)
- `server_id` (String) The server it runs on (`agt_…`, from `data.unrent_servers`).

### Optional

- `autoscale` (Attributes) Autoscaling on each server from its own CPU and memory samples (docs/scaling.md §3). Removed: autoscaling stops and the count stays.
  - `autoscale.cooldown_down_s` Seconds after a change before a scale-down.
  - `autoscale.cooldown_up_s` Seconds between two scale-ups.
  - `autoscale.cpu_down` Scale down when every sample is below this (and below mem_down).
  - `autoscale.cpu_up` Scale up when every sample of the window uses at least this percent of one CPU per replica.
  - `autoscale.max` 
  - `autoscale.mem_down` Percent of the memory limit below which a replica may go.
  - `autoscale.mem_up` Scale up at this percent of the memory limit.
  - `autoscale.min` 
  - `autoscale.window_s` The window every sample must agree over, in seconds.
- `build_args` (Map[String]) Build arguments: public values only (`NEXT_PUBLIC_*`, `VITE_*`, a public API URL, a publishable key), which end up in the image history. A name that looks like a secret (SECRET, PASSWORD, TOKEN, a KEY part outside a public prefix or a `_PUBLISHABLE_KEY`/`_PUBLIC_KEY` ending) is refused: such a value is a build secret (`unrent_service_build`). At most 50, one line of at most 4096 bytes each. Applies from the next build; `{}` removes them. Unset: left as it is.
- `build_memory_mb` (Number) The build's memory in MiB (256–16384), above the server's default budget of min(2 GiB, 50 % of RAM) up to its largest, 75 % of its RAM less 1 GiB: a larger value is refused, naming the largest the server gives. Applies from the next build. Unset: left as it is.
- `builder` (String) How a repository service is built: `auto` (detected, the default), `dockerfile`, `compose`, `railpack`, `static` or `cnb`. Applies from the next build.
- `gpu` (Attributes) A GPU request (docs/gpu.md); every server of the service must have the GPUs, or the plan's apply says which has none. Applies at a deployment, as `isolation` does. Removed: no GPU.
  - `gpu.capabilities` Of `gpu`, `utility` and `compute`.
  - `gpu.count` `1`–`16`, or `all`.
  - `gpu.min_vram_mb` The least memory each GPU must have, in MiB.
- `health_check_path` (String) An HTTP path that answers 2xx when the service is healthy; without one the health check is a TCP connect. A change is applied in place.
- `image` (String) An image (`ghcr.io/acme/web:1.2`, or pinned `…@sha256:…`). Changing it deploys the new image. Public images from docker.io, ghcr.io, public.ecr.aws, quay.io or registry.gitlab.com, or any image with `registry_credential_id`.
- `isolation` (String) The isolation profile: `standard` (default), `strict` or `compat` (docs/isolation.md). It applies at a deployment: an image service is deployed again with its image; a repository service takes it at its next build. Admin in a production-tier environment.
- `kind` (String) `web` (default: a port, a URL) or `worker`: a background process with no port and no URL (no default hostname, no domain), health-checked by staying up. A worker has no `port` and no `health_check_path`.
- `memory_mb` (Number) A memory limit in MiB (none when unset). A change is applied in place.
- `override_file` (Bool) Change fields an `unrent.toml` sets anyway (the API's `override_file`: audited, and shown as drift until the file applies again). Without it, a change to such a field is refused at plan time (or at apply where it cannot be checked earlier), naming the file.
- `port` (Number) The port the container listens on (required for a web service; a worker has none). A change is applied in place: a new config version, applied under the environment's approvals.
- `registry_credential_id` (String) A registry credential for a private image (`unrent_registry_credential.<name>.id`, or `rcr_…` from Settings → Registries). Changed in place.
- `release_command` (List[String]) The release command: argv (no shell), run once per deploy in the new image with the service's variables, secrets, network and volumes, before any old copy is replaced. A non-zero exit fails the deploy and the current release keeps serving.
- `release_timeout_s` (Number) How long the release command may run (10–3600 s; unset: 900).
- `replicas` (Number) Containers per server (1–20; the platform's is 1). Changed in place: a deployed service scales at once on each server, never above the server's memory. With `autoscale` it is clamped into the rule's range. Unset: left as it is.
- `repository` (Attributes) Build from a repository instead of an image. The repository and its provider are fixed; branch, directories and auto-deploy can change.
  - `repository.auto_deploy` 
  - `repository.branch` 
  - `repository.connection` gitlab, bitbucket, gitea: the Git connection (Settings → Git providers).
  - `repository.deploy_rule` Which refs deploy the service here (docs/environments-v2.md §4.1). Without it the service follows `branch` and `auto_deploy`. In a protected environment only an admin changes it, inside the protection.
  - `repository.dockerfile` 
  - `repository.installation_id` github: the GitHub App installation id.
  - `repository.repo_id` github, gitlab, bitbucket, gitea: the provider's repository id.
  - `repository.repository_connection` connection: a repository connection of the environment (`rpc_…`, Deploy → Inspect a repository). The service reuses its credential on `server_id` (that server's deploy key or sealed token: no second key or sealing).
  - `repository.root_dir` 
  - `repository.type` 
  - `repository.url` git: an SSH URL such as `git@git.example.com:team/app.git`.
- `repository_access_token_wo` (String, Sensitive, Write-only: never stored in the plan or state) bitbucket: a repository access token, sealed to the server before it is sent; never stored in the plan or state (write-only, Terraform/OpenTofu ≥ 1.11).
- `secret_files` (Map[String]) Secrets delivered as read-only files (mode 0400, the image's user) instead of in the environment: absolute path in the container → the name of one of the service's secrets (set with `unrent_service_variables`).
- `shm_size_mb` (Number) The containers' `/dev/shm` in MiB (64–4096, at most `memory_mb`; unset: Docker's 64).
- `singleton` (Bool) Exactly one copy, also during deploys: `stop_first`, one server, one replica, no autoscaling.
- `stop_grace_s` (Number) Seconds between the stop signal and SIGKILL for every stop of the service's containers (1–600; unset: 10 s when a deploy replaces a copy, 30 s for stop and restart).
- `strategy` (String) Deploy order: `start_first` (default: the new copy is healthy before the old one stops) or `stop_first` (each old copy stops before its new one starts, one replica at a time).
- `wait_for_deployment` (Bool) Wait until a deployment succeeded (default true); a failed one is an error.
- `watch_paths` (List[String]) A repository service builds only when a push changes a file matching one of these globs (up to 20; `[]`: every push). Changed in place.

### Read-Only

- `id` (String) `<environment>/<name>`
- `live_digest` (String) The image digest that runs now.
- `recipient` (String) The server's public age key (secrets are sealed to it).
- `state` (String) running, stopped, deploying, failed, never_deployed, …

## Who owns each field

| Field | Owner |
|---|---|
| `autoscale` | Terraform |
| `build_args` | Terraform when set; left as it is (the console's or the default) when not |
| `build_memory_mb` | Terraform when set; left as it is (the console's or the default) when not |
| `builder` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `environment` | Terraform |
| `gpu` | Terraform |
| `health_check_path` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `image` | Terraform |
| `isolation` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `kind` | Terraform when set; left as it is (the console's or the default) when not |
| `live_digest` | Unrent (read-only: set by the platform, shown in the console) |
| `memory_mb` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `name` | Terraform |
| `override_file` | Terraform (sends the audited override of fields an `unrent.toml` sets) |
| `port` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `recipient` | Unrent (read-only: set by the platform, shown in the console) |
| `registry_credential_id` | Terraform |
| `release_command` | Terraform |
| `release_timeout_s` | Terraform when set; left as it is (the console's or the default) when not |
| `replicas` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `repository` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `repository_access_token_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `secret_files` | Terraform |
| `server_id` | Terraform |
| `shm_size_mb` | Terraform |
| `singleton` | Terraform when set; left as it is (the console's or the default) when not |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `stop_grace_s` | Terraform |
| `strategy` | Terraform when set; left as it is (the console's or the default) when not |
| `wait_for_deployment` | Terraform when set; left as it is (the console's or the default) when not |
| `watch_paths` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |

**`unrent.toml`.** When the service's repository has an `unrent.toml` that sets one of these fields, the file wins: a change is refused at plan time, naming the file; `override_file = true` changes it anyway (audited, and shown as drift until the file applies again).

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Destroying it is a destructive job: the provider prints the approval page and waits for an approver's passkey.
- `port`: A change is applied in place: a new config version, applied under the environment's approvals.
- A deployment or a config apply in an environment with an approval floor (`unrent_environment.approvals`) waits for that many approver passkeys.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_service.example <environment>/<name>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_service.example
  identity = {
    environment = "…"
    name = "…"
  }
}
```
