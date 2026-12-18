package makecmd

import (
	"database/sql"
	_ "embed"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/goforj/null/v6"
	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/dbscaffold"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/str/v3"
	"golang.org/x/tools/go/ast/astutil"
	"gopkg.in/yaml.v3"
)

// Model generator constants define default names and relationship syntax tokens.
const (
	// defaultModelPackage is the fallback package name for generated models.
	defaultModelPackage   = "models"
	internalPackagePrefix = "internal"
	moduleLinePrefix      = "module "
	defaultIDFieldName    = "Id"
	cryptImportPath       = "goforj.dev/crypt/v2"

	relationshipTypePoly       = "poly"
	relationshipTypeManyToMany = "many-many"
	relationshipTypeOneToMany  = "1-many"
	relationshipViaSeparator   = " via "
	relationshipArrowSeparator = "->"
	relationshipTokenSeparator = " "
	relationshipKeySeparator   = ":"
)

// ModelCmd generates models and repository helpers from database tables.
type ModelCmd struct {
	Native        bool
	Config        string
	Table         string
	Output        string
	Package       string
	Encrypt       []string
	Compress      []string
	Remove        bool
	DryRun        bool
	Diff          bool
	Open          bool
	NoOpen        bool
	MakeOpen      string
	EditorCommand string

	openDatabase func() (*sql.DB, string, error)
	ormSource    func() (string, string, error)
}

// NewModelCmd defers opening the App database until a command needs to inspect its schema.
func NewModelCmd(openDatabase func() (*sql.DB, string, error)) *ModelCmd {
	return &ModelCmd{openDatabase: openDatabase}
}

// Define declares CLI metadata for this command.
func (c *ModelCmd) Define(cmd *command.Command) {
	cmd.Name("make:model").Summary("Create a new model")
	cmd.Description(c.Help())
	cmd.Flag(&c.Native).Help("Generate a native ORM model and package queries without a repository. Repeats preserve model fields and refresh bindings.")
	cmd.Flag(&c.Config).Help("Optional path to YAML relationship config").Default(".db-relationships.yaml")
	cmd.Arg(&c.Table).Help("Table name to generate model for")
	cmd.Flag(&c.Output).Help("Directory to write the model to").Default("./internal/models")
	cmd.Flag(&c.Package).Help("Package under internal to write the model to").Short('p')
	cmd.Flag(&c.Encrypt).Help("Comma-separated column or field names to encrypt").Name("encrypt")
	cmd.Flag(&c.Compress).Help("Comma-separated column or field names to compress").Name("compress")
	cmd.Flag(&c.Remove).Help("Remove the generated model file and repository wiring instead of creating it.")
	cmd.Flag(&c.DryRun).Help("Preview creation or removal without writing files.")
	cmd.Flag(&c.Diff).Help("Preview creation with source changes without writing files.")
	cmd.Flag(&c.Open).Short('o').Help("Open the generated model in your editor.")
	cmd.Flag(&c.NoOpen).Help("Do not open the generated model, even when FORJ_MAKE_OPEN would.")
	cmd.Flag(&c.MakeOpen).Env("FORJ_MAKE_OPEN").Default("never").Hidden()
	cmd.Flag(&c.EditorCommand).Name("editor").Env("FORJ_EDITOR").Hidden()
}

// Help defines extended CLI help for this command.
func (*ModelCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:model", "users"),
		maker.CommandExample("make:model", "posts", "--package", "blog", "--native"),
	)
}

// ColumnInfo describes a database column discovered during model generation.
type ColumnInfo struct {
	Column        string
	DataType      string
	IsNullable    string
	ColumnType    string
	ColumnKey     null.String
	ColumnDefault null.String
}

// FieldDefinition describes a Go struct field generated for a model.
type FieldDefinition struct {
	Name string
	Type string
	Tags string
}

// ModelDefinition contains all data needed to render or update a model file.
type ModelDefinition struct {
	ModelName           string
	TableName           string
	Fields              []FieldDefinition
	Imports             map[string]bool
	RelationshipStrings []string
	PackageName         string
	HookSource          string
}

// FieldDirective records requested generated behavior for a field.
type FieldDirective struct {
	Encrypt  bool
	Compress bool
}

// HookField describes a model field that needs generated hook behavior.
type HookField struct {
	Name     string
	Nullable bool
	Encrypt  bool
	Compress bool
}

// Relationship describes a generated relationship field and its key mapping.
type Relationship struct {
	Type          string
	LocalKey      string
	RemoteTable   string
	RemoteKey     string
	JoinTable     string
	JoinLocalKey  string
	JoinRemoteKey string
	FieldName     string
	PolyName      string
	PolyValue     string
	PolyIDKey     string
	PolyTypeKey   string
}

// RelationshipConfig maps table names to relationship declarations.
type RelationshipConfig map[string][]string

// Run executes the make:model command.
func (c *ModelCmd) Run() error {
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
	}
	if err := c.checkModelMode(); err != nil {
		return err
	}
	if c.Remove {
		return c.remove()
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	var plan makerPlan
	generate := c.run
	if c.Native {
		generate = c.runNative
	}
	updated, filename, err := generate(&plan)
	if err != nil {
		return err
	}

	if c.DryRun || c.Diff {
		return plan.preview("Model · "+c.Table, c.Diff)
	}
	if err := plan.apply(); err != nil {
		return err
	}
	if updated {
		console.Successf("updated model %s", filename)
	} else {
		console.Successf("generated model %s", filename)
	}
	return maker.MaybeOpenGeneratedFile(maker.GeneratedFileOpenOptions{
		Path:          filename,
		Line:          1,
		Open:          c.Open,
		NoOpen:        c.NoOpen,
		Mode:          c.MakeOpen,
		EditorCommand: c.EditorCommand,
	})
}

// remove deletes the generated artifact and its conventional registration when requested.
func (c *ModelCmd) remove() error {
	modelName := c.modelName()
	if modelName == "" {
		return fmt.Errorf("model table cannot be empty")
	}

	outputPath := filepath.Join(c.outputDir(), str.Of(modelName).Snake().String()+".go")
	var plan makerPlan
	if err := c.planRepositoryProvider(&plan, modelName); err != nil {
		return err
	}
	return plan.finishRemoval(outputPath, c.DryRun)
}

// modelName derives the generated Go type from the selected table.
func (c *ModelCmd) modelName() string {
	table := str.Of(c.Table).TrimSpace().String()
	if table == "" {
		return ""
	}
	return str.Of(table).Singular().Pascal().String()
}

