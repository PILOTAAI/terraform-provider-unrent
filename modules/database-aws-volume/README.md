# Dedicated AWS database volume

Create and grow one encrypted gp3 volume on an enrolled EC2 server. Use customer-owned Terraform or OpenTofu state and a role limited to the selected EC2 instance and its dedicated volume. The module checks the approved availability zone and protects the volume and attachment from replacement and destroy while the module is in configuration.

Use the [example](examples/dedicated/main.tf) with the exact EC2 instance ID and approval for the region, zone and disk. Record the `volume_id` output after applying. Add it to the configuration as `expected_volume_id` before the next plan. Keep the same state. The module refuses a missing or ambiguous volume identity on subsequent plans and refuses sizes smaller than current provider capacity. Review the plan for an in-place size change before applying. For EBS permission, timing and performance constraints, see the [Elastic Volumes documentation](https://docs.aws.amazon.com/ebs/latest/userguide/ebs-modify-volume.html).

After AWS reports the modification as optimizing or completed, independently match the EBS volume ID to the mounted device on the enrolled host. Verify the mounted filesystem can accommodate the requested growth. Follow the database capacity workflow one member at a time to apply the Unrent-managed database resize and validate the new capacity. The cloud role has responsibility for the EBS change. The Unrent approval governs the database member change. Keep a verified backup and quorum throughout.

Stop if the original state or volume is missing. Use the original state or reconcile the exact existing resource before applying. This module targets a dedicated data disk created by the same module.

To use the passkey-gated Unrent workflow for a volume already in this module’s state, set `database_growth_ref` to the approved `environment/database` and grant the scoped AWS role permissions documented in the [CLI guide](../../../docs/cli.md#aws-database-volume-growth). Update `size_gib` in the existing configuration after AWS completes the reviewed operation. Confirm the next Terraform or OpenTofu plan agrees with the provider size and retains the same volume ID and attachment.
