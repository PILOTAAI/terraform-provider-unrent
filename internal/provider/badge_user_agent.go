package provider

// P22 F (docs/terraform-v2.md §3.F, "Console badge"): the provider names itself and the engine running it, so the API
// records Terraform's writes in the audit log and the console shows "Managed by Terraform" on the objects it wrote:
//
//	User-Agent: terraform-provider-unrent/<version> (<engine>/<version>)
//
// The engine's version is what it sends in ConfigureProvider (TerraformVersion; OpenTofu sends its own). Its name is
// not in the protocol, so it comes from the parent process (the engine starts the provider): OpenTofu when that is
// tofu, otherwise Terraform. An unknown version is left out rather than guessed.

import (
	"path/filepath"
	"regexp"
	"strings"
)

var badgeVersionRe = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)

// badgeEngineName names the engine from the parent process's executable name.
func badgeEngineName(parent string) string {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(parent)))
	if strings.HasPrefix(base, "tofu") || strings.Contains(base, "opentofu") {
		return "OpenTofu"
	}
	return "Terraform"
}

// badgeUserAgent is the User-Agent the provider sends with every request.
func badgeUserAgent(version, engineVersion, parent string) string {
	if !badgeVersionRe.MatchString(version) {
		version = "dev"
	}
	ua := "terraform-provider-unrent/" + version
	if badgeVersionRe.MatchString(engineVersion) {
		ua += " (" + badgeEngineName(parent) + "/" + engineVersion + ")"
	}
	return ua
}