// run executes model generation and returns whether it updated an existing file.
func (c *ModelCmd) run(plan *makerPlan) (bool, string, error) {
	sqlDB, driver, err := c.openDatabase()
	if err != nil {
		return false, "", err
	}
	columns, err := c.inspectTable(sqlDB, driver, c.Table)
	if err != nil {
		return false, "", err
	}
	if len(columns) == 0 {
		return false, "", c.missingTableError(sqlDB, driver, c.Table)
	}

	relConfig, err := c.parseRelationshipConfig()
	if err != nil {
		return false, "", err
	}
	if err := validateRelationshipKeys(sqlDB, relConfig, driver); err != nil {
		return false, "", fmt.Errorf("relationship config validation failed: %w", err)
	}

	directives, err := c.fieldDirectives(columns)
	if err != nil {
		return false, "", err
	}

	def, err := c.buildModelDefinition(c.Table, columns, relConfig, directives)
	if err != nil {
		return false, "", err
	}
	def.PackageName = c.packageName()
	dbImportPath, err := c.databaseImportPath()
	if err != nil {
		return false, "", err
	}
	def.Imports[dbImportPath] = true
	def.Imports["gorm.io/gorm"] = true

	outputDir := c.outputDir()
	if err := maker.ValidateBehaviorDestination(outputDir); err != nil {
		return false, "", err
	}

	filename := filepath.Join(outputDir, str.Of(def.ModelName).Snake().String()+".go")
	_, statErr := os.Stat(filename)
	isUpdate := statErr == nil
	if isUpdate {
		if err := plan.updateModelFile(filename, def); err != nil {
			return false, "", err
		}
	} else {
		scoped, err := dbscaffold.HasScopedConnections(".")
		if err != nil && !os.IsNotExist(err) {
			return false, "", fmt.Errorf("inspect database scaffold: %w", err)
		}
		if !scoped {
			return false, "", fmt.Errorf("run forj render to update the database scaffold before creating a repository")
		}
		src, err := c.renderModel(def)
		if err != nil {
			return false, "", err
		}
		if _, err := plan.createSource("Model", filename, []byte(src)); err != nil {
			return false, "", err
		}
	}

	if err := c.planRepositoryProvider(plan, def.ModelName); err != nil {
		return false, "", err
	}

	return isUpdate, filename, nil
}

// parseRelationshipConfig reads the relationship YAML file into structures.
func (c *ModelCmd) parseRelationshipConfig() (map[string][]Relationship, error) {
	if c.Config == "" {
		return nil, nil
	}
	data, err := os.ReadFile(c.Config)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var raw RelationshipConfig
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	result := make(map[string][]Relationship)
	for table, rels := range raw {
		for _, line := range rels {
			parts := strings.SplitN(line, relationshipTokenSeparator, 2)
			if len(parts) != 2 {
				return nil, fmt.Errorf("invalid relationship line %q", line)
			}
			relType := str.Of(parts[0]).TrimSpace().String()
			segments := strings.SplitN(str.Of(parts[1]).TrimSpace().String(), relationshipViaSeparator, 2)
			arrow := str.Of(segments[0]).TrimSpace().String()
			arrowParts := strings.SplitN(arrow, relationshipArrowSeparator, 2)
			if len(arrowParts) != 2 {
				return nil, fmt.Errorf("invalid relationship arrow %q", line)
			}
			localKey := str.Of(arrowParts[0]).TrimSpace().String()
			rightTokens := strings.Fields(str.Of(arrowParts[1]).TrimSpace().String())
			if len(rightTokens) == 0 {
				return nil, fmt.Errorf("invalid relationship target %q", line)
			}
			targetParts := strings.SplitN(rightTokens[0], relationshipKeySeparator, 2)
			if len(targetParts) != 2 {
				return nil, fmt.Errorf("invalid relationship target %q", line)
			}
			rel := Relationship{
				Type:        relType,
				LocalKey:    localKey,
				RemoteTable: str.Of(targetParts[0]).TrimSpace().String(),
				RemoteKey:   str.Of(targetParts[1]).TrimSpace().String(),
			}
			if relType == relationshipTypePoly {
				idTypeParts := strings.Split(localKey, ",")
				if len(idTypeParts) != 2 {
					return nil, fmt.Errorf("invalid polymorphic keys %q", line)
				}
				rel.PolyIDKey = str.Of(idTypeParts[0]).TrimSpace().String()
				rel.PolyTypeKey = str.Of(idTypeParts[1]).TrimSpace().String()
				rel.PolyValue = str.Of(rel.RemoteTable).TrimSpace().String()
				if len(rightTokens) > 1 {
					for i := 1; i < len(rightTokens); i++ {
						if rightTokens[i] == "as" && i+1 < len(rightTokens) {
							rel.PolyName = rightTokens[i+1]
							i++
							continue
						}
						if strings.HasPrefix(rightTokens[i], "value=") {
							rel.PolyValue = str.Of(rightTokens[i]).TrimPrefix("value=").TrimSpace().String()
						}
					}
				}
			}
			if relType == relationshipTypeManyToMany && len(segments) != 2 {
				return nil, fmt.Errorf("missing join table in relationship %q", line)
			}
			if len(segments) == 2 {
				viaParts := strings.Split(str.Of(segments[1]).TrimSpace().String(), relationshipKeySeparator)
				if len(viaParts) < 2 {
					return nil, fmt.Errorf("invalid join clause %q", line)
				}
				if len(viaParts) >= 2 {
					rel.JoinTable = str.Of(viaParts[0]).TrimSpace().String()
					rel.JoinLocalKey = str.Of(viaParts[1]).TrimSpace().String()
					if len(viaParts) >= 3 {
						rel.JoinRemoteKey = str.Of(viaParts[2]).TrimSpace().String()
					}
				}
			}
			result[table] = append(result[table], rel)
		}
	}
	return result, nil
}

// inspectTable returns the column metadata for a table.
func (c *ModelCmd) inspectTable(db *sql.DB, driver, table string) ([]ColumnInfo, error) {
	if driver == "sqlite" || driver == "sqlite3" {
		return inspectSQLiteTable(db, table)
	}
	schema, err := currentSchema(db, driver)
	if err != nil {
		return nil, err
	}
	query := `SELECT COLUMN_NAME, DATA_TYPE, IS_NULLABLE, COLUMN_TYPE, COLUMN_KEY, COLUMN_DEFAULT FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`
	args := []any{schema, table}
	if driver == "postgres" {
		query = `SELECT column_name, data_type, is_nullable, udt_name, NULL::text AS column_key, column_default FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 ORDER BY ordinal_position`
	}
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cols []ColumnInfo
	for rows.Next() {
		var col ColumnInfo
		if err := rows.Scan(&col.Column, &col.DataType, &col.IsNullable, &col.ColumnType, &col.ColumnKey, &col.ColumnDefault); err != nil {
			return nil, err
		}
		cols = append(cols, col)
	}
	return cols, nil
}

// missingTableError builds an error when a table is missing or empty.
func (c *ModelCmd) missingTableError(db *sql.DB, driver, table string) error {
	exists, err := c.tableExists(db, driver, table)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("table %q has no columns", table)
	}

	hint := c.tableNameHint(db, driver, table)
	if hint != "" {
		return fmt.Errorf("table %q not found (did you mean %q?)", table, hint)
	}
	return fmt.Errorf("table %q not found", table)
}

