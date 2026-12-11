package provider

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// P22 A7 (docs/terraform-v2.md): a released provider's state must keep working. Adding attributes is fine; removing one
// or changing its type breaks every state that has it, unless the resource's schema version goes up with an
// UpgradeState that migrates the old state. testdata/schemas.json is the released shape: this test fails when an
// attribute disappears or changes type without a higher version (and an upgrader for the old one). Regenerate the
// snapshot after an intended change with UNRENT_SCHEMA_SNAPSHOT=write go test ./internal/provider -run TestSchemasStayCompatible.

type schemaShape struct {
	Version    int64             `json:"version"`
	Attributes map[string]string `json:"attributes"` // path → type ("block.attr" for nested blocks)
}

func currentSchemas(t *testing.T) map[string]schemaShape {
	t.Helper()
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]schemaShape{}
	for name, s := range resp.ResourceSchemas {
		attrs := map[string]string{}
		var walk func(prefix string, b *tfprotov6.SchemaBlock)
		walk = func(prefix string, b *tfprotov6.SchemaBlock) {
			for _, a := range b.Attributes {
				typ := "nested"
				if a.Type != nil {
					typ = a.Type.String()
				}
				attrs[prefix+a.Name] = typ
				if a.NestedType != nil {
					for _, na := range a.NestedType.Attributes {
						nt := "nested"
						if na.Type != nil {
							nt = na.Type.String()
						}
						attrs[prefix+a.Name+"."+na.Name] = nt
					}
				}
			}
			for _, nb := range b.BlockTypes {
				attrs[prefix+nb.TypeName] = "block"
				walk(prefix+nb.TypeName+".", nb.Block)
			}
		}
		walk("", s.Block)
		out[name] = schemaShape{Version: s.Version, Attributes: attrs}
	}
	return out
}

func TestSchemasStayCompatible(t *testing.T) {
	now := currentSchemas(t)
	const file = "testdata/schemas.json"
	if os.Getenv("UNRENT_SCHEMA_SNAPSHOT") == "write" {
		b, _ := json.MarshalIndent(now, "", "  ")
		if err := os.WriteFile(file, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (write it with UNRENT_SCHEMA_SNAPSHOT=write)", err)
	}
	var released map[string]schemaShape
	if err := json.Unmarshal(b, &released); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(released))
	for n := range released {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		old := released[name]
		cur, ok := now[name]
		if !ok {
			t.Errorf("%s was removed: every state that has it breaks (keep it, or deprecate it first)", name)
			continue
		}
		if cur.Version < old.Version {
			t.Errorf("%s: schema version went down (%d → %d)", name, old.Version, cur.Version)
		}
		if cur.Version > old.Version {
			continue // an intended break, migrated by UpgradeState (checked below)
		}
		for path, typ := range old.Attributes {
			switch got, ok := cur.Attributes[path]; {
			case !ok:
				t.Errorf("%s: attribute %s was removed without a new schema version and an UpgradeState", name, path)
			case got != typ:
				t.Errorf("%s: attribute %s changed type %s → %s without a new schema version and an UpgradeState", name, path, typ, got)
			}
		}
	}
	// A version above 0 needs an upgrader for every older version.
	p := &unrentProvider{}
	for _, newR := range p.Resources(context.Background()) {
		r := newR()
		var md resource.MetadataResponse
		r.Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "unrent"}, &md)
		v := now[md.TypeName].Version
		ups := r.(*identified).UpgradeState(context.Background())
		for old := int64(0); old < v; old++ {
			if _, ok := ups[old]; !ok {
				t.Errorf("%s: schema version %d has no UpgradeState from version %d", md.TypeName, v, old)
			}
		}
	}
}
