---
page_title: "unrent_database_control_plane Data Source - unrent"
subcategory: ""
description: |-
  The complete evidence-backed database control-plane inventory.
---

# unrent_database_control_plane (Data Source)

The complete evidence-backed database control-plane inventory. Every collection is cursor-paginated to completion and stored as a JSON array so contract fields are not discarded by the provider.

## Example Usage

```terraform
data "unrent_database_control_plane" "inventory" {}
```

## Schema

### Read-Only

- `assurance_json` (String) Digest-only independent assurance results and finding counts. Decode with `jsondecode()`; no credentials or raw agent payloads are included.
- `capabilities_json` (String) Observed database engine capabilities and their evidence. Decode with `jsondecode()`; no credentials or raw agent payloads are included.
- `connections_json` (String) Credential-free inter-site connection intents. Decode with `jsondecode()`; no credentials or raw agent payloads are included.
- `evidence_json` (String) Evidence references, provenance, digests and lifecycle state. Decode with `jsondecode()`; no credentials or raw agent payloads are included.
- `migrations_json` (String) Restart-safe migration phases, checkpoints and rollback boundaries. Decode with `jsondecode()`; no credentials or raw agent payloads are included.
- `policies_json` (String) Fail-closed data residency and transfer policies. Decode with `jsondecode()`; no credentials or raw agent payloads are included.
- `protection_json` (String) Encrypted backup, retention, PITR and restore-drill policies. Decode with `jsondecode()`; no credentials or raw agent payloads are included.
- `sites_json` (String) Network sites across cloud, on-premises, colocation and edge. Decode with `jsondecode()`; no credentials or raw agent payloads are included.
- `topologies_json` (String) Generation-bound placement, HA and disaster-recovery topology intents. Decode with `jsondecode()`; no credentials or raw agent payloads are included.