// tableExists reports whether the table exists in the current database.
func (c *ModelCmd) tableExists(db *sql.DB, driver, table string) (bool, error) {
	if driver == "sqlite" || driver == "sqlite3" {
		return sqliteTableExists(db, table)
	}
	schema, err := currentSchema(db, driver)
	if err != nil {
		return false, err
	}
	var count int
	query := `SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`
	args := []any{schema, table}
	if driver == "postgres" {
		query = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = $1 AND table_name = $2`
	}
	if err := db.QueryRow(query, args...).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// tableNameHint returns a pluralized/singularized hint when available.
func (c *ModelCmd) tableNameHint(db *sql.DB, driver, table string) string {
	singular := str.Of(table).Singular().String()
	if singular != table {
		if ok, _ := c.tableExists(db, driver, singular); ok {
			return singular
		}
	}
	plural := str.Of(table).Plural().String()
	if plural != table {
		if ok, _ := c.tableExists(db, driver, plural); ok {
			return plural
		}
	}
	return ""
}

// inspectSQLiteTable returns column metadata for a SQLite table.
func inspectSQLiteTable(db *sql.DB, table string) ([]ColumnInfo, error) {
	query := fmt.Sprintf("PRAGMA table_info(%s)", table)
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cols []ColumnInfo
	for rows.Next() {
		var (
			cid     int
			name    string
			colType string
			notnull int
			def     sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &colType, &notnull, &def, &pk); err != nil {
			return nil, err
		}
		dataType := sqliteDataType(colType)
		nullable := "YES"
		if notnull == 1 {
			nullable = "NO"
		}
		columnKey := null.NewString("", false)
		if pk == 1 {
			columnKey = null.StringFrom("PRI")
		}
		cols = append(cols, ColumnInfo{
			Column:        name,
			DataType:      dataType,
			IsNullable:    nullable,
			ColumnType:    colType,
			ColumnKey:     columnKey,
			ColumnDefault: null.NewString(def.String, def.Valid),
		})
	}
	return cols, nil
}

// sqliteTableExists reports whether a SQLite table exists.
func sqliteTableExists(db *sql.DB, table string) (bool, error) {
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name = ?", table).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// sqliteTableColumnNames returns the column names for a SQLite table.
func sqliteTableColumnNames(db *sql.DB, table string) ([]string, error) {
	query := fmt.Sprintf("PRAGMA table_info(%s)", table)
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var (
			cid     int
			name    string
			colType string
			notnull int
			def     sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &colType, &notnull, &def, &pk); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

// sqliteDataType normalizes the SQLite column type to a base name.
func sqliteDataType(typeName string) string {
	base := str.Of(typeName).Before("(").TrimSpace().String()
	if base == "" {
		base = typeName
	}
	return str.Of(base).TrimSpace().ToLower().String()
}

// buildModelDefinition constructs fields, tags, and relationships for a model.
func (c *ModelCmd) buildModelDefinition(table string, columns []ColumnInfo, relMap map[string][]Relationship, directives map[string]FieldDirective) (ModelDefinition, error) {
	modelName := str.Of(table).Singular().Pascal().String()
	fields := []FieldDefinition{}
	imports := map[string]bool{}
	usedNames := map[string]bool{}
	hookFields := []HookField{}

	// Column field definitions
	for _, col := range columns {
		fieldName := str.Of(col.Column).Pascal().String()
		goType, imp := sqlTypeToGoType(col)
		if imp != "" {
			imports[imp] = true
		}
		forjTag := buildForjTag(directives[col.Column])
		tags := fmt.Sprintf("gorm:\"column:%s\" json:\"%s\"", col.Column, col.Column)
		if forjTag != "" {
			tags = tags + " " + forjTag
		}
		fields = append(fields, FieldDefinition{
			Name: fieldName,
			Type: goType,
			Tags: tags,
		})
		usedNames[fieldName] = true

		if directives[col.Column].Encrypt || directives[col.Column].Compress {
			nullable, ok := isNullableStringType(goType)
			if !ok {
				return ModelDefinition{}, fmt.Errorf("field %q must be string or null.String for encrypt/compress", col.Column)
			}
			hookFields = append(hookFields, HookField{
				Name:     fieldName,
				Nullable: nullable,
				Encrypt:  directives[col.Column].Encrypt,
				Compress: directives[col.Column].Compress,
			})
		}
	}

	// Relationship field definitions
	if rels, ok := relMap[table]; ok {
		remoteCounts := map[string]int{}
		for _, rel := range rels {
			key := rel.RemoteTable + ":" + rel.Type
			remoteCounts[key]++
		}
		for i, rel := range rels {
			relatedModel := str.Of(rel.RemoteTable).Singular().Pascal().String()
			var fieldType, fieldName, foreignKeyField, referenceField string
			var joinTable, joinLocalField, joinRemoteField string

			// Find struct field names for given SQL columns
			localStructField := findStructFieldName(columns, rel.LocalKey)
			referenceField = defaultIDFieldName // default fallback

			if rel.Type == relationshipTypeManyToMany {
				fieldType = "[]*" + relatedModel
				fieldName = str.Of(relatedModel).Plural().Pascal().String()
				foreignKeyField = localStructField
				referenceField = str.Of(rel.RemoteKey).Pascal().String()
				joinTable = rel.JoinTable
				joinLocalField = str.Of(rel.JoinLocalKey).Pascal().String()
				joinRemoteField = str.Of(rel.JoinRemoteKey).Pascal().String()
			} else if rel.Type == relationshipTypeOneToMany {
				// Parent (this model) has many children
				fieldType = "[]*" + relatedModel
				fieldName = str.Of(relatedModel).Plural().Pascal().String()
				foreignKeyField = str.Of(rel.RemoteKey).Pascal().String() // child model FK
				referenceField = localStructField                         // this model PK
			} else if rel.Type == relationshipTypePoly {
				fieldType = "[]*" + relatedModel
				fieldName = str.Of(relatedModel).Plural().Pascal().String()
				if rel.PolyName != "" {
					fieldName = rel.PolyName
				}
			} else {
				// Parent (this model) has one child
				fieldType = "*" + relatedModel
				fieldName = relatedModel
				foreignKeyField = localStructField
				referenceField = str.Of(rel.RemoteKey).Pascal().String()
			}

			if remoteCounts[rel.RemoteTable+":"+rel.Type] > 1 || usedNames[fieldName] {
				fieldName = disambiguateRelationshipFieldName(rel, fieldName)
			}
			if usedNames[fieldName] {
				fieldName = uniqueRelationshipFieldName(fieldName, usedNames)
			}
			usedNames[fieldName] = true
			rels[i].FieldName = fieldName

			tag := ""
			if rel.Type == relationshipTypeManyToMany {
				tag = fmt.Sprintf("gorm:\"many2many:%s;joinForeignKey:%s;joinReferences:%s;foreignKey:%s;references:%s\" json:\"%s\"",
					joinTable, joinLocalField, joinRemoteField, foreignKeyField, referenceField, str.Of(fieldName).Snake().String())
			} else if rel.Type == relationshipTypePoly {
				polyName := rel.PolyName
				if polyName == "" {
					polyName = fieldName
				}
				polyTypeField := str.Of(rel.PolyTypeKey).Pascal().String()
				polyIDField := str.Of(rel.PolyIDKey).Pascal().String()
				if rel.PolyValue != "" {
					tag = fmt.Sprintf("gorm:\"polymorphic:%s;polymorphicValue:%s;polymorphicType:%s;polymorphicId:%s\" json:\"%s\"",
						polyName, rel.PolyValue, polyTypeField, polyIDField, str.Of(fieldName).Snake().String())
				} else {
					tag = fmt.Sprintf("gorm:\"polymorphic:%s;polymorphicType:%s;polymorphicId:%s\" json:\"%s\"",
						polyName, polyTypeField, polyIDField, str.Of(fieldName).Snake().String())
				}
			} else {
				tag = fmt.Sprintf("gorm:\"foreignKey:%s;references:%s\" json:\"%s\"",
					foreignKeyField, referenceField, str.Of(fieldName).Snake().String())
			}
			fields = append(fields, FieldDefinition{
				Name: fieldName,
				Type: fieldType,
				Tags: tag,
			})
		}
		relMap[table] = rels
	}

	relationshipStrings := generateNestedRelationshipPaths(table, relMap, nil, "")
	hookSource := buildHookSource(modelName, hookFields)
	if hookSource != "" {
		if usesEncrypt(hookFields) {
			imports[cryptImportPath] = true
		}
		if usesCompress(hookFields) {
			imports["github.com/klauspost/compress/zstd"] = true
			imports["strings"] = true
			if usesCompressionOnly(hookFields) {
				imports["encoding/base64"] = true
			}
		}
	}

	return ModelDefinition{
		ModelName:           modelName,
		TableName:           table,
		Fields:              fields,
		Imports:             imports,
		RelationshipStrings: relationshipStrings,
		HookSource:          hookSource,
	}, nil
}

// fieldDirectives maps configured field selectors to column directives.
func (c *ModelCmd) fieldDirectives(columns []ColumnInfo) (map[string]FieldDirective, error) {
	encryptSelectors := parseFieldSelectors(c.Encrypt)
	compressSelectors := parseFieldSelectors(c.Compress)
	directives := make(map[string]FieldDirective)
	matchedEncrypt := make(map[string]bool)
	matchedCompress := make(map[string]bool)

	for _, col := range columns {
		key := normalizeSelector(col.Column)
		dir := FieldDirective{}
		if encryptSelectors[key] {
			dir.Encrypt = true
			matchedEncrypt[key] = true
		}
		if compressSelectors[key] {
			dir.Compress = true
			matchedCompress[key] = true
		}
		if dir.Encrypt || dir.Compress {
			directives[col.Column] = dir
		}
	}

	for selector := range encryptSelectors {
		if !matchedEncrypt[selector] {
			return nil, fmt.Errorf("unknown encrypt field %q", selector)
		}
	}
	for selector := range compressSelectors {
		if !matchedCompress[selector] {
			return nil, fmt.Errorf("unknown compress field %q", selector)
		}
	}

	return directives, nil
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

// buildForjTag renders the forj tag for directives.
func buildForjTag(directive FieldDirective) string {
	parts := []string{}
	if directive.Encrypt {
		parts = append(parts, "encrypt")
	}
	if directive.Compress {
		parts = append(parts, "compress")
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("forj:%q", strings.Join(parts, ","))
}

// isNullableStringType returns whether the Go type is a nullable string and supported.
func isNullableStringType(goType string) (bool, bool) {
	switch goType {
	case "string":
		return false, true
	case "null.String":
		return true, true
	default:
		return false, false
	}
}

// buildHookSource renders hook methods for encryption and compression.
func buildHookSource(modelName string, fields []HookField) string {
	if len(fields) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("// Model hooks\n//\n// BeforeSave GORM hook.\n")
	sb.WriteString(fmt.Sprintf("func (s *%s) BeforeSave(tx *gorm.DB) (err error) {\n", modelName))
	for _, field := range fields {
		writeBeforeSaveHook(&sb, field)
	}
	sb.WriteString("\treturn nil\n")
	sb.WriteString("}\n\n")

	sb.WriteString("// AfterFind GORM hook.\n")
	sb.WriteString(fmt.Sprintf("func (s *%s) AfterFind(tx *gorm.DB) (err error) {\n", modelName))
	for _, field := range fields {
		writeAfterFindHook(&sb, field)
	}
	sb.WriteString("\treturn nil\n")
	sb.WriteString("}\n")

	return sb.String()
}

// writeBeforeSaveHook emits BeforeSave logic for a field.
func writeBeforeSaveHook(sb *strings.Builder, field HookField) {
	valueExpr := "s." + field.Name
	assignExpr := "s." + field.Name + " = value"
	guard := valueExpr + " != \"\""
	if field.Nullable {
		valueExpr = valueExpr + ".String"
		assignExpr = "s." + field.Name + ".String = value"
		guard = "s." + field.Name + ".Valid"
	}

	sb.WriteString(fmt.Sprintf("\tif %s {\n", guard))
	sb.WriteString(fmt.Sprintf("\t\tvalue := %s\n", valueExpr))

	plaintext := "value"
	if field.Compress {
		sb.WriteString("\t\tencoder, err := zstd.NewWriter(nil)\n")
		sb.WriteString("\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n")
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
		valueExpr = valueExpr + ".String"
		assignExpr = "s." + field.Name + ".String = value"
		guard = "s." + field.Name + ".Valid"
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
		sb.WriteString("\t\tvalue = strings.TrimSpace(string(decompressed))\n")
	}

	sb.WriteString(fmt.Sprintf("\t\t%s\n", assignExpr))
	sb.WriteString("\t}\n")
}

// usesEncrypt reports whether any field uses encryption.
func usesEncrypt(fields []HookField) bool {
	for _, field := range fields {
		if field.Encrypt {
			return true
		}
	}
	return false
}

// usesCompress reports whether any field uses compression.
func usesCompress(fields []HookField) bool {
	for _, field := range fields {
		if field.Compress {
			return true
		}
	}
	return false
}

// usesCompressionOnly reports whether any field uses compression without encryption.
func usesCompressionOnly(fields []HookField) bool {
	for _, field := range fields {
		if field.Compress && !field.Encrypt {
			return true
		}
	}
	return false
}

// updateModelFile updates only the model struct in an existing file.
func (plan *makerPlan) updateModelFile(path string, def ModelDefinition) error {
	data, err := plan.read(path)
	if err != nil {
		return err
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, data, parser.ParseComments)
	if err != nil {
		return err
	}

	structType, err := findModelStruct(file, def.ModelName)
	if err != nil {
		return err
	}

	structType.Fields.List = mergeModelFields(structType.Fields.List, def.Fields)
	if def.HookSource != "" {
		if err := removeHookFunctions(file, def); err != nil {
			return err
		}
	}
	if def.Imports[cryptImportPath] {
		if err := prepareCryptImports(fset, file, &def); err != nil {
			return err
		}
	}
	ensureImports(fset, file, def.Imports)

	var buf strings.Builder
	if err := format.Node(&buf, fset, file); err != nil {
		return err
	}
	rendered := buf.String()
	if def.HookSource != "" {
		updated, err := injectHookSource(rendered, def)
		if err != nil {
			return err
		}
		rendered = updated
	}
	formatted, err := format.Source([]byte(rendered))
	if err != nil {
		return err
	}
	return plan.stage(path, formatted)
}

// removeHookFunctions removes existing hook methods for the model.
func removeHookFunctions(file *ast.File, def ModelDefinition) error {
	removeMethod(file, def.ModelName, "BeforeSave")
	removeMethod(file, def.ModelName, "AfterFind")
	return nil
}

// hasMethod reports whether a model method exists on the receiver.
func hasMethod(file *ast.File, recvType, method string) bool {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 || fn.Name.Name != method {
			continue
		}
		recv := receiverTypeName(fn.Recv.List[0].Type)
		if recv == recvType {
			return true
		}
	}
	return false
}

// removeMethod removes the method for a model receiver.
func removeMethod(file *ast.File, recvType, method string) {
	decls := file.Decls[:0]
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 || fn.Name.Name != method {
			decls = append(decls, decl)
			continue
		}
		if receiverTypeName(fn.Recv.List[0].Type) != recvType {
			decls = append(decls, decl)
			continue
		}
		// The printer also reads detached comments from the file.
		file.Comments = slices.DeleteFunc(file.Comments, func(group *ast.CommentGroup) bool {
			return group == fn.Doc || (group.Pos() >= fn.Pos() && group.End() <= fn.End())
		})
	}
	file.Decls = decls
}

// injectHookSource inserts hook methods before the repository section.
func injectHookSource(src string, def ModelDefinition) (string, error) {
	hooks := strings.TrimSpace(def.HookSource)
	if hooks == "" {
		return src, nil
	}

	for _, header := range []string{"\n//\n// Repository\n//\n", "\n// Repository\n", "\n// " + def.ModelName + "Repo "} {
		if idx := strings.Index(src, header); idx != -1 {
			return src[:idx] + "\n" + hooks + "\n\n" + src[idx:], nil
		}
	}

	repoType := "type " + def.ModelName + "Repo"
	if idx := strings.Index(src, repoType); idx != -1 {
		return src[:idx] + "\n" + hooks + "\n\n" + src[idx:], nil
	}

	return src + "\n\n" + hooks + "\n", nil
}

// receiverTypeName returns the receiver type name.
func receiverTypeName(expr ast.Expr) string {
	switch v := expr.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.StarExpr:
		if ident, ok := v.X.(*ast.Ident); ok {
			return ident.Name
		}
	}
	return ""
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

// mergeModelFields updates struct fields based on the latest schema.
func mergeModelFields(existing []*ast.Field, defs []FieldDefinition) []*ast.Field {
	existingByColumn := map[string]*ast.Field{}
	existingByName := map[string]*ast.Field{}
	existingOrder := []*ast.Field{}
	for _, field := range existing {
		existingOrder = append(existingOrder, field)
		if len(field.Names) == 0 {
			continue
		}
		column := str.Of(extractColumnTag(field.Tag)).ToLower().String()
		if column != "" {
			existingByColumn[column] = field
			continue
		}
		existingByName[str.Of(field.Names[0].Name).ToLower().String()] = field
	}

	columnDefs := []FieldDefinition{}
	nonColumnDefs := []FieldDefinition{}
	defByColumn := map[string]FieldDefinition{}
	defOrder := []string{}
	defNames := map[string]bool{}
	for _, defField := range defs {
		defNames[str.Of(defField.Name).ToLower().String()] = true
		column := str.Of(extractColumnTagFromString(defField.Tags)).ToLower().String()
		if column == "" {
			nonColumnDefs = append(nonColumnDefs, defField)
			continue
		}
		columnDefs = append(columnDefs, defField)
		defByColumn[column] = defField
		defOrder = append(defOrder, column)
	}

	updated := []*ast.Field{}
	used := map[*ast.Field]bool{}
	for _, column := range defOrder {
		defField := defByColumn[column]
		if field, ok := existingByColumn[column]; ok {
			applyFieldUpdate(field, defField)
			updated = append(updated, field)
			used[field] = true
			continue
		}
		if field, ok := existingByName[str.Of(defField.Name).ToLower().String()]; ok {
			applyFieldUpdate(field, defField)
			updated = append(updated, field)
			used[field] = true
			continue
		}
		updated = append(updated, newField(defField))
	}

	for _, defField := range nonColumnDefs {
		if field, ok := existingByName[str.Of(defField.Name).ToLower().String()]; ok {
			applyFieldUpdate(field, defField)
			updated = append(updated, field)
			used[field] = true
			continue
		}
		updated = append(updated, newField(defField))
	}

	for _, field := range existingOrder {
		if used[field] {
			continue
		}
		if len(field.Names) == 0 {
			updated = append(updated, field)
			continue
		}
		column := str.Of(extractColumnTag(field.Tag)).ToLower().String()
		if column != "" {
			continue
		}
		if isGeneratedRelationshipField(field) && !defNames[str.Of(field.Names[0].Name).ToLower().String()] {
			continue
		}
		if defNames[str.Of(field.Names[0].Name).ToLower().String()] {
			continue
		}
		updated = append(updated, field)
	}

	return updated
}

// applyFieldUpdate updates the field type while preserving tags.
// applyFieldUpdate updates the field type and tags.
func applyFieldUpdate(field *ast.Field, def FieldDefinition) {
	parsed, err := parser.ParseExpr(def.Type)
	if err == nil {
		field.Type = parsed
	}
	if field.Tag != nil && field.Tag.Value != "" && !isGeneratedRelationshipField(field) {
		if forjTag := extractForjTag(def.Tags); forjTag != "" {
			if merged, ok := updateForjTag(field.Tag.Value, forjTag); ok {
				field.Tag.Value = formatStructTagLiteral(merged)
			}
		}
		return
	}
	field.Tag = &ast.BasicLit{
		Kind:  token.STRING,
		Value: formatStructTagLiteral(def.Tags),
	}
}

// newField constructs a struct field from a definition.
func newField(def FieldDefinition) *ast.Field {
	parsed, err := parser.ParseExpr(def.Type)
	if err != nil {
		parsed = ast.NewIdent(def.Type)
	}
	return &ast.Field{
		Names: []*ast.Ident{ast.NewIdent(def.Name)},
		Type:  parsed,
		Tag: &ast.BasicLit{
			Kind:  token.STRING,
			Value: strconv.Quote(def.Tags),
		},
	}
}

// extractColumnTag reads the gorm column tag from an AST tag literal.
func extractColumnTag(tag *ast.BasicLit) string {
	if tag == nil {
		return ""
	}
	raw, err := strconv.Unquote(tag.Value)
	if err != nil {
		return ""
	}
	return extractColumnTagFromString(raw)
}

// extractColumnTagFromString extracts a gorm column name from a struct tag.
func extractColumnTagFromString(tag string) string {
	gormTag := reflect.StructTag(tag).Get("gorm")
	if gormTag == "" {
		return ""
	}
	parts := strings.Split(gormTag, ";")
	for _, part := range parts {
		part = str.Of(part).TrimSpace().String()
		if str.Of(part).HasPrefix("column:") {
			return str.Of(part).TrimPrefix("column:").TrimSpace().String()
		}
	}
	return ""
}

// extractForjTag returns the forj tag value from a struct tag string.
func extractForjTag(tag string) string {
	return reflect.StructTag(tag).Get("forj")
}

// updateForjTag upserts the forj tag value.
func updateForjTag(existingLiteral, forjValue string) (string, bool) {
	raw, err := strconv.Unquote(existingLiteral)
	if err != nil {
		return "", false
	}
	clean := removeTagKey(raw, "forj")
	if str.Of(clean).TrimSpace().IsBlank() {
		return fmt.Sprintf("forj:%q", forjValue), true
	}
	return clean + " " + fmt.Sprintf("forj:%q", forjValue), true
}

// formatStructTagLiteral wraps a tag string in backticks for Go struct tags.
func formatStructTagLiteral(tag string) string {
	return "`" + tag + "`"
}

// removeTagKey strips a tag key from a struct tag literal.
func removeTagKey(tag, key string) string {
	re := regexp.MustCompile(`\s*` + regexp.QuoteMeta(key) + `:"[^"]*"`)
	clean := re.ReplaceAllString(tag, "")
	return strings.TrimSpace(strings.Join(strings.Fields(clean), " "))
}

