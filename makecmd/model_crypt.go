package makecmd

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"strings"

	"goforj.dev/internal/dbscaffold"
	"goforj.dev/str/v3"
	"golang.org/x/tools/go/ast/astutil"
)

// addTransforms installs native hooks only on a newly scaffolded model.
func (c *ModelCmd) addTransforms(path string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return err
	}
	row, err := findModelStruct(file, c.modelName())
	if err != nil {
		return err
	}
	encrypt, compress := parseFieldSelectors(c.Encrypt), parseFieldSelectors(c.Compress)
	fields := []HookField{}
	for _, field := range row.Fields.List {
		name := field.Names[0].Name
		key := normalizeSelector(name)
		hook := HookField{Name: name, Encrypt: encrypt[key], Compress: compress[key]}
		if !hook.Encrypt && !hook.Compress {
			continue
		}
		delete(encrypt, key)
		delete(compress, key)
		typ := field.Type
		if ptr, ok := typ.(*ast.StarExpr); ok {
			hook.Nullable = true
			typ = ptr.X
		}
		if t, ok := typ.(*ast.Ident); !ok || t.Name != "string" {
			return fmt.Errorf("%s requires a string field", name)
		}
		fields = append(fields, hook)
	}
	if len(encrypt)+len(compress) > 0 || len(fields) == 0 {
		return fmt.Errorf("unknown model field in --encrypt or --compress")
	}
	library, err := dbscaffold.Detect(".", dbscaffold.Standalone)
	if err != nil {
		return err
	}
	for _, pkg := range []string{"context", library.ORM()} {
		astutil.AddImport(fset, file, pkg)
	}
	for _, f := range fields {
		if f.Encrypt {
			astutil.AddImport(fset, file, "goforj.dev/crypt/v2")
		}
		if f.Compress {
			astutil.AddImport(fset, file, "github.com/klauspost/compress/zstd")
			if !f.Encrypt {
				astutil.AddImport(fset, file, "encoding/base64")
			}
		}
	}
	var out strings.Builder
	if err := format.Node(&out, fset, file); err != nil {
		return err
	}
	data, err := format.Source([]byte(out.String() + "\n" + buildHookSource(c.modelName(), fields)))
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

// HookField describes a model field that needs generated hook behavior.
type HookField struct {
	Name     string
	Nullable bool
	Encrypt  bool
	Compress bool
}

// parseFieldSelectors normalizes a list of field selectors into a set.
func parseFieldSelectors(values []string) map[string]bool {
	result := map[string]bool{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			normalized := normalizeSelector(part)
			if normalized == "" {
				continue
			}
			result[normalized] = true
		}
	}
	return result
}

// normalizeSelector converts a field selector to a canonical form.
func normalizeSelector(value string) string {
	trimmed := str.Of(value).TrimSpace().String()
	if trimmed == "" {
		return ""
	}
	return str.Of(trimmed).Snake().ToLower().String()
}

// findModelStruct locates the struct type for a model name.
func findModelStruct(file *ast.File, modelName string) (*ast.StructType, error) {
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if !ok || typeSpec.Name.Name != modelName {
				continue
			}
			structType, ok := typeSpec.Type.(*ast.StructType)
			if !ok {
				return nil, fmt.Errorf("type %q is not a struct", modelName)
			}
			return structType, nil
		}
	}
	return nil, fmt.Errorf("model struct %q not found", modelName)
}

