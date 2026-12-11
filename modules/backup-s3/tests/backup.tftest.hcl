mock_provider "aws" {}
mock_provider "unrent" {}

variables {
  bucket_name             = "orders-archive-example"
  region                  = "eu-west-2"
  cloudformation_role_arn = "arn:aws:iam::123456789012:role/unrent-backup"
  server_ids              = ["agt_0123456789abcdef", "agt_fedcba9876543210"]
}

run "regional_archive" {
  command = plan
  plan_options {
    target = [aws_cloudformation_stack.credential]
  }

  assert {
    condition = alltrue([
      jsondecode(aws_cloudformation_stack.archive.template_body).Resources.Archive.DeletionPolicy == "Retain",
      jsondecode(aws_cloudformation_stack.archive.template_body).Resources.Archive.UpdateReplacePolicy == "Retain",
      jsondecode(aws_cloudformation_stack.archive.template_body).Resources.Archive.Properties.VersioningConfiguration.Status == "Enabled",
      jsondecode(aws_cloudformation_stack.archive.template_body).Resources.Archive.Properties.OwnershipControls.Rules[0].ObjectOwnership == "BucketOwnerEnforced",
      jsondecode(aws_cloudformation_stack.archive.template_body).Resources.Archive.Properties.BucketEncryption.ServerSideEncryptionConfiguration[0].ServerSideEncryptionByDefault.SSEAlgorithm == "AES256",
      alltrue(values(jsondecode(aws_cloudformation_stack.archive.template_body).Resources.Archive.Properties.PublicAccessBlockConfiguration)),
      jsondecode(aws_cloudformation_stack.archive.template_body).Resources.ArchivePolicy.DeletionPolicy == "Retain",
      jsondecode(aws_cloudformation_stack.archive.template_body).Resources.ArchivePolicy.Properties.PolicyDocument.Statement[0].Condition.Bool["aws:SecureTransport"] == "false",
    ])
    error_message = "Archive must stay private, encrypted, versioned, TLS-only and retained."
  }

  assert {
    condition = (
      length(aws_cloudformation_stack.credential) == 2 &&
      length(distinct([for c in values(aws_cloudformation_stack.credential) : c.name])) == 2 &&
      alltrue([for id, c in aws_cloudformation_stack.credential : contains(var.server_ids, id) && c.region == var.region])
    )
    error_message = "Each enrolled server needs its own identity in the selected region."
  }

  assert {
    condition = alltrue([for c in values(aws_cloudformation_stack.credential) :
      length(keys(jsondecode(c.template_body).Outputs)) == 1 &&
      jsondecode(c.template_body).Outputs.SecretArn.Value.Ref == "BackupSecret" &&
      length(regexall("s3:DeleteObjectVersion", c.template_body)) == 0 &&
      jsondecode(c.template_body).Resources.BackupUser.Properties.Policies[0].PolicyDocument.Statement[2].Resource["Fn::Sub"] == "arn:$${AWS::Partition}:s3:::orders-archive-example/unrent/*" &&
      jsondecode(c.template_body).Resources.BackupSecret.Properties.SecretString["Fn::Join"][1][3]["Fn::GetAtt"][1] == "SecretAccessKey"
    ])
    error_message = "Credential stacks may export only secret IDs and cannot purge object versions or address other prefixes."
  }
}

run "reject_non_general_purpose_bucket" {
  command = plan
  variables {
    bucket_name = "archive--x-s3"
  }
  expect_failures = [var.bucket_name]
}

run "reject_empty_server_set" {
  command = plan
  variables {
    server_ids = []
  }
  expect_failures = [var.server_ids]
}

run "rotate_one_server" {
  command = plan
  plan_options {
    target = [aws_cloudformation_stack.credential]
  }
  variables {
    credential_generations = { agt_0123456789abcdef = 1 }
  }

  assert {
    condition = (
      aws_cloudformation_stack.credential["agt_0123456789abcdef"].name == "unrent-archive-orders-archive-example-${substr(sha256("agt_0123456789abcdef"), 0, 20)}-1" &&
      aws_cloudformation_stack.credential["agt_fedcba9876543210"].name == "unrent-archive-orders-archive-example-${substr(sha256("agt_fedcba9876543210"), 0, 20)}"
    )
    error_message = "Only the chosen server should receive a new credential stack."
  }
}

run "reject_unknown_credential_owner" {
  command = plan
  variables {
    credential_generations = { agt_1111111111111111 = 1 }
  }
  expect_failures = [var.credential_generations]
}

run "reject_fractional_credential_generation" {
  command = plan
  variables {
    credential_generations = { agt_0123456789abcdef = 0.5 }
  }
  expect_failures = [var.credential_generations]
}