// isGeneratedRelationshipField reports whether a field has a generated relationship tag.
func isGeneratedRelationshipField(field *ast.Field) bool {
	if field == nil || field.Tag == nil {
		return false
	}
	raw, err := strconv.Unquote(field.Tag.Value)
	if err != nil {
		return false
	}
	gormTag := reflect.StructTag(raw).Get("gorm")
	if gormTag == "" {
		return false
	}
	tag := str.Of(gormTag)
	return tag.Contains("foreignKey:") || tag.Contains("many2many:") || tag.Contains("polymorphic:")
}

// ensureImports adds missing import paths to the file.
func ensureImports(fset *token.FileSet, file *ast.File, imports map[string]bool) {
	imports = maps.Clone(imports)
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		delete(imports, path)
	}
	for path := range imports {
		astutil.AddImport(fset, file, path)
	}
}

// findStructFieldName maps a SQL column to its Go struct field name.
func findStructFieldName(columns []ColumnInfo, colName string) string {
	for _, col := range columns {
		if strings.EqualFold(col.Column, colName) {
			return str.Of(col.Column).Pascal().String()
		}
	}
	return str.Of(colName).Pascal().String() // fallback
}

// generateNestedRelationshipPaths builds preload paths for related models.
func generateNestedRelationshipPaths(
	table string,
	relMap map[string][]Relationship,
	visited map[string]bool,
	prefix string,
) []string {
	if visited == nil {
		visited = map[string]bool{}
	}
	if visited[table] {
		return nil
	}
	visited[table] = true

	var result []string
	for _, rel := range relMap[table] {
		field := rel.FieldName
		if field == "" {
			field = str.Of(rel.RemoteTable).Singular().Pascal().String()
			if rel.Type == relationshipTypeOneToMany {
				field = str.Of(field).Plural().Pascal().String()
			}
		}
		fullPath := prefix + field
		result = append(result, fullPath)

		// 🔁 Fix: copy visited map to isolate branches
		childVisited := copyVisitedMap(visited)

		nested := generateNestedRelationshipPaths(rel.RemoteTable, relMap, childVisited, fullPath+".")
		result = append(result, nested...)
	}
	return result
}

