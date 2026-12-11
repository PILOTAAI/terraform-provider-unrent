package provider

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The published repository's release.yml installs OpenTofu before `go test`, so the fake-API lifecycle tests run there
// instead of skipping. Its version and linux_amd64 checksum must be the monorepo's pinned ones (scripts/install-tofu.sh,
// which ci.yml and provider-release.yml use), and the lifecycle tests must be required to pass.
func TestReleaseWorkflowPinsTheMonorepoOpenTofu(t *testing.T) {
	wf, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile("../../../scripts/install-tofu.sh")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("not in the Unrent monorepo (the published provider repository has no scripts/install-tofu.sh)")
	}
	if err != nil {
		t.Fatal(err)
	}
	pick := func(re string, b []byte) string {
		m := regexp.MustCompile(re).FindSubmatch(b)
		if m == nil {
			t.Fatalf("no match for %s", re)
		}
		return string(m[1])
	}
	if got, want := pick(`(?m)^\s*version=([0-9.]+)$`, wf), pick(`(?m)^VERSION=([0-9.]+)$`, script); got != want {
		t.Errorf("release.yml installs OpenTofu %s, scripts/install-tofu.sh pins %s", got, want)
	}
	if got, want := pick(`(?m)^\s*sum=([0-9a-f]{64})$`, wf), pick(`(?m)^SHA256_linux_amd64=([0-9a-f]{64})$`, script); got != want {
		t.Errorf("release.yml checks OpenTofu against %s, scripts/install-tofu.sh pins %s", got, want)
	}
	s := string(wf)
	for _, want := range []string{
		`sha256sum -c -`,
		`TF_ACC_TERRAFORM_PATH=$RUNNER_TEMP/tofu/tofu`,
		`go test -v -timeout 45m ./...`,
		`--- PASS: $t `,
		`TestProjectLifecycle`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("release.yml lacks %q", want)
		}
	}
	if strings.Index(s, "TF_ACC_TERRAFORM_PATH=") > strings.Index(s, "go test -v") {
		t.Error("release.yml must install OpenTofu before go test")
	}
}

// provider-release.yml (in the monorepo) tests each version before publishing it: with the pinned OpenTofu installed
// first, and the lifecycle tests required to pass (not skipped).
func TestProviderReleaseInstallsOpenTofuBeforeTesting(t *testing.T) {
	b, err := os.ReadFile("../../../.github/workflows/provider-release.yml")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("not in the Unrent monorepo")
	}
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	install := strings.Index(s, `sh scripts/install-tofu.sh "$RUNNER_TEMP/tofu"`)
	path := strings.Index(s, `export TF_ACC_TERRAFORM_PATH="$RUNNER_TEMP/tofu/tofu" TF_ACC_PROVIDER_HOST=registry.opentofu.org`)
	test := strings.Index(s, `go test -v -timeout 45m ./...`)
	if install < 0 || path < 0 || test < 0 || !(install < path && path < test) {
		t.Fatalf("provider-release.yml must install the pinned OpenTofu and export TF_ACC_TERRAFORM_PATH before go test (install %d, path %d, test %d)", install, path, test)
	}
	if !strings.Contains(s, `grep -q -- "--- PASS: $t " "$log"`) || !strings.Contains(s, "TestProjectLifecycle") {
		t.Error("provider-release.yml must require the lifecycle tests to have passed")
	}
}
