//go:build !linux && !darwin

package provider

// badgeParentProcessName is not looked up on this system; the engine is then named Terraform.
func badgeParentProcessName() string { return "" }
