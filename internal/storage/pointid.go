package storage

import (
	"crypto/sha1"
	"fmt"
)

// uuidDNSNamespace is the standard DNS namespace of UUID (RFC 4122).
var uuidDNSNamespace = [16]byte{
	0x6b, 0xa7, 0xb8, 0x10, 0x9d, 0xad, 0x11, 0xd1,
	0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8,
}

// DeterministicPointID computes a UUID v5 (SHA-1 with namespace) from the given
// components. Qdrant accepts UUID identifiers, and since it is deterministic,
// redelivering the same fragment generates the same point: upsert is idempotent
// and does not duplicate data.
//
// SHA-1 is used here because it is part of the UUID v5 specification, not as a
// security primitive.
func DeterministicPointID(parts ...string) string {
	h := sha1.New()
	_, _ = h.Write(uuidDNSNamespace[:])
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		// Separator so that ("ab","c") and ("a","bc") do not collide.
		_, _ = h.Write([]byte{0x1f})
	}
	sum := h.Sum(nil)

	var u [16]byte
	copy(u[:], sum[:16])
	u[6] = (u[6] & 0x0f) | 0x50 // version 5
	u[8] = (u[8] & 0x3f) | 0x80 // RFC 4122 variant

	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}
