locals {
  # Keep one stable namespace and alias across every participating server.
  prefix    = "unrent"
  target_id = "sto_${substr(sha256("${var.region}/${var.bucket_name}/${local.prefix}"), 0, 20)}"
  # CloudFormation substitutions avoid assuming the AWS commercial partition when building ARNs.
  bucket_arn = { "Fn::Sub" = "arn:$${AWS::Partition}:s3:::${var.bucket_name}" }
  object_arn = { "Fn::Sub" = "arn:$${AWS::Partition}:s3:::${var.bucket_name}/${local.prefix}/*" }
}

resource "aws_cloudformation_stack" "archive" {
  name         = "unrent-archive-${var.bucket_name}"
  region       = var.region
  iam_role_arn = var.cloudformation_role_arn
  lifecycle {
    prevent_destroy = true
  }
  template_body = jsonencode({
    Resources = {
      Archive = {
        Type                = "AWS::S3::Bucket"
        DeletionPolicy      = "Retain"
        UpdateReplacePolicy = "Retain"
        Properties = {
          BucketName              = var.bucket_name
          OwnershipControls       = { Rules = [{ ObjectOwnership = "BucketOwnerEnforced" }] }
          VersioningConfiguration = { Status = "Enabled" }
          BucketEncryption = {
            ServerSideEncryptionConfiguration = [{ ServerSideEncryptionByDefault = { SSEAlgorithm = "AES256" } }]
          }
          PublicAccessBlockConfiguration = {
            BlockPublicAcls       = true
            BlockPublicPolicy     = true
            IgnorePublicAcls      = true
            RestrictPublicBuckets = true
          }
        }
      }
      ArchivePolicy = {
        Type                = "AWS::S3::BucketPolicy"
        DeletionPolicy      = "Retain"
        UpdateReplacePolicy = "Retain"
        Properties = {
          Bucket = { Ref = "Archive" }
          PolicyDocument = {
            Version = "2012-10-17"
            Statement = [{
              Effect    = "Deny"
              Principal = "*"
              Action    = "s3:*"
              Resource  = [local.bucket_arn, { "Fn::Sub" = "arn:$${AWS::Partition}:s3:::${var.bucket_name}/*" }]
              Condition = { Bool = { "aws:SecureTransport" = "false" } }
            }]
          }
        }
      }
    }
  })
}

resource "aws_cloudformation_stack" "credential" {
  for_each = var.server_ids
  name = join("-", compact([
    "unrent-archive", var.bucket_name, substr(sha256(each.key), 0, 20),
    lookup(var.credential_generations, each.key, 0) == 0 ? "" : tostring(var.credential_generations[each.key]),
  ]))
  region       = var.region
  iam_role_arn = var.cloudformation_role_arn
  capabilities = ["CAPABILITY_IAM"]
  depends_on   = [aws_cloudformation_stack.archive]

  lifecycle {
    create_before_destroy = true
  }

  template_body = jsonencode({
    Resources = {
      BackupUser = {
        Type = "AWS::IAM::User"
        Properties = {
          Path = "/unrent/backup/"
          Policies = [{
            PolicyName = "ArchivePrefix"
            PolicyDocument = {
              Version = "2012-10-17"
              Statement = [
                {
                  Effect   = "Allow"
                  Action   = ["s3:GetBucketLocation"]
                  Resource = local.bucket_arn
                },
                {
                  Effect    = "Allow"
                  Action    = ["s3:ListBucket"]
                  Resource  = local.bucket_arn
                  Condition = { StringLike = { "s3:prefix" = ["${local.prefix}/", "${local.prefix}/*"] } }
                },
                {
                  Effect   = "Allow"
                  Action   = ["s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"]
                  Resource = local.object_arn
                }
              ]
            }
          }]
        }
      }
      BackupKey = {
        Type       = "AWS::IAM::AccessKey"
        Properties = { UserName = { Ref = "BackupUser" } }
      }
      BackupSecret = {
        Type = "AWS::SecretsManager::Secret"
        Properties = {
          Description = "Unrent archive identity for ${each.key}"
          # Keys contain only AWS credential characters. Only AWS resolves these references.
          SecretString = {
            "Fn::Join" = ["", [
              "{\"access_key_id\":\"", { Ref = "BackupKey" },
              "\",\"secret_access_key\":\"", { "Fn::GetAtt" = ["BackupKey", "SecretAccessKey"] },
              "\"}"
            ]]
          }
        }
      }
    }
    Outputs = { SecretArn = { Value = { Ref = "BackupSecret" } } }
  })
}

ephemeral "aws_secretsmanager_secret_version" "credential" {
  for_each  = var.server_ids
  region    = var.region
  secret_id = aws_cloudformation_stack.credential[each.key].outputs["SecretArn"]
}

resource "unrent_storage_target" "archive" {
  for_each         = var.server_ids
  server_id        = each.key
  target_id        = local.target_id
  storage_provider = "aws"
  bucket           = var.bucket_name
  region           = var.region
  prefix           = local.prefix
  # The bucket retains object versions. WAL-G uses current objects and creates delete markers.
  versioning           = "disabled"
  access_key_id_wo     = jsondecode(ephemeral.aws_secretsmanager_secret_version.credential[each.key].secret_string)["access_key_id"]
  secret_access_key_wo = jsondecode(ephemeral.aws_secretsmanager_secret_version.credential[each.key].secret_string)["secret_access_key"]
  credentials_version  = aws_cloudformation_stack.credential[each.key].outputs["SecretArn"]
  # Keep the direct dependency so an apply graph waits for verified target installation before retiring the old stack.
  depends_on = [aws_cloudformation_stack.credential]
}
