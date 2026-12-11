provider "aws" {
  region = "eu-west-1"
}

module "database_disk" {
  source            = "../.."
  region            = "eu-west-1"
  availability_zone = "eu-west-1a"
  instance_id       = "i-0123456789abcdef0"
  size_gib          = 64
}
