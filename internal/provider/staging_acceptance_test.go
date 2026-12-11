package provider

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// StagingAPI is the only API the acceptance test runs against: a provider release is cut only from a commit staging
// verified (docs/staging-plan.md §9.3), and this test is part of that verification (deploy-staging.yml). It never
// touches production.
const StagingAPI = "https://api.staging.unrent.dev"

// stagingAcceptance reports whether the test should run, and refuses any API but staging's.
func stagingAcceptance(t *testing.T) (token, org string) {
	t.Helper()
	token, org = os.Getenv("UNRENT_ACCEPTANCE_TOKEN"), os.Getenv("UNRENT_ACCEPTANCE_ORG")
	if os.Getenv("TF_ACC") != "1" || token == "" || org == "" {
		t.Skip("set TF_ACC=1, UNRENT_ACCEPTANCE_TOKEN and UNRENT_ACCEPTANCE_ORG to run the provider against staging's API")
	}
	if err := acceptanceAPIError(os.Getenv("UNRENT_ACCEPTANCE_API")); err != nil {
		t.Fatal(err)
	}
	return token, org
}

// acceptanceAPIError refuses any API but staging's (empty means staging's).
func acceptanceAPIError(api string) error {
	if api != "" && api != StagingAPI {
		return fmt.Errorf("the acceptance test runs against %s only, not %s", StagingAPI, api)
	}
	return nil
}

// TestStagingAcceptance: the real engine and the real provider against staging's real API. A project is created,
// renamed in place and destroyed (archived), the lifecycle every resource shares, under a name of its own each run.
// The token reaches the provider through the environment, never through a configuration the test prints.
func TestStagingAcceptance(t *testing.T) {
	token, org := stagingAcceptance(t)
	acceptanceBinary(t)
	t.Setenv("UNRENT_API", StagingAPI)
	t.Setenv("UNRENT_TOKEN", token)
	t.Setenv("UNRENT_ORG", org)
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	name := "acc-" + hex.EncodeToString(b)
	config := func(n string) string {
		return fmt.Sprintf("provider \"unrent\" {}\nresource \"unrent_project\" \"p\" { name = %q }\n", n)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: config(name),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("unrent_project.p", "name", name),
					resource.TestMatchResourceAttr("unrent_project.p", "id", projectRe),
				),
			},
			{
				Config: config(name + "-renamed"),
				Check:  resource.TestCheckResourceAttr("unrent_project.p", "name", name+"-renamed"),
			},
		},
	})
}

func TestStagingAcceptanceRefusesProduction(t *testing.T) {
	for _, api := range []string{"https://api.unrent.dev", "https://api.staging.unrent.dev.evil.example", "http://api.staging.unrent.dev"} {
		if acceptanceAPIError(api) == nil {
			t.Errorf("the acceptance test accepted %s", api)
		}
	}
	for _, api := range []string{"", StagingAPI} {
		if err := acceptanceAPIError(api); err != nil {
			t.Errorf("%q: %v", api, err)
		}
	}
}
