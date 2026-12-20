package rendercheck

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"

	"goforj.dev/console"
	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// Suite owns the render combinations selected by one coverage profile.
type Suite struct {
	profile string
	combos  []renderCombo
}

// NewSuite selects a stable render matrix while retaining the legacy full-flag precedence.
func NewSuite(profile string, full bool) (*Suite, error) {
	selectedProfile, err := selectedRenderProfile(profile, full)
	if err != nil {
		return nil, err
	}
	return &Suite{
		profile: selectedProfile,
		combos:  buildRenderCombos(selectedProfile),
	}, nil
}

// List prints the selected shard without performing filesystem or toolchain work.
func (suite *Suite) List(writer io.Writer) error {
	combos, shardLabel, err := shardRenderCombos(suite.combos)
	if err != nil {
		return err
	}
	if err := listRenderCombos(writer, suite.profile, combos, shardLabel); err != nil {
		return fmt.Errorf("list render combinations: %w", err)
	}
	return nil
}

// Run renders and compiles every combination in the selected shard before returning their aggregate result.
func (suite *Suite) Run(runTests bool) error {
	combos := suite.combos
	totalCombos := len(combos)
	combos, shardLabel, err := shardRenderCombos(combos)
	if err != nil {
		return err
	}
	console.Infof("Testing %d component combinations with %s profile%s", len(combos), suite.profile, shardLabel)
	if len(combos) == 0 {
		console.Warnf("No render combinations selected%s", shardLabel)
		return nil
	}

	modCache, buildCache := testkit.GoCachePaths()
	workspaceRoot := testRenderWorkspaceRoot()
	if err := os.MkdirAll(workspaceRoot, 0755); err != nil {
		return fmt.Errorf("create test render workspace: %w", err)
	}

	workerCount := testRenderWorkerCount()
	console.Infof("Render workers: %d", workerCount)
	forjExec, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve current executable: %w", err)
	}

	jobs := make(chan renderCombo)
	failureResults := make(chan *renderComboFailure, len(combos))
	var wg sync.WaitGroup
	wg.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		workerRoot := filepath.Join(workspaceRoot, fmt.Sprintf("worker-%02d", i))
		go func(root string) {
			defer wg.Done()
			worker := renderComboWorker{
				workspaceRoot:  root,
				moduleCache:    modCache,
				buildCache:     buildCache,
				forjExecutable: forjExec,
				runTests:       runTests,
				filesystem:     osRenderWorkspaceFS{},
			}
			for combo := range jobs {
				if failure := worker.run(combo); failure != nil {
					failureResults <- failure
				}
			}
		}(workerRoot)
	}

	for _, combo := range combos {
		jobs <- combo
	}
	close(jobs)
	wg.Wait()
	close(failureResults)

	failures := make([]*renderComboFailure, 0, len(failureResults))
	for failure := range failureResults {
		failures = append(failures, failure)
	}
	if len(failures) > 0 {
		aggregate := aggregateRenderComboFailures(failures, len(combos), shardLabel)
		for _, failure := range aggregate.failures {
			reportRenderComboFailure(failure)
		}
		return aggregate
	}

	console.Successf("Rendered %d combinations%s", len(combos), shardLabel)
	if totalCombos != len(combos) {
		console.Infof("Shard completed %d/%d combinations", len(combos), totalCombos)
	}
	return nil
}

// listRenderCombos keeps profile review output stable across local and CI invocations.
func listRenderCombos(writer io.Writer, profile string, combos []renderCombo, shardLabel string) error {
	if _, err := fmt.Fprintf(writer, "profile: %s\n", profile); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(writer, "combinations: %d%s\n\n", len(combos), shardLabel); err != nil {
		return err
	}

	w := tabwriter.NewWriter(writer, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "ID\tComponents"); err != nil {
		return err
	}
	for _, combo := range combos {
		if _, err := fmt.Fprintf(w, "%s\t%s\n", combo.id, strings.Join(combo.enabled, ", ")); err != nil {
			return err
		}
	}
	return w.Flush()
}

