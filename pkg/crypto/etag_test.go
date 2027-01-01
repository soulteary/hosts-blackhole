package crypto

import "testing"

func TestETag(t *testing.T) {
	if got := ETag([]byte("abc")); got != "W/900150983cd24fb0d6963f7d28e17f72" {
		t.Errorf("unexpected cache tag %q", got)
	}
}
