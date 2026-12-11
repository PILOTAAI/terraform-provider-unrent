# Start the compliance program for SOC 2 and ISO 27001 (or, once started, keep exactly these frameworks in scope).
resource "unrent_compliance_settings" "this" {
  frameworks = ["tsc-2017", "iso27001-2022"]
}
