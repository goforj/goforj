//go:build integration

package scenarios

import (
	"testing"

	"goforj.dev/internal/logger"
	"goforj.dev/internal/testkit"
)

// TestArticleAuthorization exercises the checkout's maker before the framework release.
func TestArticleAuthorization(t *testing.T) {
	defer testkit.CleanupIntegrationHarness()
	err := Validate(ValidateOptions{
		Logger: logger.NewSilentLogger(), WorkDir: t.TempDir(),
		IDs: []string{"article-authorization"}, ForjExec: testkit.EnsureIntegrationForjBinary(t),
		Environment: testkit.IntegrationGoProcessEnv(t, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
}
