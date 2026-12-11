# After the trust exists in AWS (aws_iam_role_policy.unrent and the rest, see unrent_cloud_connection), Unrent checks it.
resource "unrent_cloud_connection_verification" "aws" {
  connection_id = unrent_cloud_connection.aws.id
  # depends_on = [aws_iam_role_policy.unrent]
}