// copyVisitedMap clones the visited map for nested traversal.
func copyVisitedMap(original map[string]bool) map[string]bool {
	newMap := make(map[string]bool)
	for k, v := range original {
		newMap[k] = v
	}
	return newMap
}

// disambiguateRelationshipFieldName resolves duplicate relationship field names.
func disambiguateRelationshipFieldName(rel Relationship, fallback string) string {
	if rel.Type == relationshipTypePoly {
		if rel.PolyName != "" && rel.PolyValue != "" {
			return rel.PolyName + str.Of(rel.PolyValue).Pascal().String()
		}
		if rel.PolyName != "" {
			return rel.PolyName
		}
		return fallback
	}
	if rel.Type == relationshipTypeOneToMany {
		remoteKey := str.Of(rel.RemoteKey).TrimSuffix("_id").Pascal().String()
		if remoteKey != "" {
			return remoteKey
		}
		return fallback
	}
	localKey := str.Of(rel.LocalKey).TrimSuffix("_id").Pascal().String()
	if localKey != "" {
		return localKey
	}
	return fallback
}

// uniqueRelationshipFieldName returns a unique relationship name with a suffix.
func uniqueRelationshipFieldName(base string, used map[string]bool) string {
	// Prefer a short suffix that signals relationship intent.
	candidate := base + "Ref"
	if !used[candidate] {
		return candidate
	}
	for i := 2; ; i++ {
		candidate = fmt.Sprintf("%sRef%d", base, i)
		if !used[candidate] {
			return candidate
		}
	}
}

