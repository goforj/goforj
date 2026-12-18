package eval

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/atlas"
	"goforj.dev/internal/atlas/guidelines"
)

// TestWireOutputParityRequiresAuthoritativeRegeneration verifies generated output is compared only inside a disposable verifier clone.
func TestWireOutputParityRequiresAuthoritativeRegeneration(t *testing.T) {
	runner := &fakeCommandRunner{files: map[string][]byte{"app/wire/wire_gen.go": []byte("generated")}}
	probe := func(ctx context.Context, runner CommandRunner, project VerifierProject) EndpointResult {
		return runStandardProjectChecks(ctx, runner, project, defaultWireBuildCommands(), nil)[0]
	}
	result := probe(context.Background(), runner, VerifierProject{})
	if result.Status != EndpointPassed {
		t.Fatalf("golden parity = %#v", result)
	}
	if len(runner.commands) != 2 || !slices.Equal(runner.commands[0], []string{"forj", "build"}) {
		t.Fatalf("commands = %#v", runner.commands)
	}

	runner = &fakeCommandRunner{files: map[string][]byte{"app/wire/wire_gen.go": []byte("manual edit")}}
	runner.onRun = func(command []string) {
		if slices.Equal(command, []string{"forj", "build"}) {
			runner.files["app/wire/wire_gen.go"] = []byte("generated")
		}
	}
	result = probe(context.Background(), runner, VerifierProject{})
	if result.Status != EndpointFailed || result.ID != "wire-output-parity" {
		t.Fatalf("manual output mutant = %#v", result)
	}

	runner = &fakeCommandRunner{}
	runner.onRun = func(command []string) {
		if slices.Equal(command, []string{"forj", "build"}) {
			runner.files["app/wire/wire_gen.go"] = []byte("generated")
		}
	}
	result = probe(context.Background(), runner, VerifierProject{})
	if result.Status != EndpointFailed || result.ID != "wire-output-parity" {
		t.Fatalf("missing generated output mutant = %#v", result)
	}

	files := make(map[string][]byte, maxWireOutputFiles+1)
	for index := 0; index <= maxWireOutputFiles; index++ {
		files[fmt.Sprintf("app/%02d/wire_gen.go", index)] = []byte("generated")
	}
	runner = &fakeCommandRunner{files: files}
	result = probe(context.Background(), runner, VerifierProject{})
	if result.Status != EndpointFailed || !strings.Contains(result.Details, "exceeds") || len(runner.commands) != 0 {
		t.Fatalf("oversized Wire surface = %#v; commands = %#v", result, runner.commands)
	}
}

// TestStandardProjectChecksReuseOnePrivateSession keeps full compilation on the cache warmed by authoritative Wire regeneration.
func TestStandardProjectChecksReuseOnePrivateSession(t *testing.T) {
	runner := &fakeCommandRunner{files: map[string][]byte{"app/wire/wire_gen.go": []byte("generated")}}
	checks := runStandardProjectChecks(context.Background(), runner, VerifierProject{}, defaultWireBuildCommands(), nil)
	if len(checks) != 2 || checks[0].ID != "wire-output-parity" || checks[1].ID != "project-compile" {
		t.Fatalf("checks = %#v", checks)
	}
	if runner.opens != 1 {
		t.Fatalf("isolated verifier sessions = %d, want 1", runner.opens)
	}
	want := [][]string{{"forj", "build"}, {"go", "test", "./..."}}
	if !slices.EqualFunc(runner.commands, want, func(left, right []string) bool { return slices.Equal(left, right) }) {
		t.Fatalf("commands = %#v, want %#v", runner.commands, want)
	}
}

// TestStandardProjectChecksRegeneratesEveryAppBeforeParityComparison prevents stale additional-App Wire output from false-passing.
func TestStandardProjectChecksRegeneratesEveryAppBeforeParityComparison(t *testing.T) {
	files := map[string][]byte{
		"app/wire/wire_gen.go":            []byte("default-generated"),
		"app/statuspage/wire/wire_gen.go": []byte("manually-edited"),
	}
	runner := &fakeCommandRunner{files: files}
	runner.onRun = func(command []string) {
		if slices.Equal(command, []string{"forj", "statuspage", "build"}) {
			runner.files["app/statuspage/wire/wire_gen.go"] = []byte("statuspage-generated")
		}
	}
	checks := runStandardProjectChecks(context.Background(), runner, VerifierProject{}, [][]string{{"forj", "build"}, {"forj", "statuspage", "build"}}, nil)
	if len(checks) != 1 || checks[0].ID != "wire-output-parity" || checks[0].Status != EndpointFailed {
		t.Fatalf("checks = %#v, want additional-App parity failure", checks)
	}
	if len(runner.commands) != 2 {
		t.Fatalf("build commands = %#v, want both App builds before comparison", runner.commands)
	}
}

