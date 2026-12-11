# Customer-owned Cloudflare R2 archive

Provision a private R2 bucket and attach it to enrolled Unrent servers as an encrypted backup destination.
Each server receives its own bucket-scoped credentials. Terraform and OpenTofu use the same module.

1. Configure the Cloudflare and Unrent providers in your root module. Use a Cloudflare credential with R2 write access
   in the customer account. Select a bucket name and jurisdiction, then apply with an empty `server_ids` set.
2. In Cloudflare R2, create a separate Object Read & Write token restricted to the new bucket for each enrolled server.
   Supply the access key IDs and secret access keys as sensitive ephemeral inputs keyed by server ID. Use the
   CI environment or secret manager to supply these values during plan and apply.
3. Set up Unrent backup encryption on those servers. Add the server IDs and apply again. Approve each storage
   installation with a passkey. Unrent seals the credential to the assigned agent and verifies access by writing,
   reading and deleting a test object. State contains only the storage configuration and the credential generation.
4. Use `storage_id` to select the target for a database backup or add it as a backup replica. Run an isolated restore
   drill before relying on the archive. R2 does not provide S3 object versioning. Set a database backup retention policy
   appropriate for the desired recovery window.

To rotate a key, create another token scoped to the same bucket, update the ephemeral inputs, and increment that
server's entry in `credential_generations`. Revoke the old token after the approved update has verified the new
credential. The archive is protected against Terraform destroy. Use a dedicated bucket and keep public access disabled.
The configured R2 jurisdiction alone does not establish locked residency.

### Issue and install one credential with the CLI

For a bucket you already provisioned, an organisation administrator can use the CLI to issue and stage a per-server
credential on an updated agent. Supply `CLOUDFLARE_API_TOKEN` locally with the Cloudflare account token write and R2 bucket metadata read
permissions required to verify the exact bucket and create its object token.
The CLI checks the enrolled server's signed recipient against its pinned signing key before creating the token.

```sh
unrent db stage-r2-archive <agent-id> <account-id> <bucket-name> \
  --jurisdiction eu --receipt ./new-r2-archive.jsonl
```

Review the Console passkey request and wait for the storage probe to succeed. Initial installation requires an empty
alias on both Unrent and the agent. On an updated agent, use `--rotate --previous-receipt ./new-r2-archive.jsonl`
and a fresh `--receipt ./rotated-r2-archive.jsonl`. Wait for the passkey-approved rotation and its active storage probe
to succeed, then run `unrent db finish-r2-rotation --receipt ./rotated-r2-archive.jsonl`. It verifies that the agent
replaced the key named in the receipt, confirms the replacement still owns the exact grant and deletes the previous
token. Keep both keys active until the replacement probe succeeds. Keep each token dedicated to its enrolled server
and retain the receipts for the next rotation. If a response is lost, use the
token identity and storage alias in the receipt to reconcile Cloudflare and Unrent before retrying. The receipt
contains identifiers and job metadata. Credential material goes directly from the local CLI to the server as sealed
ciphertext. Use one owner for the same storage alias. To manage a CLI-installed alias with Terraform or OpenTofu,
import it before applying changes.

[R2 data location](https://developers.cloudflare.com/r2/reference/data-location/) ·
[R2 credentials and permissions](https://developers.cloudflare.com/r2/api/tokens/) ·
[Example](examples/archive/main.tf)