// sqlTypeToGoType converts SQL column types into Go types and imports.
func sqlTypeToGoType(col ColumnInfo) (string, string) {
	switch col.DataType {
	case "int", "integer", "bigint", "smallint", "mediumint", "tinyint":
		if col.IsNullable == "YES" {
			return "null.Int", "github.com/goforj/null/v6"
		}
		return "int", ""
	case "varchar", "character varying", "text", "longtext":
		if col.IsNullable == "YES" {
			return "null.String", "github.com/goforj/null/v6"
		}
		return "string", ""
	case "datetime", "timestamp", "timestamp without time zone", "timestamp with time zone":
		if col.IsNullable == "YES" {
			return "*time.Time", "time"
		}
		return "time.Time", "time"
	case "date":
		if col.IsNullable == "YES" {
			return "*time.Time", "time"
		}
		return "time.Time", "time"
	case "float", "double", "double precision", "real", "numeric", "decimal":
		return "float64", ""
	case "boolean":
		if col.IsNullable == "YES" {
			return "null.Bool", "github.com/goforj/null/v6"
		}
		return "bool", ""
	case "json", "jsonb":
		return "string", ""
	case "uuid":
		if col.IsNullable == "YES" {
			return "null.String", "github.com/goforj/null/v6"
		}
		return "string", ""
	case "bytea":
		return "[]byte", ""
	case "blob":
		return "[]byte", ""
	default:
		return "string", ""
	}
}

//go:embed model.tmpl
var modelTmpl []byte

