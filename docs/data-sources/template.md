---
page_title: "unrent_template Data Source - unrent"
subcategory: ""
description: |-
  One published template of the catalog: what it is, what it needs, its variables (types, defaults, which secrets the server generates) and its whole definition as JSON (services, health checks, persistent paths, pinned images, Compose file).
---

# unrent_template (Data Source)

One published template of the catalog: what it is, what it needs, its variables (types, defaults, which secrets the server generates) and its whole definition as JSON (services, health checks, persistent paths, pinned images, Compose file). A quarantined or retired template is an error.

## Example Usage

```terraform
data "unrent_template" "umami" {
  id = "umami"
}

# The variables a deploy must be given (secrets the server generates are not among them).
output "umami_required_variables" {
  value = [for v in data.unrent_template.umami.variables : v.name if v.required || (v.secret && !v.generated)]
}
```

## Schema

### Required

- `id` (String) The template's id, e.g. `umami`.

### Read-Only

- `category` (String)
- `databases` (Attributes) The managed databases it creates.
  - `databases.engine` 
  - `databases.id` 
  - `databases.version` 
- `definition` (String) The whole template as the API answers it, as JSON (never a secret: the API drops secret-bearing keys).
- `description` (String)
- `digest` (String) The definition's digest (recorded with every deploy).
- `disk_mb` (Number) null when the template does not say.
- `images` (List[String]) The images it runs, pinned by digest.
- `license` (String)
- `memory_mb` (Number)
- `name` (String)
- `notes` (String) What to do after the first deploy; null when none.
- `ports` (Attributes)
  - `ports.port` 
  - `ports.public` 
  - `ports.service` 
- `setup_gate` (Bool) Its routes sit behind an access password until the deployer opens them (a first-visitor setup wizard).
- `status` (String) `published`.
- `variables` (Attributes)
  - `variables.credential` A sign-in secret, generated in the deployer's browser and shown to that person once.
  - `variables.default` null when it has none.
  - `variables.description` null when it has none.
  - `variables.generated` A secret Unrent generates when none is given.
  - `variables.label` 
  - `variables.name` 
  - `variables.optional` It may be left empty.
  - `variables.required` A value must be given.
  - `variables.secret` A secret: given sealed to the server, or generated.
  - `variables.type` `string`, `url`, `email`, `hostname`, `integer`, `boolean`, `enum` or `secret`.
  - `variables.values` An `enum`'s values; null otherwise.
- `version` (Number)
- `website` (String)
