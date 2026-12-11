variable "bedrock_credentials" {
  type      = string # {"access_key_id":"AKIA…","secret_access_key":"…"}
  sensitive = true
  ephemeral = true
}

# Ask AI through Amazon Bedrock in the EU. The credentials are sealed on this machine to every server; the endpoint is
# a policy job on every server: the apply waits until approvers approve it with their passkeys in the console.
resource "unrent_ai_provider" "bedrock" {
  provider_id      = "bedrock"
  active           = true
  extraction_model = "eu.anthropic.claude-haiku-4-5-20251001-v1:0"
  diagnosis_model  = "eu.anthropic.claude-sonnet-4-5-20250929-v1:0"
  endpoint = {
    region = "eu-central-1"
  }
  key_wo      = var.bedrock_credentials
  key_version = "1"
}
