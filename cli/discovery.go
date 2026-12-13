package cli

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/alecthomas/kong"
	"goforj.dev/makecmd"
	"goforj.dev/project"
	"goforj.dev/str/v3"
	"golang.org/x/mod/modfile"
	"gopkg.in/yaml.v3"
)

// sourceCatalog follows only registered commands. Each invocation sees current source
// without running project code, loading secrets or trusting a previous binary.
type sourceCatalog struct {
	root     *os.Root
	module   string
	packages map[string]map[string]*sourceType
	nodes    []*kong.Node
	partial  bool
}

type sourceType struct {
	fields            []*ast.Field
	imports           map[string]string
	signature, detail string
	benchmark         bool
}

// discoverCommands indexes the selected App independently of its siblings' build health.
func discoverCommands(app string) *sourceCatalog {
	c := &sourceCatalog{packages: make(map[string]map[string]*sourceType)}
	root, err := os.OpenRoot(".")
	if err != nil {
		c.partial = true
		return c
	}
	defer root.Close()
	c.root = root
	data, _ := root.ReadFile("go.mod")
	c.module = modfile.ModulePath(data)
	dir := project.AppForName(app).AppDir
	c.register(dir, "RootCmd", make(map[string]bool))
	return c
}

// literal accepts constants written directly in generated Signature and Help methods.
func literal(expr ast.Expr) string {
	if value, ok := expr.(*ast.BasicLit); ok && value != nil && value.Kind == token.STRING {
		s, _ := strconv.Unquote(value.Value)
		return s
	}
	return ""
}

// helpLiteral also accepts the strings.Join form used by the database and cache shells.
func helpLiteral(expr ast.Expr) string {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 2 {
		return literal(expr)
	}
	pkg, name := typeName(call.Fun)
	list, ok := call.Args[0].(*ast.CompositeLit)
	if pkg != "strings" || name != "Join" || !ok || literal(call.Args[1]) != "\n" {
		return ""
	}
	var lines []string
	for _, line := range list.Elts {
		lines = append(lines, literal(line))
	}
	return strings.Join(lines, "\n")
}

// typeName resolves the receiver or registration through its file's import aliases.
func typeName(expr ast.Expr) (string, string) {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return typeName(t.X)
	case *ast.Ident:
		return "", t.Name
	case *ast.SelectorExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			return id.Name, t.Sel.Name
		}
	}
	return "", ""
}

// sourcePackage parses each referenced directory once, even when several commands share it.
func (c *sourceCatalog) sourcePackage(dir string) map[string]*sourceType {
	if types, ok := c.packages[dir]; ok {
		return types
	}
	types := map[string]*sourceType{}
	c.packages[dir] = types
	lookup := func(name string) *sourceType {
		if types[name] == nil {
			types[name] = &sourceType{}
		}
		return types[name]
	}
	d, err := c.root.Open(dir)
	if err != nil {
		return types
	}
	defer d.Close()
	entries, _ := d.ReadDir(-1)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if match, _ := build.Default.MatchFile(dir, name); !match {
			continue
		}
		data, err := c.root.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), name, data, parser.SkipObjectResolution)
		if parseErr != nil {
			c.partial = true
		}
		if file == nil {
			continue
		}
		imports := map[string]string{}
		for _, imp := range file.Imports {
			p := literal(imp.Path)
			alias := path.Base(p)
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			imports[alias] = p
		}
		for _, decl := range file.Decls {
			switch v := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range v.Specs {
					if t, ok := spec.(*ast.TypeSpec); ok {
						if alias, name := typeName(t.Type); t.Assign.IsValid() && imports[alias] == "goforj.dev/lighthouse/benchmark" && name == "Command" {
							lookup(t.Name.Name).benchmark = true
						}
						if st, ok := t.Type.(*ast.StructType); ok {
							item := lookup(t.Name.Name)
							item.fields = st.Fields.List
							item.imports = imports
						}
					}
				}
			case *ast.FuncDecl:
				if v.Recv == nil || len(v.Recv.List) != 1 || v.Body == nil || len(v.Body.List) != 1 {
					continue
				}
				ret, ok := v.Body.List[0].(*ast.ReturnStmt)
				if !ok || len(ret.Results) != 1 {
					continue
				}
				_, receiver := typeName(v.Recv.List[0].Type)
				switch v.Name.Name {
				case "Signature":
					lookup(receiver).signature = literal(ret.Results[0])
				case "Help":
					lookup(receiver).detail = helpLiteral(ret.Results[0])
				}
			}
		}
	}
	return types
}

// register traverses embedded command groups while ignoring unregistered implementations.
func (c *sourceCatalog) register(dir, name string, seen map[string]bool) {
	if seen[name] {
		return
	}
	seen[name] = true
	group := c.sourcePackage(dir)[name]
	if group == nil {
		c.partial = true
		return
	}
	for _, field := range group.fields {
		alias, typ := typeName(field.Type)
		tag := reflect.StructTag(literal(field.Tag))
		if _, hidden := tag.Lookup("hidden"); hidden || tag.Get("kong") == "-" {
			continue
		}
		if len(field.Names) == 0 && alias == "" {
			c.register(dir, typ, seen)
			continue
		}
		if _, ok := tag.Lookup("cmd"); !ok {
			continue
		}
		pkg := group.imports[alias]
		var node *kong.Node
		switch {
		case pkg == "goforj.dev/makecmd":
			node = makerNode(typ)
		case alias == "":
			node = sourceNode(c.sourcePackage(dir)[typ], tag)
		case c.module != "" && strings.HasPrefix(pkg, c.module+"/"):
			rel := strings.TrimPrefix(pkg, c.module+"/")
			if filepath.IsLocal(rel) {
				node = sourceNode(c.sourcePackage(rel)[typ], tag)
			}
		}
		if node == nil {
			c.partial = true
			continue
		}
		if !node.Hidden {
			c.nodes = append(c.nodes, node)
		}
	}
}

