package client

import (
	"crypto/rand"
	"encoding/binary"
	"time"
)

// ChangeSetHeader groups the writes of one Terraform/OpenTofu run (docs/terraform-v2.md §4): the jobs they hold join
// one change set, approved on one console page with one passkey ceremony. The agents still check every job's own
// hash is in the manifest the passkey signed; the header only groups, it approves nothing.
const ChangeSetHeader = "Unrent-Change-Set"

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewChangeSet returns a fresh change-set id: cs_ and a ULID (48-bit millisecond time, 80 random bits from
// crypto/rand, 26 Crockford base32 characters). The provider makes one per process, in Configure.
func NewChangeSet() string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixMilli())<<16)
	_, _ = rand.Read(b[6:]) // never fails (Go 1.24+: crypto/rand.Read panics rather than return an error)
	// 128 bits as 26 five-bit groups; the first group holds the top 3 bits.
	out := make([]byte, 0, 3+26)
	out = append(out, "cs_"...)
	hi, lo := binary.BigEndian.Uint64(b[:8]), binary.BigEndian.Uint64(b[8:])
	for i := 25; i >= 0; i-- {
		shift := uint(i * 5)
		var v uint64
		switch {
		case shift >= 64:
			v = hi >> (shift - 64)
		case shift+5 > 64:
			v = lo>>shift | hi<<(64-shift)
		default:
			v = lo >> shift
		}
		out = append(out, crockford[v&31])
	}
	return string(out)
}
