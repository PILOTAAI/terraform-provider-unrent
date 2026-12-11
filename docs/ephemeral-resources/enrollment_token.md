---
page_title: "unrent_enrollment_token Ephemeral Resource - unrent"
subcategory: ""
description: |-
  A one-time enrollment token for a server Unrent did not create, with the installer line and a cloud-init script that runs it.
---

# unrent_enrollment_token (Ephemeral Resource)

A one-time enrollment token for a server Unrent did not create, with the installer line and a cloud-init script that runs it. It is never stored: an ephemeral resource (Terraform 1.10+, OpenTofu 1.11+) is opened on every plan and apply and is never in the plan or the state. The token works **once, within 15 minutes**, in manage mode, and with `ip` only from that address. **The server joins pending**: it gets read-only inventory jobs only until an admin confirms it with their own passkey in the console (Servers → Waiting for confirmation); no token can confirm it. Use it where Terraform and OpenTofu accept an ephemeral value: a `remote-exec` provisioner (with its `connection`), a write-only argument, or another provider's configuration. An ordinary argument such as `user_data` of `hcloud_server` or `aws_instance` is stored in that resource's state, so both engines refuse an ephemeral value there: run `install_command` over SSH from a provisioner instead (see the example), or use the managed `unrent_enrollment_token` resource, which keeps a one-time token in the state for exactly that. Each open makes a new token, so every plan and apply does; unused ones expire, and at most 20 may be open at once. Needs an org admin, and the organisation needs an approver with a passkey.

## Example Usage

```terraform
variable "byo_server_address" {
  type        = string
  description = "The public address of a server Unrent did not create (e.g. hcloud_server.app.ipv4_address)."
}

# A one-time token (15 minutes, once, only from that address), never stored in the plan or the state.
ephemeral "unrent_enrollment_token" "byo" {
  ip = var.byo_server_address
}

# Ephemeral values go into provisioners, not into an ordinary argument such as hcloud_server's or aws_instance's
# user_data (those are stored in that resource's state, so Terraform and OpenTofu refuse them). Run the installer over
# SSH once the server is up; with hcloud_server or aws_instance, put this provisioner in that resource instead.
resource "terraform_data" "enroll_byo" {
  input = var.byo_server_address

  connection {
    type = "ssh"
    host = var.byo_server_address
    user = "root"
  }

  provisioner "remote-exec" {
    inline = [ephemeral.unrent_enrollment_token.byo.install_command]
  }
}

# The server then joins pending: an admin confirms it with their passkey in the console
# (ephemeral.unrent_enrollment_token.byo.confirm says where) before it gets more than read-only inventory jobs.
```

## Schema

### Optional

- `ip` (String) The public IPv4 or IPv6 address the server connects to Unrent from: the token then works only from it (IPv6: its /64).

### Read-Only

- `bound_ip` (String) The address or /64 the token works from; null: any.
- `confirm` (String) Where an admin confirms the server with their passkey once it joined.
- `expires_at` (String) When the token stops working unused (RFC 3339).
- `install_command` (String, Sensitive) The documented installer line with the token: run it as root on the server.
- `token` (String, Sensitive) The token (`unr_enr_…`).
- `user_data` (String, Sensitive) A cloud-init shell script that runs the installer at first boot.
