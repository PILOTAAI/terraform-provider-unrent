package provider

// P22 gaps: sealed-value (docs/terraform-v2.md §8): unrent_sealed_value seals a value to an age X25519 recipient without
// the secret key provider::unrent::seal needs. A provider function must give the same result for the same arguments
// (function_seal.go), so its randomness comes from a key the caller keeps; a managed resource has no such rule. It seals
// once, on the caller's machine, with age's own randomness (client.Seal), when it is created and when `value_version`
// or `recipient` changes, and keeps the ciphertext in the state; a refresh never seals again, so the plan stays empty.
//
// The plaintext is `value_wo`, write-only (Terraform / OpenTofu ≥ 1.11): never in the plan or the state. The ciphertext
// is in the state on purpose: only the holder of the recipient's identity can open it, as anywhere else Unrent stores a
// sealed value. The resource makes no API call at all. Import takes the ciphertext itself (an armored age file sealed
// to an X25519 recipient); after an import, the configuration's recipient and value_version are recorded, not resealed.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"strings"

	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var sealedValueRecipientRe = regexpMust(`^age1[a-z0-9]{58}$`)

// sealedValueImported is the private-state key an import sets: the next plan records recipient and value_version
// instead of sealing again (the import cannot know them).
const sealedValueImported = "sealed_value_imported"

type sealedValueResource struct{}

func newSealedValueResource() resource.Resource { return &sealedValueResource{} }

type sealedValueModel struct {
	ID           types.String `tfsdk:"id"`
	Recipient    types.String `tfsdk:"recipient"`
	ValueWO      types.String `tfsdk:"value_wo"`
	ValueVersion types.String `tfsdk:"value_version"`
	Ciphertext   types.String `tfsdk:"ciphertext"`
}

func (r *sealedValueResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sealed_value"
}

// sealedValueReplace replaces the resource (seals again) on a change, except right after an import, when the state has
// no value yet: the configuration's value is then recorded.
func sealedValueReplace(desc string) planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(func(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
		imported, diags := req.Private.GetKey(ctx, sealedValueImported)
		resp.Diagnostics.Append(diags...)
		resp.RequiresReplace = !(req.StateValue.IsNull() && len(imported) > 0)
	}, desc, desc)
}

func (r *sealedValueResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Seals a value to an age X25519 recipient (`age1…`, e.g. a server's public key or the backup encryption recipient) on this machine and keeps only the ciphertext (ASCII-armored, standard age: `age -d` and every Unrent server open it). " +
			"Unlike `provider::unrent::seal`, it needs no secret key: a resource seals once, with fresh randomness, when it is created and when `value_version` or `recipient` changes, and never on a refresh, so the plan stays empty. " +
			"`value_wo` is write-only (Terraform / OpenTofu ≥ 1.11): the plaintext is never in the plan or the state, and no request carries it (the resource makes no API call at all). " +
			"`ciphertext` is in the state on purpose: only the holder of the recipient's identity can open it. " +
			"Unrent's own resources seal their write-only secrets themselves; this is for sealed values used elsewhere (a file, a CI secret, another provider's resource).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "`sha256:` and the hex SHA-256 of `ciphertext`."},
			"recipient": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{sealedValueReplace("Another recipient seals the value again.")},
				MarkdownDescription: "An age X25519 recipient (`age1…`). Changing it seals the value again.",
				Validators:          []validator.String{stringvalidator.RegexMatches(sealedValueRecipientRe, "an age X25519 recipient (age1…)")},
			},
			"value_wo": schema.StringAttribute{
				Required: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The value to seal (under 64 KiB), write-only: read only when the value is sealed (on create and when `value_version` or `recipient` changes), never stored. Changing it alone seals nothing: change `value_version` with it.",
				Validators:          []validator.String{stringvalidator.LengthAtMost(64*1024 - 1)},
			},
			"value_version": schema.StringAttribute{
				Optional: true, PlanModifiers: []planmodifier.String{sealedValueReplace("A new value_version seals the value again.")},
				MarkdownDescription: "Change it to seal a new `value_wo` (Terraform cannot see a write-only value change). After an import, setting it seals nothing.",
			},
			"ciphertext": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The ASCII-armored age ciphertext (`-----BEGIN AGE ENCRYPTED FILE-----`): only the recipient's identity opens it."},
		},
	}
}

func sealedValueID(ciphertext string) types.String {
	h := sha256.Sum256([]byte(ciphertext))
	return types.StringValue("sha256:" + hex.EncodeToString(h[:]))
}

func (r *sealedValueResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m sealedValueModel
	var value types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("value_wo"), &value)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if value.IsNull() || value.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("value_wo"), "No value to seal", "value_wo must be known when the value is sealed.")
		return
	}
	sealed, err := client.Seal(m.Recipient.ValueString(), value.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("recipient"), "Sealing the value failed", err.Error())
		return
	}
	m.Ciphertext = types.StringValue(sealed)
	m.ID = sealedValueID(sealed)
	m.ValueWO = types.StringNull()
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Read keeps the state as it is: there is nothing remote to read, and sealing again would change the ciphertext.
func (r *sealedValueResource) Read(_ context.Context, _ resource.ReadRequest, _ *resource.ReadResponse) {
}

// Update is reached only after an import: it records the configuration's recipient and value_version.
func (r *sealedValueResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st sealedValueModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	st.Recipient, st.ValueVersion, st.ValueWO = plan.Recipient, plan.ValueVersion, types.StringNull()
	resp.Diagnostics.Append(resp.State.Set(ctx, &st)...)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, sealedValueImported, nil)...)
}

func (r *sealedValueResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState takes the ciphertext itself: the ASCII-armored age file sealed to an X25519 recipient, as text (an import
// block's id = file("value.age"), or the identity) or base64-encoded, armored or binary (the CLI reads an id that starts
// with "-----" as an option: tofu import … "$(base64 -w0 value.age)").
func (r *sealedValueResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	ct, err := sealedValueFromImportID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Not an age ciphertext", "Import unrent_sealed_value by its ciphertext, the age file sealed to an X25519 recipient: as text in an import block (id = file(\"value.age\")) or base64-encoded on the command line (\"$(base64 -w0 value.age)\"). "+err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("ciphertext"), ct)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), sealedValueID(ct))...)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, sealedValueImported, []byte(`true`))...)
}

// sealedValueFromImportID is the armored ciphertext an import id names (see ImportState).
func sealedValueFromImportID(id string) (string, error) {
	if !strings.HasPrefix(id, armor.Header) {
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(id))
		if err != nil {
			return "", errorf("it is neither an ASCII-armored age file nor one in base64")
		}
		if bytes.HasPrefix(b, []byte(armor.Header)) {
			id = string(b)
		} else {
			if !bytes.HasPrefix(b, []byte(sealedValueX25519Header)) {
				return "", errorf("it is not an age file sealed to an X25519 recipient")
			}
			var out bytes.Buffer
			w := armor.NewWriter(&out)
			if _, err := w.Write(b); err != nil {
				return "", err
			}
			if err := w.Close(); err != nil {
				return "", err
			}
			return out.String(), nil
		}
	}
	b, err := io.ReadAll(armor.NewReader(strings.NewReader(id)))
	if err != nil {
		return "", err
	}
	if !bytes.HasPrefix(b, []byte(sealedValueX25519Header)) {
		return "", errorf("it is not sealed to an age X25519 recipient")
	}
	return id, nil
}

// sealedValueX25519Header starts every age file whose first recipient stanza is X25519.
const sealedValueX25519Header = "age-encryption.org/v1\n-> X25519 "
