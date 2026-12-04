package upstream

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// HeaderUpstreamUnits is an internal response header an adapter may set when the
// vendor reports an authoritative billable unit count (e.g. Volcengine's
// usage.text_words). The API layer consumes it to override its request-side
// estimate and strips it before the response reaches the client.
const HeaderUpstreamUnits = "X-Router-Upstream-Units"

// newRequestID returns a random RFC 4122 version 4 UUID for vendor request-id
// headers. Vendors use it for support lookups, so uniqueness matters more than
// unpredictability; on entropy failure we still return a well-formed value.
func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "00000000-0000-4000-8000-" + hex.EncodeToString(b[10:16])
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
