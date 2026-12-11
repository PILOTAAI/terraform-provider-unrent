data "unrent_members" "all" {}

# Give one member developer rights in one project (owners and admins keep theirs everywhere).
resource "unrent_project_role" "alex_shop" {
  project_id = unrent_project.shop.id
  user_id    = one([for m in data.unrent_members.all.members : m.id if m.email == "alex@example.com"])
  role       = "developer" # admin, developer or viewer
}
