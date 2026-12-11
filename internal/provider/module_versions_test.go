package provider

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The modules use attributes the published 0.1.0 provider does not have (unrent_service's replicas, the variables
// resources' references, the server and settings resources): a module that allowed 0.1.0 would let `init` pick it and
// then fail validation with "Unsupported argument". Every module's pilotaai/unrent constraint starts at 0.2.0 or later.
func TestModulesRequireAProviderThatHasTheirAttributes(t *testing.T) {
	files, err := filepath.Glob("../../modules/*/versions.tf")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no modules found")
	}
	block := regexp.MustCompile(`(?s)unrent\s*=\s*\{[^}]*source\s*=\s*"pilotaai/unrent"[^}]*\}`)
	version := regexp.MustCompile(`version\s*=\s*"([^"]+)"`)
	bound := regexp.MustCompile(`^(?:>=|=|~>)?\s*(\d+)\.(\d+)(?:\.(\d+))?$`)
	checked := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		blk := block.Find(b)
		if blk == nil {
			continue // a module that does not use the Unrent provider
		}
		checked++
		v := version.FindSubmatch(blk)
		if v == nil {
			t.Errorf("%s: the pilotaai/unrent requirement has no version constraint", f)
			continue
		}
		ok := false
		for _, c := range strings.Split(string(v[1]), ",") {
			m := bound.FindStringSubmatch(strings.TrimSpace(c))
			if m == nil {
				continue // an upper bound or an exclusion
			}
			major, _ := strconv.Atoi(m[1])
			minor, _ := strconv.Atoi(m[2])
			if major > 0 || minor >= 2 {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%s: pilotaai/unrent %q admits a provider older than 0.2.0, which lacks attributes the modules use", f, v[1])
		}
	}
	if checked < 3 {
		t.Fatalf("only %d modules declare pilotaai/unrent; expected app, environment, server-hetzner and the backup modules", checked)
	}
}
