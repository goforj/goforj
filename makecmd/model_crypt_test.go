package makecmd

import (
	"strings"
	"testing"
)

// TestCryptHooks checks the storage format for each combination of flags.
func TestCryptHooks(t *testing.T) {
	src := buildHookSource("Widget", []HookField{
		{Name: "Note", Encrypt: true},
		{Name: "Payload", Nullable: true, Encrypt: true, Compress: true},
		{Name: "Body", Compress: true},
	})
	for _, call := range []string{"crypt.Encrypt(value)", "crypt.Encrypt(compressed)", "crypt.Decrypt[string](value)", "crypt.Decrypt[[]byte](value)", "base64.StdEncoding.DecodeString(value)", "base64.StdEncoding.EncodeToString(compressed)"} {
		if strings.Count(src, call) != 1 {
			t.Errorf("expected one %s in %s", call, src)
		}
	}
}