// renderModel renders the template with the provided definition.
func (c *ModelCmd) renderModel(def ModelDefinition) (string, error) {
	tmpl := template.Must(template.New("model").Parse(string(modelTmpl)))
	var sb strings.Builder
	if err := tmpl.Execute(&sb, def); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// planRepositoryProvider edits only the App's repositorySet, preserving custom declarations and providers.
func (c *ModelCmd) planRepositoryProvider(plan *makerPlan, modelName string) error {
	repoImportPath, err := c.repositoryImportPath()
	if err != nil {
		return err
	}
	path := maker.ActiveAppWireFile("inject_repositories_app.go", filepath.Join("app", "wire", "inject_repositories.go"), filepath.Join("wire", "inject_repositories_app.go"), filepath.Join("wire", "inject_repositories.go"))
	_, err = plan.updateRepositorySet(path, repoImportPath, c.packageName(), "New"+modelName+"Repo", c.Remove)
	return err
}

// updateRepositorySet keeps application-owned code intact when changing a single provider.
func (plan *makerPlan) updateRepositorySet(path, repoImportPath, repoPackage, repoCtor string, remove bool) (bool, error) {
	data, err := plan.read(path)
	if os.IsNotExist(err) {
		if remove {
			return false, nil
		}
		data = []byte(emptyRepositorySet)
	} else if err != nil {
		return false, err
	}
	fset := token.NewFileSet()
	file, set, err := parseRepositorySet(fset, path, data)
	if err != nil {
		return false, err
	}
	alias := ""
	if repoPackage != filepath.Base(repoImportPath) {
		alias = repoPackage
	}
	for _, imp := range file.Imports {
		if strings.Trim(imp.Path.Value, `"`) == repoImportPath && imp.Name != nil {
			alias = imp.Name.Name
			if alias == "." || alias == "_" {
				return false, fmt.Errorf("cannot use %s import for %s in %s", alias, repoImportPath, path)
			}
			repoPackage = alias
		}
	}
	idx := slices.IndexFunc(set.Args, func(arg ast.Expr) bool {
		sel, ok := arg.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		pkg, ok := sel.X.(*ast.Ident)
		return ok && pkg.Name == repoPackage && sel.Sel.Name == repoCtor
	})
	if remove && idx < 0 {
		return false, nil
	}
	if remove {
		set.Args = slices.Delete(set.Args, idx, idx+1)
		if !astutil.UsesImport(file, repoImportPath) {
			astutil.DeleteNamedImport(fset, file, alias, repoImportPath)
		}
	} else if idx < 0 {
		astutil.AddNamedImport(fset, file, alias, repoImportPath)
		if len(set.Args) == 0 && file.Scope.Lookup("repositorySetPlaceholder") == nil {
			placeholder, err := parser.ParseExpr("wire.Value(repositorySetPlaceholder{})")
			if err != nil {
				return false, err
			}
			set.Args = append(set.Args, placeholder)
			file.Decls = append(file.Decls, &ast.GenDecl{Tok: token.TYPE, Specs: []ast.Spec{&ast.TypeSpec{Name: ast.NewIdent("repositorySetPlaceholder"), Type: &ast.StructType{Fields: &ast.FieldList{}}}}})
		}
		set.Args = append(set.Args, &ast.SelectorExpr{X: &ast.Ident{Name: repoPackage, NamePos: set.Rparen}, Sel: &ast.Ident{Name: repoCtor, NamePos: set.Rparen}})
	}
	var buf strings.Builder
	if err := format.Node(&buf, fset, file); err != nil {
		return false, err
	}
	source, err := layoutRepositorySet(path, buf.String())
	if err != nil {
		return false, err
	}
	if !remove && idx >= 0 && source == buf.String() {
		return false, nil
	}
	return true, plan.goLines(path, strings.Split(source, "\n"))
}

// parseRepositorySet identifies the App-owned set without touching other Wire declarations.
func parseRepositorySet(fset *token.FileSet, path string, data []byte) (*ast.File, *ast.CallExpr, error) {
	file, err := parser.ParseFile(fset, path, data, parser.ParseComments)
	if err != nil {
		return nil, nil, err
	}
	var set *ast.CallExpr
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.VAR {
			continue
		}
		for _, spec := range group.Specs {
			value := spec.(*ast.ValueSpec)
			if len(value.Names) == 1 && value.Names[0].Name == "repositorySet" && len(value.Values) == 1 {
				set, _ = value.Values[0].(*ast.CallExpr)
			}
		}
	}
	if set == nil || !isWireNewSet(set.Fun) {
		return nil, nil, fmt.Errorf("cannot identify repositorySet in %s", path)
	}
	return file, set, nil
}

// layoutRepositorySet restores line breaks that gofmt cannot infer for newly inserted AST nodes.
func layoutRepositorySet(path, source string) (string, error) {
	// Import edits change byte offsets. Use the printed arguments so nested calls and comments stay intact.
	fset := token.NewFileSet()
	_, set, err := parseRepositorySet(fset, path, []byte(source))
	if err != nil {
		return "", err
	}
	file := fset.File(set.Lparen)
	var out strings.Builder
	start := 0
	prev := set.Lparen
	for _, arg := range set.Args {
		if file.Line(prev) == file.Line(arg.Pos()) {
			pos := file.Offset(arg.Pos())
			out.WriteString(source[start:pos])
			out.WriteByte('\n')
			start = pos
		}
		prev = arg.End()
	}
	if len(set.Args) > 0 && file.Line(prev) == file.Line(set.Rparen) {
		end := file.Offset(prev)
		out.WriteString(source[start:end])
		out.WriteByte(',')
		start = file.Offset(set.Rparen)
		out.WriteString(source[end:start])
		out.WriteByte('\n')
	}
	out.WriteString(source[start:])
	return out.String(), nil
}

// isWireNewSet reports whether the function expression is wire.NewSet.
func isWireNewSet(fun ast.Expr) bool {
	selector, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkgIdent, ok := selector.X.(*ast.Ident)
	return ok && pkgIdent.Name == "wire" && selector.Sel.Name == "NewSet"
}

// emptyRepositorySet bootstraps older Apps without replacing an existing provider file.
const emptyRepositorySet = `// App-owned Wire injector. EDIT THIS FILE.
// Add repository providers here, or use forj make:model.

package wire

import "github.com/goforj/wire"

// repositorySet is a wire set for generated repositories.
var repositorySet = wire.NewSet(
 wire.Value(repositorySetPlaceholder{}),
)

// repositorySetPlaceholder keeps repositorySet non-empty until repos are generated.
type repositorySetPlaceholder struct{}
`

// outputDir resolves the output directory for the generated model.
func (c *ModelCmd) outputDir() string {
	pkg := str.Of(c.Package).TrimSpace().String()
	if str.Of(pkg).IsEmpty() {
		return c.Output
	}

	pkg = str.Of(pkg).Trim("/").TrimPrefix(internalPackagePrefix + "/").String()
	return filepath.Join(append([]string{internalPackagePrefix}, maker.GeneratedPackagePathPartsFromPath(pkg)...)...)
}

// packageName resolves the package name for the generated model.
func (c *ModelCmd) packageName() string {
	pkg := str.Of(c.Package).TrimSpace().String()
	if str.Of(pkg).IsEmpty() {
		return defaultModelPackage
	}

	pkg = str.Of(pkg).Trim("/").TrimPrefix(internalPackagePrefix + "/").String()
	parts := maker.GeneratedPackagePathPartsFromPath(pkg)
	if len(parts) == 0 {
		return defaultModelPackage
	}
	return parts[len(parts)-1]
}