// TestSurfaceVerifierUsesSyntaxAndStopsBeforeExecutingInvalidCandidates proves comments cannot satisfy contracts and static failures do not run code.
func TestSurfaceVerifierUsesSyntaxAndStopsBeforeExecutingInvalidCandidates(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "internal", "feature", "command.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	valid := `package feature
import "context"
type Service struct{}
func (*Service) Find(context.Context, string) {}
type ShowCmd struct{ service *Service }
func (command *ShowCmd) Run(ctx context.Context) { command.service.Find(ctx, "42") }
`
	if err := os.WriteFile(path, []byte(valid), 0o644); err != nil {
		t.Fatal(err)
	}
	contract := surfaceContract{
		id:             "surface-test/v1",
		allowedChanges: []string{"internal/feature/*.go"},
		sources:        []sourceContract{{id: "shape", paths: []string{"internal/feature/*.go"}, identifiers: []string{"ShowCmd", "Service"}, selectorCalls: []string{"Find"}, forbiddenCalls: []string{"Background"}}},
		commands:       []commandContract{{id: "build", arguments: []string{"forj", "build"}}},
	}
	runner := &fakeCommandRunner{}
	verifier := newSurfaceVerifier(runner, contract)
	result, err := verifier.Verify(context.Background(), VerificationInput{ProjectRoot: root})
	if err != nil {
		t.Fatalf("Verify(): %v", err)
	}
	if result.FrameworkOutcome.Status != EndpointPassed || len(runner.commands) != 1 {
		t.Fatalf("valid result = %#v; commands = %#v", result, runner.commands)
	}
	mutant := `package feature
import "context"
// ShowCmd Service Find are comments, not implementation evidence.
func Run() { _ = context.Background() }
`
	if err := os.WriteFile(path, []byte(mutant), 0o644); err != nil {
		t.Fatal(err)
	}
	runner.commands = nil
	result, err = verifier.Verify(context.Background(), VerificationInput{ProjectRoot: root})
	if err != nil {
		t.Fatalf("Verify(mutant): %v", err)
	}
	if result.FrameworkOutcome.Status != EndpointFailed || len(runner.commands) != 0 {
		t.Fatalf("mutant result = %#v; commands = %#v", result, runner.commands)
	}
}

// TestSurfaceVerifierRejectsOutOfScopeChanges keeps semantic success from hiding unrelated Project mutation.
func TestSurfaceVerifierRejectsOutOfScopeChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "internal", "feature", "feature.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("package feature\ntype Feature struct{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	verifier := newSurfaceVerifier(&fakeCommandRunner{}, surfaceContract{
		id:             "ownership-test/v1",
		allowedChanges: []string{"internal/feature/*.go"},
		sources:        []sourceContract{{id: "shape", paths: []string{"internal/feature/*.go"}, identifiers: []string{"Feature"}}},
	})
	result, err := verifier.Verify(context.Background(), VerificationInput{ProjectRoot: root, Changes: []ProjectChange{{Path: "app/routes.go"}}})
	if err != nil {
		t.Fatalf("Verify(): %v", err)
	}
	if result.FrameworkOutcome.Status != EndpointFailed {
		t.Fatalf("result = %#v", result)
	}
}

// TestVerifySurfaceTextAbsentIgnoresGoComments proves protected syntax checks do not reject explanatory prose.
func TestVerifySurfaceTextAbsentIgnoresGoComments(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "routes.go")
	if err := os.WriteFile(path, []byte("package app\n\n// The admin App owns /api/v1/audits.\n"), 0o644); err != nil {
		t.Fatalf("write routes: %v", err)
	}
	result := verifySurfaceTextAbsent(root, textExclusion{id: "route-isolation", paths: []string{"routes.go"}, text: "/api/v1/audits"})
	if result.Status != EndpointPassed {
		t.Fatalf("comment-only result = %#v", result)
	}
	if err := os.WriteFile(path, []byte("package app\n\nconst route = \"/api/v1/audits\"\n"), 0o644); err != nil {
		t.Fatalf("write protected route: %v", err)
	}
	result = verifySurfaceTextAbsent(root, textExclusion{id: "route-isolation", paths: []string{"routes.go"}, text: "/api/v1/audits"})
	if result.Status != EndpointFailed {
		t.Fatalf("string-literal result = %#v", result)
	}
}

// TestSurfaceVerifierAllowsToolDerivedOutputs keeps build products from being misclassified as application ownership.
func TestSurfaceVerifierAllowsToolDerivedOutputs(t *testing.T) {
	result := verifySurfaceOwnership([]ProjectChange{
		{Path: "go.sum"},
		{Path: "bin"},
		{Path: "bin/app"},
		{Path: "build"},
		{Path: "build/api_index.json"},
		{Path: "storage", After: ProjectPathState{Kind: "directory"}},
		{Path: "storage/app/private", After: ProjectPathState{Kind: "directory"}},
		{Path: "internal/avatars/storage", After: ProjectPathState{Kind: "directory"}},
		{Path: "internal/avatars/storage/app/private", After: ProjectPathState{Kind: "directory"}},
		{Path: "app/wire/wire_gen.go"},
		{Path: "internal/database/_data", After: ProjectPathState{Kind: "directory"}},
		{Path: "internal/database/_data/sqlite/app.db"},
		{Path: "_data", After: ProjectPathState{Kind: "directory"}},
		{Path: "_data/sqlite", After: ProjectPathState{Kind: "directory"}},
		{Path: "_data/sqlite/app.db"},
	}, nil)
	if result.Status != EndpointPassed {
		t.Fatalf("result = %#v", result)
	}
}

// TestSurfaceVerifierRejectsSourceInsideNestedRuntimeStorage proves the directory exception cannot hide an authored Go package.
func TestSurfaceVerifierRejectsSourceInsideNestedRuntimeStorage(t *testing.T) {
	result := verifySurfaceOwnership(
		[]ProjectChange{{Path: "internal/avatars/storage/service.go", After: ProjectPathState{Kind: "file"}}},
		[]string{"internal/avatars/avatar_storage.go"},
	)
	if result.Status != EndpointFailed {
		t.Fatalf("ownership result = %#v, want nested storage source rejected", result)
	}
}

// TestSurfaceVerifierAllowsOwnedPackageDirectories keeps new cohesive package roots aligned with their reviewed file patterns.
func TestSurfaceVerifierAllowsOwnedPackageDirectories(t *testing.T) {
	result := verifySurfaceOwnership(
		[]ProjectChange{{Path: "internal/audits", After: ProjectPathState{Kind: "directory"}}},
		[]string{"internal/audits/*.go"},
	)
	if result.Status != EndpointPassed {
		t.Fatalf("result = %#v", result)
	}
}

// TestSurfaceVerifierAcceptsReviewedIdentifierFamilies keeps cohesive package naming flexible without weakening required structure.
func TestSurfaceVerifierAcceptsReviewedIdentifierFamilies(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "internal", "profiles", "cache.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("package profiles\ntype Cache struct{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	contract := sourceContract{id: "profile-cache", paths: []string{"internal/profiles/*.go"}, identifierChoices: [][]string{{"ProfileCache", "Cache"}}}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointPassed {
		t.Fatalf("cohesive family result = %#v", result)
	}
	contract.identifierChoices = [][]string{{"ProfileCache", "Store"}}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointFailed {
		t.Fatalf("unknown family result = %#v", result)
	}
}

// TestAdditionalAppConfigurationContractAcceptsPersistedAppAndRejectsWatcherOnlyConfig keeps the App declaration independent from its dev watcher.
func TestAdditionalAppConfigurationContractAcceptsPersistedAppAndRejectsWatcherOnlyConfig(t *testing.T) {
	root := t.TempDir()
	contract := promotedSourceContract(t, "create-additional-app/v1", "statuspage-project-config")
	for _, test := range []struct {
		name string
		body string
		want EndpointStatus
	}{
		{
			name: "current app configuration",
			body: "apps:\n  statuspage:\n    components: [web_api]\ndev:\n  apps:\n    statuspage:\n      run: ./bin/statuspage\n",
			want: EndpointPassed,
		},
		{
			name: "stale watcher only configuration",
			body: "dev:\n  apps:\n    statuspage:\n      run: ./bin/statuspage\n",
			want: EndpointFailed,
		},
		{
			name: "wrong app components",
			body: "apps:\n  statuspage:\n    components: [cli]\n",
			want: EndpointFailed,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			writeVerifierFile(t, root, ".goforj.yml", test.body)
			if result := verifySurfaceSource(root, contract); result.Status != test.want {
				t.Fatalf("result = %#v, want %s", result, test.want)
			}
		})
	}
}

// TestScheduleRegistrationDiscovery checks that the App registers a schedule constructor in either supported form.
func TestScheduleRegistrationDiscovery(t *testing.T) {
	const schedule = `package invoices
import (
 "context"
 "time"
)
type ReconcileSchedule struct{}
func NewReconcileSchedule() *ReconcileSchedule { return &ReconcileSchedule{} }
func (*ReconcileSchedule) Interval() (time.Duration, error) { return time.Hour, nil }
func (*ReconcileSchedule) Handle(context.Context) error { return nil }
`
	contract := promotedSourceContract(t, "add-schedule/v1", "schedule-registration")
	for _, tc := range []struct {
		name, path, source string
		extraDeclaration   string
		want               EndpointStatus
	}{
		{name: "wire provider", path: "app/wire/schedules.go", source: `package wire
import "project/internal/invoices"
var appScheduleSet = wire.NewSet(invoices.NewReconcileSchedule)
`, want: EndpointPassed},
		{name: "app collection", path: "app/recurring.go", source: `package app
import (
 "project/internal/invoices"
 "project/internal/schedules"
)
func buildSchedules() any { return schedules.NewAppSchedules(invoices.NewReconcileSchedule()) }
`, want: EndpointPassed},
		{name: "unrelated constructor", extraDeclaration: "func NewUnrelated() any { return nil }\n", path: "app/wire/schedules.go", source: `package wire
import "project/internal/invoices"
var appScheduleSet = wire.NewSet(invoices.NewUnrelated)
`, want: EndpointFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeVerifierFile(t, root, "internal/invoices/reconcile_schedule.go", schedule+tc.extraDeclaration)
			writeVerifierFile(t, root, tc.path, tc.source)
			if result := verifySurfaceSource(root, contract); result.Status != tc.want {
				t.Fatalf("got %#v, want %s", result, tc.want)
			}
		})
	}
}

// TestSurfaceVerifierScopesRelatedEvidenceToDeclarations prevents unused helpers from satisfying behavior owned by another function.
func TestSurfaceVerifierScopesRelatedEvidenceToDeclarations(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "service.go")
	mutant := `package feature
type Repository struct{}
func (Repository) WithTransaction(callback func()) { callback() }
func (Repository) AdjustBalance() {}
func unused(repository Repository) { repository.WithTransaction(func() { repository.AdjustBalance() }) }
func Transfer(repository Repository) { repository.AdjustBalance() }
`
	if err := os.WriteFile(path, []byte(mutant), 0o600); err != nil {
		t.Fatal(err)
	}
	contract := sourceContract{
		id:    "transaction",
		paths: []string{"service.go"},
		declarations: []declarationContract{{
			name:          "Transfer",
			selectorCalls: []string{"WithTransaction", "AdjustBalance"},
			nestedCalls:   []nestedCallContract{{outer: "WithTransaction", inner: "AdjustBalance"}},
		}},
	}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointFailed {
		t.Fatalf("mutant result = %#v, want declaration-scoped failure", result)
	}
	valid := `package feature
type Repository struct{}
func (Repository) WithTransaction(callback func()) { callback() }
func (Repository) AdjustBalance() {}
func Transfer(repository Repository) { repository.WithTransaction(func() { repository.AdjustBalance() }) }
`
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointPassed {
		t.Fatalf("valid result = %#v", result)
	}
}

// TestSurfaceVerifierRejectsTransactionContextDetachment preserves cancellation at the service transaction boundary.
func TestSurfaceVerifierRejectsTransactionContextDetachment(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "service.go")
	mutant := `package feature
import "context"
type Repository struct{}
func (Repository) WithTransaction(context.Context, func()) {}
func (Repository) AdjustBalance() {}
type Service struct{ accounts Repository }
func (service Service) Transfer(ctx context.Context) { service.accounts.WithTransaction(context.Background(), func() { service.accounts.AdjustBalance() }) }
`
	if err := os.WriteFile(path, []byte(mutant), 0o600); err != nil {
		t.Fatal(err)
	}
	contract := sourceContract{
		id:    "transaction",
		paths: []string{"service.go"},
		declarations: []declarationContract{{
			name:           "Transfer",
			receiver:       "Service",
			selectorCalls:  []string{"WithTransaction", "AdjustBalance"},
			forbiddenCalls: []string{"Background"},
			nestedCalls:    []nestedCallContract{{outer: "WithTransaction", inner: "AdjustBalance"}},
		}},
	}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointFailed {
		t.Fatalf("detached context result = %#v, want failure", result)
	}
	valid := strings.Replace(mutant, "context.Background()", "ctx", 1)
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointPassed {
		t.Fatalf("caller context result = %#v, want pass", result)
	}
}

// TestSurfaceVerifierAcceptsEquivalentConcreteRepositoryReceivers keeps interface naming separate from private implementation ownership.
func TestSurfaceVerifierAcceptsEquivalentConcreteRepositoryReceivers(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "internal", "accounts", "repository.go")
	valid := `package accounts
import (
 "context"
 "goforj.dev/orm"
 "example.com/transactioneval/internal/models"
)
type Repository interface {
 AdjustBalance(context.Context, orm.DB, string, int64) error
}
type repository struct{}
func (value *repository) AdjustBalance(ctx context.Context, tx orm.DB, id string, amount int64) error {
 _, err := tx.Query[models.Account]().Where("id = ?", id).Add(ctx, "balance_cents", amount)
 return err
}
`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	contract := promotedSourceContract(t, "add-database-transaction/v2", "transaction-bound-repository")
	if result := verifySurfaceSource(root, contract); result.Status != EndpointPassed {
		t.Fatalf("private repository receiver = %#v", result)
	}
	mutant := strings.Replace(valid, `.Where("id = ?", id)`, "", 1)
	if err := os.WriteFile(path, []byte(mutant), 0o600); err != nil {
		t.Fatal(err)
	}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointFailed {
		t.Fatalf("transaction mutant = %#v, want failure", result)
	}
}

// TestSurfaceVerifierScopesMethodsToTheirOwningReceiver prevents an unrelated type from satisfying a required application boundary.
func TestSurfaceVerifierScopesMethodsToTheirOwningReceiver(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "service.go")
	mutant := `package feature
type Service struct{}
type Decoy struct{}
func (Service) Find() {}
func (Decoy) Run() { Service{}.Find() }
func (Service) Run() {}
`
	if err := os.WriteFile(path, []byte(mutant), 0o600); err != nil {
		t.Fatal(err)
	}
	contract := sourceContract{
		id:    "service-run",
		paths: []string{"service.go"},
		declarations: []declarationContract{{
			name:          "Run",
			receiver:      "Service",
			selectorCalls: []string{"Find"},
		}},
	}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointFailed {
		t.Fatalf("mutant result = %#v, want receiver-scoped failure", result)
	}
}

// TestSurfaceVerifierRecognizesGenericCalls keeps typed helper APIs visible to declaration-scoped contracts.
func TestSurfaceVerifierRecognizesGenericCalls(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "repository.go")
	source := `package feature
type Cache struct{}
func Get[T any](Cache, string) (T, bool) { var zero T; return zero, false }
type Repository struct{ cache Cache }
func (repository Repository) Find() { _, _ = Get[string](repository.cache, "key") }
`
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	contract := sourceContract{
		id:           "generic-call",
		paths:        []string{"repository.go"},
		declarations: []declarationContract{{name: "Find", receiver: "Repository", selectorCalls: []string{"Get"}}},
	}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointPassed {
		t.Fatalf("result = %#v, want generic call recognized", result)
	}
}

// TestSurfaceVerifierAcceptsOneDeclarationScopedCallChoice keeps equivalent handler names local to the required registration method.
func TestSurfaceVerifierAcceptsOneDeclarationScopedCallChoice(t *testing.T) {
	for _, method := range []string{"Handle", "HandleUserCreated"} {
		t.Run(method, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "subscribers.go")
			source := `package notifications
type Handler struct{}
func (Handler) ` + method + `(string) {}
type Subscribers struct{ handler Handler }
func (subscribers *Subscribers) Register(userID string) { subscribers.handler.` + method + `(userID) }
`
			if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			contract := sourceContract{
				id:    "subscriber-call-choice",
				paths: []string{"subscribers.go"},
				declarations: []declarationContract{{
					name:                "Register",
					receiver:            "Subscribers",
					selectorCallChoices: [][]string{{"Handle", "HandleUserCreated"}},
				}},
			}
			if result := verifySurfaceSource(root, contract); result.Status != EndpointPassed {
				t.Fatalf("%s result = %#v, want pass", method, result)
			}
			mutant := strings.Replace(source, "."+method+"(userID)", ".Record(userID)", 1)
			if err := os.WriteFile(path, []byte(mutant), 0o600); err != nil {
				t.Fatal(err)
			}
			if result := verifySurfaceSource(root, contract); result.Status != EndpointFailed {
				t.Fatalf("unrelated call result = %#v, want failure", result)
			}
		})
	}
}

// TestSurfaceVerifierReportsCandidateTestsAsNonGatingQuality keeps authored coverage visible without making candidate code its own oracle.
func TestSurfaceVerifierReportsCandidateTestsAsNonGatingQuality(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "internal", "feature", "service.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("package feature\ntype Service struct{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	verifier := newSurfaceVerifier(&fakeCommandRunner{}, surfaceContract{
		id:                  "quality-test/v1",
		allowedChanges:      []string{"internal/feature/*.go"},
		qualityTestPatterns: []string{"internal/feature/*_test.go"},
		sources:             []sourceContract{{id: "shape", paths: []string{"internal/feature/*.go"}, identifiers: []string{"Service"}}},
	})
	result, err := verifier.Verify(context.Background(), VerificationInput{
		ProjectRoot: root,
		Changes:     []ProjectChange{{Path: "internal/feature/service.go", After: ProjectPathState{Kind: "file"}}},
	})
	if err != nil {
		t.Fatalf("Verify(): %v", err)
	}
	if result.FrameworkOutcome.Status != EndpointPassed {
		t.Fatalf("framework outcome = %#v, want quality signal to remain non-gating", result.FrameworkOutcome)
	}
	qualityCheck := surfaceCheckByID(result.Checks, "test-function-added")
	if qualityCheck == nil || qualityCheck.Kind != RequirementQuality || qualityCheck.Status != EndpointFailed {
		t.Fatalf("quality check = %#v", result.Checks)
	}
	testPath := filepath.Join(root, "internal", "feature", "service_test.go")
	if err := os.WriteFile(testPath, []byte("package feature\n\nimport \"testing\"\n\nfunc TestService(t *testing.T) {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err = verifier.Verify(context.Background(), VerificationInput{
		ProjectRoot: root,
		Changes: []ProjectChange{
			{Path: "internal/feature/service.go", After: ProjectPathState{Kind: "file"}},
			{Path: "internal/feature/service_test.go", After: ProjectPathState{Kind: "file"}},
		},
	})
	if err != nil {
		t.Fatalf("Verify(with test): %v", err)
	}
	qualityCheck = surfaceCheckByID(result.Checks, "test-function-added")
	if qualityCheck == nil || qualityCheck.Status != EndpointPassed {
		t.Fatalf("quality check = %#v, want focused test reported", result.Checks)
	}
}

func TestVerifyChangedGoFormattingReportsCandidateSourceQuality(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "internal", "photos", "photo.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("package photos\ntype Photo struct{ ID int }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changes := []ProjectChange{{Path: "internal/photos/photo.go", After: ProjectPathState{Kind: "file"}}}
	result := verifyChangedGoFormatting(root, changes)
	if result.Status != EndpointFailed || result.Kind != RequirementQuality {
		t.Fatalf("unformatted result = %#v", result)
	}
	if err := os.WriteFile(path, []byte("package photos\n\ntype Photo struct {\n\tID int\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result = verifyChangedGoFormatting(root, changes)
	if result.Status != EndpointPassed {
		t.Fatalf("formatted result = %#v", result)
	}
}

// surfaceCheckByID keeps quality assertions independent from other non-gating signals added to the verifier.
func surfaceCheckByID(checks []EndpointResult, id string) *EndpointResult {
	for index := range checks {
		if checks[index].ID == id {
			return &checks[index]
		}
	}
	return nil
}

// TestRequiredSurfaceChangesRejectsDisconnectedApplicationCode requires a framework registration edit without dictating the constructor name.
func TestRequiredSurfaceChangesRejectsDisconnectedApplicationCode(t *testing.T) {
	patterns := []string{"app/wire/inject_services_app.go"}
	disconnected := []ProjectChange{{Path: "internal/reports/delivery.go", After: ProjectPathState{Kind: "file"}}}
	if result := verifyRequiredSurfaceChanges(disconnected, patterns); result.Status != EndpointFailed {
		t.Fatalf("disconnected result = %#v, want registration failure", result)
	}
	connected := append(disconnected, ProjectChange{Path: "app/wire/inject_services_app.go", After: ProjectPathState{Kind: "file"}})
	if result := verifyRequiredSurfaceChanges(connected, patterns); result.Status != EndpointPassed {
		t.Fatalf("connected result = %#v", result)
	}
}

// TestSurfaceVerifierTreatsQualityTestsAsOwnedChanges keeps encouraged focused coverage inside the change budget.
func TestSurfaceVerifierTreatsQualityTestsAsOwnedChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "internal", "feature", "service_test.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("package feature\n\nimport \"testing\"\n\nfunc TestService(t *testing.T) {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	verifier := newSurfaceVerifier(&fakeCommandRunner{}, surfaceContract{
		id:                  "quality-test-ownership/v1",
		allowedChanges:      []string{"internal/feature/service.go"},
		qualityTestPatterns: []string{"internal/feature/*_test.go"},
	})
	result, err := verifier.Verify(context.Background(), VerificationInput{
		ProjectRoot: root,
		Changes:     []ProjectChange{{Path: "internal/feature/service_test.go", After: ProjectPathState{Kind: "file"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !checkHasStatus(result.Checks, "change-ownership", EndpointPassed) {
		t.Fatalf("checks = %#v", result.Checks)
	}
}

// TestPromotedSurfaceContractsOwnConventionalCompanionChanges protects valid tests and Wire placement from false ownership failures.
func TestPromotedSurfaceContractsOwnConventionalCompanionChanges(t *testing.T) {
	contracts := map[string]surfaceContract{}
	for _, contract := range promotedSurfaceContracts() {
		contracts[contract.id] = contract
	}
	tests := []struct {
		name     string
		contract string
		changes  []ProjectChange
	}{
		{
			name:     "lifecycle test filename",
			contract: "add-app-lifecycle-hook/v1",
			changes:  []ProjectChange{{Path: "app/readiness_test.go", After: ProjectPathState{Kind: "file"}}},
		},
		{
			name:     "event test",
			contract: "add-event-subscriber/v1",
			changes:  []ProjectChange{{Path: "internal/invoices/paid_event_test.go", After: ProjectPathState{Kind: "file"}}},
		},
		{
			name:     "repository injector",
			contract: "add-database-transaction/v2",
			changes:  []ProjectChange{{Path: "app/wire/inject_repositories_app.go", After: ProjectPathState{Kind: "file"}}},
		},
		{
			name:     "attachment storage driver dependency",
			contract: "choose-storage-for-files/v1",
			changes:  []ProjectChange{{Path: "go.mod", After: ProjectPathState{Kind: "file"}}},
		},
		{
			name:     "attachment app registration",
			contract: "choose-storage-for-files/v1",
			changes:  []ProjectChange{{Path: "app/wire/app.go", After: ProjectPathState{Kind: "file"}}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			contract, ok := contracts[test.contract]
			if !ok {
				t.Fatalf("contract %q not found", test.contract)
			}
			ownedPatterns := append(append([]string(nil), contract.allowedChanges...), contract.qualityTestPatterns...)
			if result := verifySurfaceOwnership(test.changes, ownedPatterns); result.Status != EndpointPassed {
				t.Fatalf("ownership result = %#v", result)
			}
		})
	}
}

// TestChooseStorageForFilesResolvesAttachmentsAtIOBoundary permits construction to retain the manager while requiring named storage for both operations.
func TestChooseStorageForFilesResolvesAttachmentsAtIOBoundary(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "internal", "invoices", "attachment_service.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	source := `package invoices

import (
	"context"

	"example.test/internal/resources/storages"
)

type Attachment struct{ Path string }

type AttachmentService struct{ manager *storages.Manager }

func NewAttachmentService(manager *storages.Manager) *AttachmentService {
	return &AttachmentService{manager: manager}
}

func (service *AttachmentService) Store(ctx context.Context, path string, body []byte) (Attachment, error) {
	if err := service.manager.Attachments().Put(ctx, path, body); err != nil {
		return Attachment{}, err
	}
	return Attachment{Path: path}, nil
}

func (service *AttachmentService) Read(ctx context.Context, path string) ([]byte, error) {
	return service.manager.Attachments().Get(ctx, path)
}
`
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	var attachmentBoundary sourceContract
	for _, contract := range promotedSurfaceContracts() {
		if contract.id != "choose-storage-for-files/v1" {
			continue
		}
		for _, source := range contract.sources {
			if source.id == "attachment-service-boundary" {
				attachmentBoundary = source
				break
			}
		}
	}
	if attachmentBoundary.id == "" {
		t.Fatal("attachment storage boundary contract is absent")
	}
	if result := verifySurfaceSource(root, attachmentBoundary); result.Status != EndpointPassed {
		t.Fatalf("attachment boundary result = %#v", result)
	}
	constructorResolved := `package invoices

import (
	"context"

	"example.test/internal/resources/storages"
	"goforj.dev/storage"
)

type Attachment struct{ Path string }

type AttachmentService struct{ disk storage.Storage }

func NewAttachmentService(manager *storages.Manager) *AttachmentService {
	return &AttachmentService{disk: manager.Attachments()}
}

func (service *AttachmentService) Store(ctx context.Context, path string, body []byte) (Attachment, error) {
	if err := service.disk.Put(ctx, path, body); err != nil {
		return Attachment{}, err
	}
	return Attachment{Path: path}, nil
}

func (service *AttachmentService) Read(ctx context.Context, path string) ([]byte, error) {
	return service.disk.Get(ctx, path)
}
`
	if err := os.WriteFile(path, []byte(constructorResolved), 0o600); err != nil {
		t.Fatal(err)
	}
	if result := verifySurfaceSource(root, attachmentBoundary); result.Status != EndpointPassed {
		t.Fatalf("constructor-resolved attachment boundary result = %#v", result)
	}
}

// TestApplicationBehaviorProbesExerciseDisclosedWorkflows keeps supervisor probes aligned with their public task contracts.
func TestApplicationBehaviorProbesExerciseDisclosedWorkflows(t *testing.T) {
	if strings.Contains(lifecycleReadinessBehaviorProbe, `"readiness"`) || !strings.Contains(lifecycleReadinessBehaviorProbe, "lifecycle.Start(ctx)") || !strings.Contains(lifecycleReadinessBehaviorProbe, "errors.Is(err, failure)") {
		t.Fatalf("lifecycle probe must execute the registered hook without a reserved fixture ID:\n%s", lifecycleReadinessBehaviorProbe)
	}
	if !strings.HasPrefix(domainEventBehaviorProbe, "package notifications_test\n") {
		t.Fatal("the publication observer must compile outside notifications so application imports cannot create a test cycle")
	}
	if strings.Contains(domainEventBehaviorProbe, ".Publish(") || strings.Contains(domainEventBehaviorProbe, "NewSubscribers(") || !strings.Contains(domainEventBehaviorProbe, "bus.Subscribe(ctx,") || !strings.Contains(domainEventBehaviorProbe, "service.Create(") {
		t.Fatalf("event probe must observe typed publication without prescribing the candidate's handler constructor:\n%s", domainEventBehaviorProbe)
	}
	if strings.Contains(receiptMailBehaviorProbe, "receiptContent(") || !strings.Contains(receiptMailBehaviorProbe, "delivery.To[0].Email != recipient") || !strings.Contains(receiptMailBehaviorProbe, `strings.Contains(delivery.Subject, "invoice-42")`) || !strings.Contains(receiptMailBehaviorProbe, `strings.Contains(delivery.Text, "125.00")`) {
		t.Fatalf("mail probe must inspect one real delivery without a private formatter contract:\n%s", receiptMailBehaviorProbe)
	}
	if strings.Contains(jsonAPIFeatureBehaviorProbe, "ada@example.test") || strings.Contains(jsonAPIFeatureBehaviorProbe, "user.Email !=") || strings.Contains(jsonAPIFeatureBehaviorProbe, ".Show(") || !strings.Contains(jsonAPIFeatureBehaviorProbe, "route.Handler()") || !strings.Contains(jsonAPIFeatureBehaviorProbe, `user.ID != "42"`) {
		t.Fatalf("JSON API probe must verify HTTP behavior through the registered route without pinning a handler name or undocumented fixture email:\n%s", jsonAPIFeatureBehaviorProbe)
	}
	if strings.Contains(uploadWorkflowBehaviorProbe, "memorystorage") || !strings.Contains(uploadWorkflowBehaviorProbe, "disk.putContext != ctx") || !strings.Contains(uploadWorkflowBehaviorProbe, "manager.WithObserver(storages.ObserverFunc") || !strings.Contains(uploadWorkflowBehaviorProbe, "manager.Uploads().Get(ctx, upload.Path)") || !strings.Contains(uploadWorkflowBehaviorProbe, "managerPutContext != ctx") || !strings.Contains(uploadWorkflowBehaviorProbe, "nested/../../hello.txt") || !strings.Contains(uploadWorkflowBehaviorProbe, "reflect.ValueOf(NewService)") {
		t.Fatalf("upload probe must verify context-bound traversal-safe behavior across supported storage injection shapes:\n%s", uploadWorkflowBehaviorProbe)
	}

	httpDefinition, err := LoadDefinition(filepath.Join("evaluations", "add_outbound_http_integration"))
	if err != nil {
		t.Fatalf("LoadDefinition(outbound HTTP): %v", err)
	}
	for _, requirement := range []string{"NewClient(baseURL string)", "GET /rates/{country}", `{"country":"US","percent":7.25}`} {
		if !strings.Contains(httpDefinition.Prompt, requirement) {
			t.Fatalf("outbound HTTP prompt omits remote contract %q: %s", requirement, httpDefinition.Prompt)
		}
	}
	eventDefinition, err := LoadDefinition(filepath.Join("evaluations", "publish_domain_event"))
	if err != nil {
		t.Fatalf("LoadDefinition(domain event): %v", err)
	}
	for _, requirement := range []string{"Create(ctx, CreateUserInput)", "UserEvents", "NewUserEventPublisher"} {
		if !strings.Contains(eventDefinition.Prompt, requirement) {
			t.Fatalf("domain event prompt omits public workflow contract %q: %s", requirement, eventDefinition.Prompt)
		}
	}
}

// TestDomainEventPublisherExpressionAcceptsEitherApplicationPackage keeps equivalent adapters inside the disclosed task boundary.
func TestDomainEventPublisherExpressionAcceptsEitherApplicationPackage(t *testing.T) {
	for _, test := range []struct {
		name       string
		directory  string
		expression string
	}{
		{name: "users", directory: "users", expression: "users.NewUserEventPublisher"},
		{name: "events", directory: "events", expression: "appevents.NewUserEventPublisher"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			for _, directory := range []string{"users", "events"} {
				path := filepath.Join(root, "internal", directory)
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatal(err)
				}
				body := "package " + directory + "\n"
				if directory == test.directory {
					body += "func NewUserEventPublisher(any) any { return nil }\n"
				}
				if err := os.WriteFile(filepath.Join(path, "publisher.go"), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			expression, err := domainEventPublisherExpression(root)
			if err != nil || expression != test.expression {
				t.Fatalf("domainEventPublisherExpression() = %q, %v, want %q", expression, err, test.expression)
			}
		})
	}
}

// TestDomainEventTypeExpressionAcceptsDisclosedNames keeps the behavior probe aligned with both prompt-approved event names.
func TestDomainEventTypeExpressionAcceptsDisclosedNames(t *testing.T) {
	for _, name := range []string{"UserCreated", "UserCreatedEvent"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			directory := filepath.Join(root, "internal", "events")
			if err := os.MkdirAll(directory, 0o755); err != nil {
				t.Fatal(err)
			}
			body := "package events\ntype " + name + " struct { UserID string }\n"
			if err := os.WriteFile(filepath.Join(directory, "event.go"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			expression, err := domainEventTypeExpression(root)
			if err != nil || expression != "appevents."+name {
				t.Fatalf("domainEventTypeExpression() = %q, %v, want %q", expression, err, "appevents."+name)
			}
		})
	}
}

// TestDomainEventTypeExpressionResolvesOneIdentity distinguishes two spellings for one event from two independent events.
func TestDomainEventTypeExpressionResolvesOneIdentity(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		want string
	}{
		{name: "alias", body: "package events\ntype UserCreated struct{}\ntype UserCreatedEvent = UserCreated\n", want: "appevents.UserCreated"},
		{name: "reverse alias", body: "package events\ntype UserCreatedEvent struct{}\ntype UserCreated = UserCreatedEvent\n", want: "appevents.UserCreatedEvent"},
		{name: "missing", body: "package events\n"},
		{name: "ambiguous", body: "package events\ntype UserCreated struct{}\ntype UserCreatedEvent struct{}\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			directory := filepath.Join(root, "internal", "events")
			if err := os.MkdirAll(directory, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(directory, "event.go"), []byte(test.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if expression, err := domainEventTypeExpression(root); expression != test.want || (err != nil) != (test.want == "") {
				t.Fatalf("expression = %q, err = %v, want %q", expression, err, test.want)
			}
		})
	}
	if expression, err := domainEventTypeExpression(t.TempDir()); err == nil {
		t.Fatalf("domainEventTypeExpression() without internal/events = %q, want error", expression)
	}
}

// TestUploadWorkflowContractAcceptsEitherNamedStorageInjectionShape keeps disk selection at either the provider or service boundary.
func TestUploadWorkflowContractAcceptsEitherNamedStorageInjectionShape(t *testing.T) {
	var upload surfaceContract
	for _, contract := range promotedSurfaceContracts() {
		if contract.id == "add-upload-workflow/v1" {
			upload = contract
			break
		}
	}
	if upload.id == "" {
		t.Fatal("upload workflow contract is absent")
	}
	var boundary, registration *sourceContract
	for index := range upload.sources {
		source := &upload.sources[index]
		switch source.id {
		case "upload-boundary":
			boundary = source
		case "uploads-storage-registration":
			registration = source
		}
	}
	if boundary == nil || len(boundary.declarations) == 0 {
		t.Fatal("upload boundary contract is absent")
	}
	if len(boundary.declarations[0].selectorCalls) != 0 {
		t.Fatalf("upload behavior must be established by the probe, not a storage method spelling: %#v", boundary.declarations[0])
	}
	if registration == nil || !slices.Contains(registration.selectorCalls, "Uploads") || !slices.Contains(registration.paths, "app/wire/inject_services_app.go") || !slices.Contains(registration.paths, "internal/uploads/service.go") {
		t.Fatalf("named storage registration must accept provider or service resolution while requiring the purpose-named disk: %#v", registration)
	}
}

// TestVerifyCandidateTestQualityRejectsHelpersAndInvalidSignatures keeps filenames and Test-prefixed helpers from becoming a quality signal.
func TestVerifyCandidateTestQualityRejectsHelpersAndInvalidSignatures(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "feature_test.go")
	changes := []ProjectChange{{Path: "feature_test.go", After: ProjectPathState{Kind: "file"}}}
	for name, body := range map[string]string{
		"empty":             "package feature\n",
		"helper":            "package feature\nfunc helper() {}\n",
		"test-like helper":  "package feature\n\nimport \"testing\"\n\nfunc Tester(t *testing.T) {}\n",
		"invalid signature": "package feature\nfunc TestFeature(value string) {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			result := verifyCandidateTestQuality(root, changes, []string{"*_test.go"})
			if result.Status != EndpointFailed {
				t.Fatalf("result = %#v, want invalid test rejected", result)
			}
		})
	}
	if err := os.WriteFile(path, []byte("package feature\n\nimport check \"testing\"\n\nfunc TestFeature(t *check.T) {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if result := verifyCandidateTestQuality(root, changes, []string{"*_test.go"}); result.Status != EndpointPassed {
		t.Fatalf("aliased testing import result = %#v, want valid test accepted", result)
	}
}

// TestSurfaceVerifierRelatesRoutesToTheirAssignedGroup rejects a compiling route placed in the public group.
func TestSurfaceVerifierRelatesRoutesToTheirAssignedGroup(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "routes.go")
	mutant := `package app
func routes(invoicesController Controller) {
	publicRoutes := concat(invoicesController.Routes())
	protectedRoutes := concat()
	_, _ = publicRoutes, protectedRoutes
}
`
	if err := os.WriteFile(path, []byte(mutant), 0o600); err != nil {
		t.Fatal(err)
	}
	contract := sourceContract{
		id:    "route-groups",
		paths: []string{"routes.go"},
		assignments: []assignmentContract{
			{name: "publicRoutes", forbiddenIdentifiers: []string{"invoicesController"}},
			{name: "protectedRoutes", identifiers: []string{"invoicesController"}, selectorCalls: []string{"Routes"}},
		},
	}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointFailed {
		t.Fatalf("mutant result = %#v, want wrong-group failure", result)
	}
}

// TestSurfaceVerifierRequiresMiddlewareOnProtectedRouteGroup rejects unrelated middleware evidence.
func TestSurfaceVerifierRequiresMiddlewareOnProtectedRouteGroup(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "routes.go")
	contract := sourceContract{
		id:    "route-groups",
		paths: []string{"routes.go"},
		routeGroups: []routeGroupContract{{
			routesIdentifier:   "protectedRoutes",
			middlewareSelector: "RequireAuth",
		}},
	}
	for name, source := range map[string]string{
		"protected": `package app
func routes() {
	protectedRoutes := routes()
	_ = NewRouteGroup("/api", protectedRoutes, authService.RequireAuth)
}
`,
		"split": `package app
func routes() {
	protectedRoutes := routes()
	_ = NewRouteGroup("/api", protectedRoutes)
	_ = NewRouteGroup("/hello", helloRoutes(), authService.RequireAuth)
}
`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			result := verifySurfaceSource(root, contract)
			if name == "protected" && result.Status != EndpointPassed {
				t.Fatalf("protected route group = %#v", result)
			}
			if name == "split" && result.Status != EndpointFailed {
				t.Fatalf("split route groups = %#v, want failure", result)
			}
		})
	}
}

// TestSurfaceVerifierExcludesCandidateTestsFromSourceEvidence prevents candidate-owned tests from satisfying or invalidating implementation contracts.
func TestSurfaceVerifierExcludesCandidateTestsFromSourceEvidence(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "service.go"), []byte("package feature\ntype Service struct{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testSource := `package feature
import "context"
func candidateEvidence() { _ = context.Background() }
`
	if err := os.WriteFile(filepath.Join(root, "service_test.go"), []byte(testSource), 0o600); err != nil {
		t.Fatal(err)
	}
	contract := sourceContract{id: "service", paths: []string{"*.go"}, identifiers: []string{"Service"}, forbiddenCalls: []string{"Background"}}
	if result := verifySurfaceSource(root, contract); result.Status != EndpointPassed {
		t.Fatalf("result = %#v, want candidate tests excluded", result)
	}
}

// TestRunIsolatedCommandInstallsSupervisorFiles proves executable behavior comes from verifier-owned source after candidate tests are removed.
func TestRunIsolatedCommandInstallsSupervisorFiles(t *testing.T) {
	runner := &fakeCommandRunner{}
	contract := commandContract{
		id:        "trusted-probe",
		arguments: []string{"go", "test", "./feature"},
		supervisorFiles: []supervisorFile{{
			path: "feature/atlas_eval_test.go",
			body: "package feature\n",
		}},
	}
	result := runIsolatedCommand(context.Background(), runner, VerifierProject{Root: t.TempDir()}, contract)
	if result.Status != EndpointPassed {
		t.Fatalf("result = %#v", result)
	}
	if got := string(runner.files["feature/atlas_eval_test.go"]); got != "package feature\n" {
		t.Fatalf("supervisor file = %q", got)
	}
}

// TestAppHTTPTestOwnership keeps authored integration tests separate from generated facade code and other Apps.
func TestAppHTTPTestOwnership(t *testing.T) {
	file := ProjectPathState{Kind: "file", Mode: 0644}
	for _, tc := range []struct {
		path          string
		before, after ProjectPathState
		want          bool
	}{
		{"internal/testing/app/invoices_test.go", ProjectPathState{}, file, true},
		{"app/invoices_test.go", ProjectPathState{}, file, true},
		{"app/admin/audits_test.go", ProjectPathState{}, file, false},
		{"internal/testing/admin/audits_test.go", ProjectPathState{}, file, false},
		{"internal/testing/app/health_generated_test.go", file, file, false},
		{"internal/testing/app/app.go", ProjectPathState{}, file, false},
		{"internal/testing/app/link_test.go", ProjectPathState{}, ProjectPathState{Kind: "symlink"}, false},
	} {
		change := ProjectChange{Path: tc.path, Before: tc.before, After: tc.after}
		if got := newAppHTTPTest(change, "app"); got != tc.want {
			t.Errorf("ownership for %s = %v, want %v", tc.path, got, tc.want)
		}
	}
	named := ProjectChange{Path: "app/admin/audits_test.go", After: file}
	if !newAppHTTPTest(named, "app", "admin") {
		t.Fatal("rejected a new admin App route test")
	}
}

// TestGeneratedStatuspageGuidance requires the precise generated App inventory change and intact user instructions.
func TestGeneratedStatuspageGuidance(t *testing.T) {
	root := t.TempDir()
	config := []byte("project_name: demo\napps:\n  statuspage: {}\n")
	if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), config, 0644); err != nil {
		t.Fatal(err)
	}
	compose := func() string {
		return "# Local rules\n" + guidelines.Block(guidelines.Compose(atlas.Project(root))) + "\n"
	}
	before := compose()
	for _, d := range []string{"cmd/statuspage", "app/statuspage"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "cmd/statuspage/main.go"), []byte("package main"), 0644); err != nil {
		t.Fatal(err)
	}
	after := compose()
	change := ProjectChange{Path: "AGENTS.md", Before: ProjectPathState{Kind: "file", Mode: 0644, Digest: digestBytes([]byte(before))}, After: ProjectPathState{Kind: "file", Mode: 0644}}
	for _, tc := range []struct {
		body string
		want bool
	}{{after, true}, {after + "unrelated", false}, {before, false}} {
		if err := os.WriteFile(filepath.Join(root, change.Path), []byte(tc.body), 0644); err != nil {
			t.Fatal(err)
		}
		if got := generatedStatuspageGuidance(root, change); got != tc.want {
			t.Errorf("generated statuspage guidance = %v, want %v", got, tc.want)
		}
	}
}

// TestMigrationDSLContracts keeps the SQL escape hatch out of routine changes even when the resulting schema is correct.
func TestMigrationDSLContracts(t *testing.T) {
	for _, tc := range []struct {
		evaluation, filename, up, down string
	}{
		{"add-migration", "add_status_to_invoices", `s.AddColumn("invoices", schema.Text("status").Default("open")); s.CreateTable("invoice_labels", schema.ForeignID("invoice_id").References("invoices","id").CascadeOnDelete(),schema.Text("label")); s.UniqueIndex("invoice_labels","invoice_labels_unique","invoice_id","label")`, `s.DropTable("invoice_labels"); s.DropColumn("invoices", "status")`},
		{"create-data-resource", "create_photos", `s.CreateTable("photos", schema.ID("id"))`, `s.DropTable("photos")`},
		{"build-posts-app", "create_posts", `s.CreateTable("posts", schema.ID("id"))`, `s.DropTable("posts")`},
	} {
		t.Run(tc.evaluation, func(t *testing.T) {
			def, err := LoadPromotedDefinition(tc.evaluation)
			if err != nil {
				t.Fatal(err)
			}
			contracts := promotedSurfaceContracts()
			index := slices.IndexFunc(contracts, func(c surfaceContract) bool { return c.id == def.VerifierID })
			if index < 0 {
				t.Fatal(def.VerifierID)
			}
			root := t.TempDir()
			dir := filepath.Join(root, "migrations", "app", "default")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "2026_01_01_000001_"+tc.filename+".go")
			for _, change := range []struct {
				up, down, helper string
				want             bool
			}{
				{tc.up, tc.down, "", true},
				{strings.Replace(tc.up, `schema.Text("status").Default("open")`, "invoiceStatus()", 1), tc.down, `func invoiceStatus() schema.Column { return schema.Text("status").Default("open") }`, true},
				{`s.SQL("raw") // ` + tc.up, tc.down, "", false},
				{tc.up, `s.SQL("raw") // ` + tc.down, "", false},
				{tc.up + "\n" + `s.SQL("raw")`, tc.down, "", false},
				{tc.up + "\n" + `exec := s.SQL; exec("raw")`, tc.down, "", false},
				{tc.up + "\nhelper(s)", tc.down, `func helper(e *schema.Editor) { e.SQL("raw") }`, false},
			} {
				body := fmt.Sprintf("package migrations\nfunc (M) Up(s *schema.Editor){\n%s\n}\nfunc (M) Down(s *schema.Editor){\n%s\n}\n%s\n", change.up, change.down, change.helper)
				if err := os.WriteFile(path, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
				matched, passed := false, true
				for _, source := range contracts[index].sources {
					if !slices.Contains(source.paths, "migrations/app/default/*_"+tc.filename+".go") {
						continue
					}
					matched = true
					if verifySurfaceSource(root, source).Status != EndpointPassed {
						passed = false
					}
				}
				if !matched || passed != change.want {
					t.Errorf("matched=%v passed=%v for %s", matched, passed, body)
				}
			}
		})
	}
}

