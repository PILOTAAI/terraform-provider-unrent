package provider

// P22 F (docs/terraform-v2.md §3.F): provider::unrent::seal(recipient, value, key) encrypts a value to an age X25519
// recipient (ASCII-armored, standard age: `age -d` and every Unrent server open it), for use outside Unrent's own
// resources: a sealed value in a file, a CI secret, another provider's resource. The plaintext never leaves the
// machine running Terraform.
//
// Why a key: Terraform requires a provider function to give the same result for the same arguments, between plan and
// apply too ("function returned an inconsistent result"), and a stored ciphertext must not change on every plan. So
// the age randomness is derived from a secret key the caller keeps (e.g. random_bytes), never from the value alone,
// which would let anyone who sees the ciphertext test guesses of a weak secret (client.SealKeyed).

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/function"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type sealFunction struct{}

func (f *sealFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = "seal"
}

func (f *sealFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Summary: "Seal a value to an age recipient",
		MarkdownDescription: "Encrypts `value` to an age X25519 recipient (`age1…`, e.g. a server's public key or the backup encryption recipient) and returns it ASCII-armored; only the holder of the matching identity opens it (`age -d`). " +
			"The result is the same for the same recipient, value and `key`, so a plan stays empty, and unpredictable without the key: keep `key` secret (at least 32 bytes, e.g. `random_bytes.seal.base64` with `length = 32`) and change it to re-seal. " +
			"Unrent's own resources seal their write-only secrets themselves; this is for values used elsewhere. " +
			"To seal without a key to keep, use the `unrent_sealed_value` resource: it seals once (and again only when its `value_version` changes) and stores the ciphertext, while the value stays write-only.",
		Parameters: []function.Parameter{
			function.StringParameter{Name: "recipient", MarkdownDescription: "An age X25519 recipient (`age1…`)."},
			function.StringParameter{Name: "value", MarkdownDescription: "The value to seal (under 64 KiB). Pass a sensitive value: the plaintext stays on this machine."},
			function.StringParameter{Name: "key", MarkdownDescription: "A secret of at least 32 bytes that keeps the result stable from run to run; anyone who has it and the ciphertext can test guesses of the value."},
		},
		Return: function.StringReturn{},
	}
}

func (f *sealFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var recipient, value, key string
	resp.Error = function.ConcatFuncErrors(resp.Error, req.Arguments.Get(ctx, &recipient, &value, &key))
	if resp.Error != nil {
		return
	}
	sealed, err := client.SealKeyed(recipient, value, []byte(key))
	if err != nil {
		resp.Error = function.NewFuncError(err.Error())
		return
	}
	resp.Error = function.ConcatFuncErrors(resp.Error, resp.Result.Set(ctx, sealed))
}