// repositoryImportPath resolves the import path for generated repositories.
func (c *ModelCmd) repositoryImportPath() (string, error) {
	mod, err := c.moduleName()
	if err != nil {
		return "", err
	}

	pkg := str.Of(c.Package).TrimSpace().String()
	if str.Of(pkg).IsEmpty() {
		pkg = defaultModelPackage
	} else {
		pkg = str.Of(pkg).Trim("/").TrimPrefix(internalPackagePrefix + "/").String()
		parts := maker.GeneratedPackagePathPartsFromPath(pkg)
		if len(parts) == 0 {
			pkg = defaultModelPackage
		} else {
			pkg = filepath.ToSlash(filepath.Join(parts...))
		}
	}
	return fmt.Sprintf("%s/%s/%s", mod, internalPackagePrefix, pkg), nil
}

// databaseImportPath resolves the import path for database.
func (c *ModelCmd) databaseImportPath() (string, error) {
	mod, err := c.moduleName()
	if err != nil {
		return "", err
	}
	return mod + "/internal/resources/database", nil
}

// moduleName reads the go.mod file and returns the module name.
func (c *ModelCmd) moduleName() (string, error) {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return "", err
	}

	for _, line := range strings.Split(string(data), "\n") {
		if str.Of(line).HasPrefix(moduleLinePrefix) {
			return str.Of(line).TrimPrefix(moduleLinePrefix).TrimSpace().String(), nil
		}
	}

	return "", fmt.Errorf("module name not found in go.mod")
}

// currentSchema returns the current schema/database name for the active driver.
func currentSchema(db *sql.DB, driver string) (string, error) {
	if driver == "postgres" {
		var schema string
		if err := db.QueryRow("SELECT current_schema()").Scan(&schema); err != nil {
			return "", err
		}
		return schema, nil
	}
	if driver == "sqlite" || driver == "sqlite3" {
		return "main", nil
	}
	var dbName string
	if err := db.QueryRow("SELECT DATABASE()").Scan(&dbName); err != nil {
		return "", err
	}
	return dbName, nil
}

// validateRelationshipKeys verifies that configured keys exist in the schema.
func validateRelationshipKeys(sqlDB *sql.DB, relMap map[string][]Relationship, driver string) error {
	schema, err := currentSchema(sqlDB, driver)
	if err != nil {
		return err
	}

	validatedCols := make(map[string]map[string]bool)

	getTableColumns := func(table string) (map[string]bool, error) {
		if cols, ok := validatedCols[table]; ok {
			return cols, nil
		}
		cols := make(map[string]bool)
		if driver == "sqlite" || driver == "sqlite3" {
			names, err := sqliteTableColumnNames(sqlDB, table)
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				cols[name] = true
			}
			validatedCols[table] = cols
			return cols, nil
		}
		query := `SELECT COLUMN_NAME FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`
		args := []any{schema, table}
		if driver == "postgres" {
			query = `SELECT column_name FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2`
		}
		rows, err := sqlDB.Query(query, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			cols[name] = true
		}
		validatedCols[table] = cols
		return cols, nil
	}

	for fromTable, rels := range relMap {
		fromCols, err := getTableColumns(fromTable)
		if err != nil {
			return fmt.Errorf("failed to fetch columns for table '%s': %w", fromTable, err)
		}
		for i := range rels {
			rel := rels[i]
			toCols, err := getTableColumns(rel.RemoteTable)
			if err != nil {
				return fmt.Errorf("failed to fetch columns for table '%s': %w", rel.RemoteTable, err)
			}

			if rel.Type == relationshipTypePoly {
				if rel.PolyIDKey == "" || rel.PolyTypeKey == "" {
					return fmt.Errorf("missing polymorphic keys for relationship from '%s' to '%s'", fromTable, rel.RemoteTable)
				}
				if !toCols[rel.PolyIDKey] || !toCols[rel.PolyTypeKey] {
					return fmt.Errorf("invalid polymorphic keys '%s,%s' in relationship from '%s' to '%s'", rel.PolyIDKey, rel.PolyTypeKey, fromTable, rel.RemoteTable)
				}
				if !toCols[rel.RemoteKey] {
					return fmt.Errorf("invalid remote key '%s' in relationship from '%s' to '%s'", rel.RemoteKey, fromTable, rel.RemoteTable)
				}
				continue
			}

			if !fromCols[rel.LocalKey] {
				return fmt.Errorf("invalid local key '%s' in relationship from '%s' to '%s'", rel.LocalKey, fromTable, rel.RemoteTable)
			}
			if !toCols[rel.RemoteKey] {
				return fmt.Errorf("invalid remote key '%s' in relationship from '%s' to '%s'", rel.RemoteKey, fromTable, rel.RemoteTable)
			}
			if rel.Type == relationshipTypeManyToMany && rel.JoinTable != "" {
				if rel.JoinLocalKey == "" || rel.JoinRemoteKey == "" {
					joinCols, err := getTableColumns(rel.JoinTable)
					if err != nil {
						return fmt.Errorf("failed to fetch columns for table '%s': %w", rel.JoinTable, err)
					}
					inferred, err := inferJoinRemoteKey(joinCols, rel.JoinLocalKey, rel.RemoteTable)
					if err != nil {
						return fmt.Errorf("missing join keys for relationship from '%s' to '%s'", fromTable, rel.RemoteTable)
					}
					rel.JoinRemoteKey = inferred
				}
				joinCols, err := getTableColumns(rel.JoinTable)
				if err != nil {
					return fmt.Errorf("failed to fetch columns for table '%s': %w", rel.JoinTable, err)
				}
				if !joinCols[rel.JoinLocalKey] {
					return fmt.Errorf("invalid join local key '%s' in relationship from '%s' to '%s'", rel.JoinLocalKey, fromTable, rel.RemoteTable)
				}
				if !joinCols[rel.JoinRemoteKey] {
					return fmt.Errorf("invalid join remote key '%s' in relationship from '%s' to '%s'", rel.JoinRemoteKey, fromTable, rel.RemoteTable)
				}
			} else if rel.Type == relationshipTypeManyToMany && rel.JoinTable == "" {
				return fmt.Errorf("missing join table for relationship from '%s' to '%s'", fromTable, rel.RemoteTable)
			}
			rels[i] = rel
		}
		relMap[fromTable] = rels
	}
	return nil
}

// inferJoinRemoteKey finds a join table column for the remote side.
func inferJoinRemoteKey(joinCols map[string]bool, joinLocalKey, remoteTable string) (string, error) {
	if len(joinCols) == 0 {
		return "", fmt.Errorf("join table has no columns")
	}
	singular := str.Of(remoteTable).Singular().Snake().String()
	preferred := singular + "_id"
	if preferred != joinLocalKey && joinCols[preferred] {
		return preferred, nil
	}
	for col := range joinCols {
		if col == joinLocalKey {
			continue
		}
		if str.Of(col).HasSuffix("_id") {
			return col, nil
		}
	}
	return "", fmt.Errorf("unable to infer join remote key")
}
