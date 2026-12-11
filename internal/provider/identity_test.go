package provider

import (
	"context"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
)

// P22 A7 (docs/terraform-v2.md): every resource has a resource identity (Terraform and OpenTofu 1.12+): import
// blocks can name it by its parts (`identity = { environment = "production", name = "web" }`) instead of a joined id,
// and the identity is in the state after every apply and refresh.

func TestEveryResourceHasAnIdentityOfItsStringAttributes(t *testing.T) {
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	schemas, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := srv.GetResourceIdentitySchemas(ctx, &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(schemas.ResourceSchemas) < 18 {
		t.Fatalf("only %d resources", len(schemas.ResourceSchemas))
	}
	for name, s := range schemas.ResourceSchemas {
		is, ok := ids.IdentitySchemas[name]
		if !ok || len(is.IdentityAttributes) == 0 {
			t.Errorf("%s has no identity", name)
			continue
		}
		attrs := map[string]*tfprotov6.SchemaAttribute{}
		for _, a := range s.Block.Attributes {
			attrs[a.Name] = a
		}
		required := 0
		for _, ia := range is.IdentityAttributes {
			a, ok := attrs[ia.Name]
			if !ok || !a.Type.Is(tftypes.String) || !ia.Type.Is(tftypes.String) {
				t.Errorf("%s: identity attribute %s is not a string attribute of the resource", name, ia.Name)
			}
			if ia.RequiredForImport {
				required++
			}
		}
		if required == 0 {
			t.Errorf("%s: no identity attribute is required for import", name)
		}
	}
}

func TestServiceIdentityAndImportByIdentity(t *testing.T) {
	acceptanceBinary(t)
	f := newFakeAPI(t)
	a3FakeServices(f)
	cfg := f.providerConfig() + `
resource "unrent_service" "web" {
  environment = "production"
  name        = "web"
  server_id   = "agt_0123456789abcdefgh"
  image       = "nginx:1.27"
  port        = 8080
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories(),
		Steps: []resource.TestStep{
			{
				Config: cfg,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity("unrent_service.web", map[string]knownvalue.Check{
						"environment": knownvalue.StringExact("production"),
						"name":        knownvalue.StringExact("web"),
					}),
				},
			},
			// An import block that names the service by its identity, not by "production/web".
			{
				Config:          cfg,
				ResourceName:    "unrent_service.web",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

func TestVariablesIdentityNamesItsScope(t *testing.T) {
	srv, _ := providerserver.NewProtocol6WithError(New("test")())()
	ids, err := srv.GetResourceIdentitySchemas(context.Background(), &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, a := range ids.IdentitySchemas["unrent_variables"].IdentityAttributes {
		got[a.Name] = a.RequiredForImport
	}
	// scope is required; one of project_id or environment names the layer.
	if !got["scope"] || got["project_id"] || got["environment"] {
		t.Errorf("unrent_variables identity: %v", got)
	}
	if _, ok := got["project_id"]; !ok {
		t.Errorf("unrent_variables identity lacks project_id")
	}
}

// The wrapper must not hide anything a resource implements: every exported method of every wrapped resource (the
// optional interfaces the framework looks for: ModifyPlan, ValidateConfig, UpgradeState, …) is also the wrapper's.
func TestWrappedResourcesKeepTheirInterfaces(t *testing.T) {
	p := &unrentProvider{}
	for _, newR := range p.Resources(context.Background()) {
		w, ok := newR().(*identified)
		if !ok {
			t.Fatalf("%T is not wrapped with its identity", newR())
		}
		inner, outer := reflect.TypeOf(w.Resource), reflect.TypeOf(w)
		for i := 0; i < inner.NumMethod(); i++ {
			if m := inner.Method(i); m.IsExported() {
				if _, ok := outer.MethodByName(m.Name); !ok {
					t.Errorf("%s.%s is not forwarded by the identity wrapper", inner, m.Name)
				}
			}
		}
	}
}
