package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The committed registry docs are the ones the schemas generate (go run ./internal/docsgen regenerates them).
func TestRegistryDocsAreCurrent(t *testing.T) {
	ex, err := Examples("../..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := RegistryDocs(ex)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	_ = filepath.WalkDir("../../docs", func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			got[strings.TrimPrefix(filepath.ToSlash(p), "../../")] = string(b)
		}
		return nil
	})
	for p, body := range want {
		if got[p] != body {
			t.Errorf("%s is stale: go run ./internal/docsgen", p)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s is not generated any more: go run ./internal/docsgen", p)
		}
	}
	if !strings.Contains(want["docs/resources/service_variables.md"], "Write-only") {
		t.Error("write-only attributes must say so in the docs")
	}
}

// P22 phase A (docs/terraform-v2.md): every resource documents how to import it, and every resource and data source
// has an example, so each registry page shows real HCL.
func TestEveryTypeHasAnExampleAndResourcesAnImport(t *testing.T) {
	ex, err := Examples("../..")
	if err != nil {
		t.Fatal(err)
	}
	docs, err := RegistryDocs(ex)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for p, body := range docs {
		if p == "docs/index.md" || strings.HasPrefix(p, "docs/guides/") { // P22 F: guides are not types
			continue
		}
		n++
		if !strings.Contains(body, "## Example Usage") {
			t.Errorf("%s has no example: add examples/<kind>/<type>/<kind>.tf", p)
		}
		if strings.HasPrefix(p, "docs/resources/") && !strings.Contains(body, "## Import") {
			t.Errorf("%s has no Import section: add its import id to importFormat", p)
		}
	}
	if n < 24 {
		t.Errorf("only %d resource and data source pages", n)
	}
}