// sourceAliases accepts the same comma and space separators as Kong.
func sourceAliases(tag reflect.StructTag) []string {
	return strings.FieldsFunc(tag.Get("aliases"), func(r rune) bool { return r == ',' || r == ' ' })
}

// sourceNode projects literal Go tags onto the same display model used by native commands.
func sourceNode(t *sourceType, tag reflect.StructTag) *kong.Node {
	if t == nil {
		return nil
	}
	if t.benchmark {
		return benchmarkNode()
	}
	tag = reflect.StructTag(strings.TrimSpace(string(tag) + " " + t.signature))
	name := tag.Get("name")
	if !validCandidate(name) {
		return nil
	}
	_, hidden := tag.Lookup("hidden")
	n := &kong.Node{Name: name, Help: tag.Get("help"), Detail: t.detail, Aliases: sourceAliases(tag), Hidden: hidden, Type: kong.CommandNode, Tag: &kong.Tag{Group: tag.Get("group")}}
	for _, f := range t.fields {
		if len(f.Names) != 1 || !f.Names[0].IsExported() {
			continue
		}
		ft := reflect.StructTag(literal(f.Tag))
		if _, hidden := ft.Lookup("hidden"); hidden || ft.Get("kong") == "-" {
			continue
		}
		name := ft.Get("name")
		if name == "" {
			name = str.Of(f.Names[0].Name).Kebab().String()
		}
		value := &kong.Value{Name: name, Help: ft.Get("help")}
		if _, arg := ft.Lookup("arg"); arg {
			n.Positional = append(n.Positional, value)
			continue
		}
		flag := &kong.Flag{Value: value, Aliases: sourceAliases(ft)}
		if short := []rune(ft.Get("short")); len(short) == 1 {
			flag.Short = short[0]
		}
		n.Flags = append(n.Flags, flag)
	}
	return n
}

// makerNode uses the CLI's own maker definitions because their source lives outside the Project.
func makerNode(name string) *kong.Node {
	makers := map[string]interface{ Signature() string }{
		"CommandCmd":    &makecmd.CommandCmd{},
		"ControllerCmd": &makecmd.ControllerCmd{},
		"EventCmd":      &makecmd.EventCmd{},
		"JobCmd":        &makecmd.JobCmd{},
		"MigrationCmd":  &makecmd.MigrationCmd{},
		"ModelCmd":      &makecmd.ModelCmd{},
		"QueueCmd":      &makecmd.QueueCmd{},
		"ScheduleCmd":   &makecmd.ScheduleCmd{},
		"SubscriberCmd": &makecmd.SubscriberCmd{},
	}
	m := makers[name]
	if m == nil {
		return nil
	}
	p, err := kong.New(m, kong.NoDefaultHelp())
	if err != nil {
		return nil
	}
	node := p.Model.Node
	node.Type = kong.CommandNode
	tag := reflect.StructTag(m.Signature())
	node.Name = tag.Get("name")
	node.Help = tag.Get("help")
	return node
}

// benchmarkNode mirrors the external alias without linking Lighthouse and its UI into forj.
// TestBenchmarkDiscoveryParity compares this metadata with the shipped command.
func benchmarkNode() *kong.Node {
	node := &kong.Node{Type: kong.CommandNode, Tag: &kong.Tag{}, Name: "benchmark:run", Help: "Run infrastructure benchmark suites"}
	for _, flag := range []kong.Value{
		{Name: "suites", Help: "Comma-separated suites (cache,queue,storage,db,http,all); all uses every resource available to this App"},
		{Name: "duration-ms", Help: "Duration per suite in milliseconds"},
		{Name: "concurrency", Help: "Concurrent workers per suite"},
		{Name: "payload-size", Help: "Payload size in bytes"},
		{Name: "queue", Help: "Queue name override for queue benchmarks"},
		{Name: "sweep", Help: "Run concurrency sweep (1..max) and include sweep metrics"},
		{Name: "sweep-max", Help: "Max concurrency for sweep (default: concurrency)"},
		{Name: "json", Help: "Print report as JSON"},
	} {
		node.Flags = append(node.Flags, &kong.Flag{Value: &flag})
	}
	return node
}

// sourceHelp keeps the existing shared-command layout for multi-App Projects.
func (c *sourceCatalog) sourceHelp(app string, multi bool) string {
	var cfg struct {
		ProjectName string `yaml:"project_name"`
	}
	data, _ := os.ReadFile(".goforj.yml")
	_ = yaml.Unmarshal(data, &cfg)
	title := strings.ToLower(strings.TrimSpace(cfg.ProjectName))
	if title == "" {
		title = "app"
	}
	if multi {
		title += " · " + app
	}
	var rows []appHelpCommand
	for _, node := range c.nodes {
		section := node.Tag.Group
		if section == "" {
			var ok bool
			section, _, ok = strings.Cut(node.Name, ":")
			if !ok && node.Name != "migrate" {
				section = "app"
			}
		}
		rows = append(rows, appHelpCommand{section: section, name: node.Name, help: node.Help})
	}
	sortAppHelpCommands(rows)
	var out strings.Builder
	renderAppHelpBlock(&out, title, rows)
	return out.String()
}