// shardRenderCombos validates shard settings and returns a deterministic cost-balanced partition.
func shardRenderCombos(combos []renderCombo) ([]renderCombo, string, error) {
	count := 1
	if v := strings.TrimSpace(os.Getenv("FORJ_TEST_RENDERS_SHARD_COUNT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return nil, "", fmt.Errorf("invalid FORJ_TEST_RENDERS_SHARD_COUNT=%q (must be integer >= 1)", v)
		}
		count = n
	}
	index := 0
	if v := strings.TrimSpace(os.Getenv("FORJ_TEST_RENDERS_SHARD_INDEX")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, "", fmt.Errorf("invalid FORJ_TEST_RENDERS_SHARD_INDEX=%q (must be integer >= 0)", v)
		}
		index = n
	}
	if index >= count {
		return nil, "", fmt.Errorf(
			"invalid shard config: FORJ_TEST_RENDERS_SHARD_INDEX=%d must be < FORJ_TEST_RENDERS_SHARD_COUNT=%d",
			index,
			count,
		)
	}
	if count == 1 {
		return combos, "", nil
	}

	filtered := partitionRenderCombos(combos, count)[index]
	label := fmt.Sprintf(" (shard %d/%d · total %d)", index+1, count, len(combos))
	return filtered, label, nil
}

// weightedRenderCombo retains stable ordering while allowing expensive sentinels to be spread across CI shards.
type weightedRenderCombo struct {
	combo  renderCombo
	order  int
	weight int
}

// weightedRenderShard tracks estimated work so each new combination goes to the currently lightest shard.
type weightedRenderShard struct {
	combos []renderCombo
	weight int
}

// partitionRenderCombos balances generated Apps, idempotence rerenders, and starter-kit tooling instead of only item counts.
func partitionRenderCombos(combos []renderCombo, count int) [][]renderCombo {
	weighted := make([]weightedRenderCombo, 0, len(combos))
	for order, combo := range combos {
		weighted = append(weighted, weightedRenderCombo{
			combo:  combo,
			order:  order,
			weight: estimatedRenderComboCost(combo),
		})
	}
	sort.SliceStable(weighted, func(left, right int) bool {
		if weighted[left].weight == weighted[right].weight {
			return weighted[left].order < weighted[right].order
		}
		return weighted[left].weight > weighted[right].weight
	})

	shards := make([]weightedRenderShard, count)
	for _, item := range weighted {
		selected := 0
		for candidate := 1; candidate < len(shards); candidate++ {
			if shards[candidate].weight < shards[selected].weight ||
				(shards[candidate].weight == shards[selected].weight && len(shards[candidate].combos) < len(shards[selected].combos)) {
				selected = candidate
			}
		}
		shards[selected].combos = append(shards[selected].combos, item.combo)
		shards[selected].weight += item.weight
	}

	partitioned := make([][]renderCombo, count)
	for index, shard := range shards {
		partitioned[index] = shard.combos
	}
	return partitioned
}

// estimatedRenderComboCost models the subprocess work that makes multi-App and migration sentinels slower than ordinary renders.
func estimatedRenderComboCost(combo renderCombo) int {
	cost := 10 + len(combo.enabled)
	cost += len(combo.apps) * 5
	if combo.validateIdempotence {
		cost += 10
	}
	if combo.starterKit == project.StarterKitTemplHTMX {
		cost += 4
	}
	// Auth combinations dominated the render, build and test times in
	// run 50472675473, including projects with auth only in a named App.
	auth := combo.components.Auth
	for _, app := range combo.apps {
		auth = auth || app.Components.Auth
	}
	if auth {
		cost += 80
	}
	if combo.components.DemoApp {
		cost += 100
	}
	return cost
}

// testRenderWorkspaceRoot keeps generated projects outside the source repository by default.
func testRenderWorkspaceRoot() string {
	if v := strings.TrimSpace(os.Getenv("FORJ_TEST_RENDERS_DIR")); v != "" {
		return v
	}
	return filepath.Join(os.TempDir(), "forj_test_renders")
}

// testRenderWorkerCount caps parallel toolchains to avoid exhausting CI hosts with many logical CPUs.
func testRenderWorkerCount() int {
	if v := strings.TrimSpace(os.Getenv("FORJ_TEST_RENDERS_WORKERS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	workerCount := runtime.NumCPU()
	if workerCount < 1 {
		workerCount = 1
	}
	if workerCount > 12 {
		workerCount = 12
	}
	return workerCount
}
