package makecmd

import (
	"os"
	"path/filepath"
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

// TestUpdateCryptImports protects handwritten methods during hook regeneration.
func TestUpdateCryptImports(t *testing.T) {
	for _, tc := range []struct{ name, legacy, current, custom, wantErr string }{
		{name: "vanity", legacy: `"goforj.dev/crypt"`},
		{name: "original", legacy: `"github.com/goforj/crypt"`},
		{name: "unused alias", legacy: `old "goforj.dev/crypt"`},
		{name: "used alias", legacy: `old "goforj.dev/crypt"`, custom: "old"},
		{name: "used default", legacy: `"goforj.dev/crypt"`, custom: "crypt", wantErr: "alias goforj.dev/crypt"},
		{name: "v2 alias", legacy: `"goforj.dev/crypt"`, current: `secure "goforj.dev/crypt/v2"`, custom: "crypt"},
		{name: "blank", current: `_ "goforj.dev/crypt/v2"`, wantErr: "named import"},
		{name: "dot", current: `. "goforj.dev/crypt/v2"`, wantErr: "named import"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "widget.go")
			src := `package models
import (
	"gorm.io/gorm"
	` + tc.legacy + `
	` + tc.current + `
)

// Widget maps to the widgets table.
type Widget struct { Encrypt null.String }

// AfterFind GORM hook.
func (s *Widget) AfterFind(tx *gorm.DB) error {
	_, err := crypt.Decrypt(s.Encrypt.String)
	return err
}
`
			if tc.custom != "" {
				src += "func read(token string)(string,error){return " + tc.custom + ".Decrypt(token)}\n"
			}
			if err := os.WriteFile(path, []byte(src), 0644); err != nil {
				t.Fatal(err)
			}
			def := ModelDefinition{
				ModelName:  "Widget",
				Fields:     []FieldDefinition{{Name: "Encrypt", Type: "null.String"}},
				Imports:    map[string]bool{cryptImportPath: true, "gorm.io/gorm": true},
				HookSource: buildHookSource("Widget", []HookField{{Name: "Encrypt", Nullable: true, Encrypt: true}}),
			}
			var first string
			for pass := range 2 {
				err := updateModelFile(path, def)
				b, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				got := string(b)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) || got != src {
						t.Fatalf("expected %s and unchanged file, got %v\n%s", tc.wantErr, err, got)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if pass == 1 && first != got {
					t.Fatalf("regeneration changed the model:\n%s\n%s", first, got)
				}
				first = got
				if strings.Count(got, "// AfterFind GORM hook.") != 1 || !strings.Contains(got, "table.\ntype Widget") {
					t.Fatalf("misplaced comments:\n%s", got)
				}
				q := "crypt"
				if tc.current != "" {
					q = "secure"
				}
				if strings.Count(got, cryptImportPath) != 1 || strings.Count(got, q+".Decrypt[string](value)") != 1 || !strings.Contains(got, "s.Encrypt.Valid") || strings.Contains(got, tc.legacy) != (tc.custom != "") {
					t.Fatalf("unexpected model:\n%s", got)
				}
			}
		})
	}
}
