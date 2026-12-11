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
