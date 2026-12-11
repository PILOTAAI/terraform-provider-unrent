package provider

// unrent_server's and unrent_server_settings' plan-time checks wait for values that are not known yet: a module
// (modules/server-hetzner) passes ssh, ssh_from and the settings blocks from its variables, which are unknown while
// OpenTofu validates the module, so an unknown value refused (or failed) every use of the module. Known values are still
// refused as before.

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func cloudServerValidate(t *testing.T, set map[string]tftypes.Value) bool {
	t.Helper()
	ctx := context.Background()
	r := &cloudServerResource{}
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)
	typ := sr.Schema.Type().TerraformType(ctx).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		vals[name] = tftypes.NewValue(at, nil)
	}
	for k, v := range map[string]string{"connection_id": "pcn_0123456789abcdef0123", "name": "web-1", "location": "fsn1", "server_type": "cx23", "image": "ubuntu-24.04"} {
		vals[k] = tftypes.NewValue(tftypes.String, v)
	}
	for k, v := range set {
		vals[k] = v
	}
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: sr.Schema, Raw: tftypes.NewValue(typ, vals)}}, &resp)
	return !resp.Diagnostics.HasError()
}

func TestCloudServerValidateWaitsForUnknownValues(t *testing.T) {
	strs := tftypes.List{ElementType: tftypes.String}
	unknownSSH := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	unknownFrom := tftypes.NewValue(strs, tftypes.UnknownValue)
	from := tftypes.NewValue(strs, []tftypes.Value{tftypes.NewValue(tftypes.String, "198.51.100.7/32")})
	if !cloudServerValidate(t, map[string]tftypes.Value{"ssh": unknownSSH, "ssh_from": unknownFrom}) {
		t.Error("an unknown ssh and ssh_from (a module's variables while it is validated) were refused")
	}
	if !cloudServerValidate(t, map[string]tftypes.Value{"ssh": tftypes.NewValue(tftypes.String, "off"), "ssh_from": unknownFrom}) {
		t.Error("an unknown ssh_from with ssh = off was refused before it is known")
	}
	if !cloudServerValidate(t, map[string]tftypes.Value{"ssh": unknownSSH, "ssh_from": from}) {
		t.Error("ssh_from with an unknown ssh was refused before ssh is known")
	}
	if cloudServerValidate(t, map[string]tftypes.Value{"ssh": tftypes.NewValue(tftypes.String, "off"), "ssh_from": from}) {
		t.Error("ssh_from with ssh = off was accepted")
	}
	if cloudServerValidate(t, map[string]tftypes.Value{"ssh": tftypes.NewValue(tftypes.String, "from")}) {
		t.Error("ssh = from without a key or addresses was accepted")
	}
}

func serverSettingsValidate(t *testing.T, set map[string]tftypes.Value) bool {
	t.Helper()
	ctx := context.Background()
	r := &serverSettingsResource{}
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)
	typ := sr.Schema.Type().TerraformType(ctx).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		vals[name] = tftypes.NewValue(at, nil)
	}
	vals["server_id"] = tftypes.NewValue(tftypes.String, "agt_0123456789abcdefgh")
	for k, v := range set {
		vals[k] = v
	}
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: sr.Schema, Raw: tftypes.NewValue(typ, vals)}}, &resp)
	return !resp.Diagnostics.HasError()
}

func TestServerSettingsValidateWaitsForUnknownValues(t *testing.T) {
	ctx := context.Background()
	var sr resource.SchemaResponse
	(&serverSettingsResource{}).Schema(ctx, resource.SchemaRequest{}, &sr)
	exp := sr.Schema.Type().TerraformType(ctx).(tftypes.Object).AttributeTypes["exposure"].(tftypes.Object)
	exposure := func(web, ssh string, from []string) tftypes.Value {
		f := tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, nil)
		if from != nil {
			var el []tftypes.Value
			for _, x := range from {
				el = append(el, tftypes.NewValue(tftypes.String, x))
			}
			f = tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, el)
		}
		return tftypes.NewValue(exp, map[string]tftypes.Value{"web": tftypes.NewValue(tftypes.String, web), "ssh": tftypes.NewValue(tftypes.String, ssh), "ssh_from": f})
	}
	unknownKey := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	if !serverSettingsValidate(t, map[string]tftypes.Value{"exposure": tftypes.NewValue(exp, tftypes.UnknownValue), "tailscale_auth_key_wo": unknownKey}) {
		t.Error("an unknown exposure block (a module's variable while it is validated) was refused")
	}
	if !serverSettingsValidate(t, map[string]tftypes.Value{"exposure": exposure("closed", "tailscale", nil), "tailscale_auth_key_wo": tftypes.NewValue(tftypes.String, "tskey-auth-x")}) {
		t.Error("Tailscale with its key was refused")
	}
	if serverSettingsValidate(t, map[string]tftypes.Value{"exposure": exposure("public", "from", nil)}) {
		t.Error("ssh = from without ssh_from was accepted")
	}
	if serverSettingsValidate(t, map[string]tftypes.Value{"exposure": exposure("public", "off", []string{"198.51.100.7/32"})}) {
		t.Error("ssh_from with ssh = off was accepted")
	}
	if serverSettingsValidate(t, map[string]tftypes.Value{"exposure": exposure("public", "off", nil), "tailscale_auth_key_wo": tftypes.NewValue(tftypes.String, "tskey-auth-x")}) {
		t.Error("a Tailscale key without ssh = tailscale was accepted")
	}
}
