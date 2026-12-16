//go:build integration

package guidelines

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestLibraryExamplesCompile checks the published APIs without running any example or contacting an App.
func TestLibraryExamplesCompile(t *testing.T) {
	var mod, src strings.Builder
	mod.WriteString("module example.com/atlaschecks\n\ngo 1.27.0\n\nrequire (\n")
	src.WriteString("package examples\nimport (\n\"context\"\n\"database/sql\"\n\"net/http\"\n")
	for _, lib := range libraryGuide {
		if lib.pkg == "" {
			continue
		}
		path := modulePath(lib.pkg)
		version := exampleVersion(path)
		if version == "" {
			t.Fatalf("missing example version for %s", path)
		}
		fmt.Fprintf(&mod, "%s %s\n", path, version)
		fmt.Fprintf(&src, "%q\n", lib.pkg)
	}
	mod.WriteString(")\n")
	src.WriteString(`)
type Post struct { Title string; Published bool }
type PostPublished struct { ID int }
type SendReceipt struct { ID int }
var (
 ctx context.Context
 cmd *command.Command
 c struct{Title string}
 NewService func() int
 client *httpclient.Client
 store *cache.Cache
 disk storage.Storage
 data []byte
 index *search.Index
 dispatcher queue.Dispatcher
 SendReceiptJob queue.Definition[SendReceipt]
 schedule *scheduler.Scheduler
 service struct{Report,RequestReview func(context.Context) error}
 bus *events.Bus
 run *workflow.Run
 mailer *mail.Mailer
 sender notification.Sender
 flags *feature.Features
 registry *metrics.Registry
 reader secret.Reader
 posts []Post
 id int
 ids []int
 key,term,email,name,body,title,tenantID,note string
)
`)
	// Each example runs in its own scope. Consume results without adding behavior to the snippets.
	results := map[string]string{
		"env": "port", "validation": "post, err", "httpclient": "posts, err", "cache": "post, found, err",
		"storage": "err", "sqlite": "db, err", "search": "result, err", "queue": "err", "events": "err",
		"workflow": "err", "mail": "err", "notification": "err", "feature": "enabled", "secret": "value, err",
		"crypt": "plain, err", "process": "result, err", "collection": "published", "strings": "title", "godump": "text",
	}
	for _, lib := range libraryGuide {
		if lib.pkg == "" {
			continue
		}
		signature := "()"
		switch lib.page {
		case "web":
			signature = "(ctx web.Context, post Post) error"
		case "validation":
			signature = "(ctx web.Context)"
		}
		fmt.Fprintf(&src, "// check%s checks the published call shape.\nfunc check%s%s {\n%s\n", lib.page, lib.page, signature, lib.example)
		if names := results[lib.page]; names != "" {
			fmt.Fprintf(&src, "_ = []any{%s}\n", names)
		}
		src.WriteString("}\n")
	}
	dir := t.TempDir()
	for name, content := range map[string]string{"go.mod": mod.String(), "examples.go": src.String()} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "go", "build", "-mod=mod", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile library examples: %v\n%s", err, out)
	}
}