// buildHookSource renders hook methods for encryption and compression.
func buildHookSource(modelName string, fields []HookField) string {
	if len(fields) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("// BeforeSave applies configured storage transforms.\n")
	sb.WriteString(fmt.Sprintf("func (s *%s) BeforeSave(context.Context, orm.DB) (err error) {\n", modelName))
	for _, field := range fields {
		writeBeforeSaveHook(&sb, field)
	}
	sb.WriteString("\treturn nil\n")
	sb.WriteString("}\n\n")

	sb.WriteString("// AfterFind restores application values from storage.\n")
	sb.WriteString(fmt.Sprintf("func (s *%s) AfterFind(context.Context, orm.DB) (err error) {\n", modelName))
	for _, field := range fields {
		writeAfterFindHook(&sb, field)
	}
	sb.WriteString("\treturn nil\n")
	sb.WriteString("}\n")

	fmt.Fprintf(&sb, "\n// AfterSave restores the caller's plaintext after persistence.\nfunc (s *%s) AfterSave(ctx context.Context,db orm.DB) error {return s.AfterFind(ctx,db)}\n", modelName)
	return sb.String()
}

// writeBeforeSaveHook emits BeforeSave logic for a field.
func writeBeforeSaveHook(sb *strings.Builder, field HookField) {
	valueExpr := "s." + field.Name
	assignExpr := "s." + field.Name + " = value"
	guard := valueExpr + " != \"\""
	if field.Nullable {
		valueExpr = "*" + valueExpr
		assignExpr = "s." + field.Name + " = &value"
		guard = "s." + field.Name + " != nil"
	}

	sb.WriteString(fmt.Sprintf("\tif %s {\n", guard))
	sb.WriteString(fmt.Sprintf("\t\tvalue := %s\n", valueExpr))

	plaintext := "value"
	if field.Compress {
		sb.WriteString("\t\tencoder, err := zstd.NewWriter(nil)\n")
		sb.WriteString("\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n")
		sb.WriteString("\t\tdefer encoder.Close()\n")
		sb.WriteString("\t\tcompressed := encoder.EncodeAll([]byte(value), nil)\n")
		if field.Encrypt {
			plaintext = "compressed"
		} else {
			sb.WriteString("\t\tvalue = base64.StdEncoding.EncodeToString(compressed)\n")
		}
	}

	if field.Encrypt {
		fmt.Fprintf(sb, "\t\tencrypted, err := crypt.Encrypt(%s)\n", plaintext)
		sb.WriteString("\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n")
		sb.WriteString("\t\tvalue = encrypted\n")
	}

	sb.WriteString(fmt.Sprintf("\t\t%s\n", assignExpr))
	sb.WriteString("\t}\n")
}

// writeAfterFindHook emits AfterFind logic for a field.
func writeAfterFindHook(sb *strings.Builder, field HookField) {
	valueExpr := "s." + field.Name
	assignExpr := "s." + field.Name + " = value"
	guard := valueExpr + " != \"\""
	if field.Nullable {
		valueExpr = "*" + valueExpr
		assignExpr = "s." + field.Name + " = &value"
		guard = "s." + field.Name + " != nil"
	}

	sb.WriteString(fmt.Sprintf("\tif %s {\n", guard))
	sb.WriteString(fmt.Sprintf("\t\tvalue := %s\n", valueExpr))

	if field.Encrypt && !field.Compress {
		sb.WriteString("\t\tdecrypted, err := crypt.Decrypt[string](value)\n")
		sb.WriteString("\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n")
		sb.WriteString("\t\tvalue = decrypted\n")
	}

	if field.Compress {
		if field.Encrypt {
			sb.WriteString("\t\traw, err := crypt.Decrypt[[]byte](value)\n")
		} else {
			sb.WriteString("\t\traw, err := base64.StdEncoding.DecodeString(value)\n")
		}
		sb.WriteString("\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n")
		sb.WriteString("\t\tdecoder, err := zstd.NewReader(nil)\n")
		sb.WriteString("\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n")
		sb.WriteString("\t\tdefer decoder.Close()\n")
		sb.WriteString("\t\tdecompressed, err := decoder.DecodeAll(raw, nil)\n")
		sb.WriteString("\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n")
		sb.WriteString("\t\tvalue = string(decompressed)\n")
	}

	sb.WriteString(fmt.Sprintf("\t\t%s\n", assignExpr))
	sb.WriteString("\t}\n")
}
