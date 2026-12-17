package guidelines

import (
	_ "embed"
	"path/filepath"
)

//go:embed go-style/guide.md
var styleGuide string

//go:embed go-style/decisions.md
var styleDecisions string

//go:embed go-style/best-practices.md
var stylePractices string

// GoStyleFiles supplies the same offline reference to Projects and evaluation sessions.
func GoStyleFiles() map[string][]byte {
	return map[string][]byte{
		filepath.Join(".goforj", "go-style", "guide.md"):          []byte(styleGuide),
		filepath.Join(".goforj", "go-style", "decisions.md"):      []byte(styleDecisions),
		filepath.Join(".goforj", "go-style", "best-practices.md"): []byte(stylePractices),
	}
}