// TestValidationDependencyPromotion distinguishes an import from changes to the Project's dependency versions.
func TestValidationDependencyPromotion(t *testing.T) {
	root := t.TempDir()
	before := "module example.com/demo\n\nrequire (\n\tgoforj.dev v0.55.0\n\tgoforj.dev/web v0.13.0\n)\n\nrequire (\n\tgoforj.dev/validation v0.5.0 // indirect\n\tgolang.org/x/mod v0.43.0 // indirect\n)\n"
	after := strings.Replace(strings.Replace(before, "\tgoforj.dev/validation v0.5.0 // indirect\n", "", 1), "\tgoforj.dev/web", "\tgoforj.dev/validation v0.5.0\n\tgoforj.dev/web", 1)
	change := ProjectChange{Path: "go.mod", Before: ProjectPathState{Kind: "file", Digest: digestBytes([]byte(before))}, After: ProjectPathState{Kind: "file"}}
	if validationDependencyPromotion(root, change) {
		t.Fatal("accepted missing file")
	}
	for _, tc := range []struct {
		body string
		want bool
	}{
		{after, true}, {before, false}, {"malformed", false},
		{strings.Replace(after, "v0.5.0", "v0.6.0", 1), false},
		{after + "\nreplace goforj.dev => ../other\n", false},
	} {
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		if got := validationDependencyPromotion(root, change); got != tc.want {
			t.Errorf("promotion=%v for %s", got, tc.body)
		}
	}
	change.After.Kind = "symlink"
	if validationDependencyPromotion(root, change) {
		t.Fatal("accepted a symlink")
	}
}
