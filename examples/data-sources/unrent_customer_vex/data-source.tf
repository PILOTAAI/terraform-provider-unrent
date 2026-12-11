data "unrent_customer_vex" "api_security" {
  environment = "production"
  service     = "api"
}

locals {
  registered_issuers = jsondecode(data.unrent_customer_vex.api_security.issuers_json).issuers
  accepted_assertions = jsondecode(data.unrent_customer_vex.api_security.documents_json).documents
}
