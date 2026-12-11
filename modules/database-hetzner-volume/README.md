# Verify a dedicated Hetzner database volume

Read the exact attached volume in the customer’s project using Terraform or OpenTofu. Pass its volume ID, server ID, location, database, environment and minimum capacity in provider GB. Keep the project token in the provider’s runtime environment, such as `HCLOUD_TOKEN`. The module verifies the current provider state and maintains no volume resources.

The [example](examples/verify/main.tf) accepts the two provider IDs as input variables. Set the location, environment, database and minimum capacity to the values reviewed for your volume before planning.

For a capacity change, request [Hetzner Cloud Volume growth](../../../docs/cli.md#hetzner-cloud-volume-growth), review the passkey prompt and wait for `applied`. Then set `minimum_gb` to the approved capacity and confirm the next plan succeeds. Use a verified backup and the database’s normal rolling storage workflow when expanding the guest.
