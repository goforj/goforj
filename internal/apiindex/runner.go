package apiindex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"goforj.dev/internal/projectlayout"
	"goforj.dev/project"
	"goforj.dev/web/webindex"
)

// noRouteCompositionReason explains why a convention-only app produced no contract.
const noRouteCompositionReason = "no route composition"

// noWebAPIReason explains why an explicitly configured CLI-only app does not participate.
const noWebAPIReason = "no web API"

// outcome describes how one transaction affected the active artifact set.
type outcome string

const (
	// outcomeChanged reports that a new artifact generation was published.
	outcomeChanged outcome = "changed"
	// outcomeUnchanged reports that candidate bytes already matched the active generation.
	outcomeUnchanged outcome = "unchanged"
	// outcomeCleaned reports that stale artifacts for a nonparticipating app were removed.
	outcomeCleaned outcome = "cleaned"
	// outcomeSkipped reports that no generation or cleanup work was necessary.
	outcomeSkipped outcome = "skipped"
	// outcomeRejected reports that a candidate could not cross the publication boundary.
	outcomeRejected outcome = "rejected"
)

// runOptions controls diagnostics policy without coupling command flags to web internals.
type runOptions struct {
	root      string
	strict    bool
	buildTags []string
	transient bool
}

// runReport describes the active App and analyzed contract for one lifecycle outcome.
type runReport struct {
	appName     string
	outcome     outcome
	reason      string
	operations  int
	schemas     int
	diagnostics int
}

// preparedRun keeps a staged candidate and its report on the same preparation boundary.
type preparedRun struct {
	candidate *preparedCandidate
	report    runReport
}

// Options controls diagnostics policy and source selection for one indexing transaction.
type Options struct {
	// Transient keeps build artifacts private and supplies embedded OpenAPI through a compiler overlay.
	Transient bool
	// Root anchors default source discovery and artifacts without changing process working directory.
	Root string
	// Strict rejects candidates that contain analyzer warnings or errors.
	Strict bool
	// BuildTags keeps indexing on the same conditional source surface as compilation.
	BuildTags []string
}

// Candidate is a validated artifact generation that remains isolated until its caller succeeds.
type Candidate interface {
	// Publish atomically promotes the candidate or returns an App-scoped rejection error.
	Publish() error
	// Discard removes staged artifacts without changing the active generation and reports leaks callers may need to retry.
	Discard() error
}

// Preparation keeps a staged candidate and its user-facing status together as one indexing outcome.
type Preparation struct {
	// CompilerOverlay points to the private go build input until the caller discards the candidate.
	CompilerOverlay string
	// Candidate remains unpublished until the caller's surrounding operation succeeds.
	Candidate Candidate
	// Status summarizes analysis even when no candidate is needed or preparation fails.
	Status string
}

// Preparer isolates API-index candidates so build orchestration can share its success boundary.
type Preparer interface {
	// Prepare analyzes the active App without changing its published artifacts.
	Prepare(options Options) (Preparation, error)
}

// AppResolver returns the active App when an indexing operation starts.
type AppResolver func() project.App

// Runner generates API contract artifacts for a project App.
type Runner struct {
	resolveApp AppResolver
	runCached  cachedIndexRunner
}

// cachedIndexRunner captures Web's cache-aware indexing boundary for focused GoForj path tests.
type cachedIndexRunner func(context.Context, webindex.IndexOptions, webindex.BuildCache) (webindex.BuildResult, error)

// NewRunner creates an API index runner whose App selection remains late-bound to CLI dispatch.
func NewRunner(resolveApp AppResolver) *Runner {
	return &Runner{
		resolveApp: resolveApp,
		runCached:  webindex.RunCachedBuild,
	}
}

// Prepare creates a validated candidate while leaving publication under the caller's control.
func (r *Runner) Prepare(options Options) (Preparation, error) {
	prepared, err := r.prepareDefault(runOptions{
		root:      options.Root,
		strict:    options.Strict,
		buildTags: append([]string(nil), options.BuildTags...),
		transient: options.Transient,
	})
	preparation := Preparation{Status: prepared.report.status()}
	if prepared.candidate != nil {
		preparation.Candidate = prepared.candidate
		preparation.CompilerOverlay = prepared.candidate.overlayPath
	}
	return preparation, err
}

// RunDefault generates and immediately publishes the active App's default artifacts.
func (r *Runner) RunDefault(options Options) (string, error) {
	report, err := r.runDefault(runOptions{
		root:      options.Root,
		strict:    options.Strict,
		buildTags: append([]string(nil), options.BuildTags...),
		transient: options.Transient,
	})
	return report.status(), err
}

// runDefault prepares and immediately publishes one active-app artifact transaction.
func (r *Runner) runDefault(options runOptions) (runReport, error) {
	prepared, err := r.prepareDefault(options)
	if err != nil {
		return prepared.report, err
	}
	if prepared.candidate == nil {
		return prepared.report, nil
	}
	publishErr := prepared.candidate.publish()
	discardErr := prepared.candidate.Discard()
	if publishErr != nil {
		prepared.report.outcome = outcomeRejected
		return prepared.report, errors.Join(publishErr, discardErr)
	}
	return prepared.report, discardErr
}

// prepareDefault builds a complete candidate without changing the active artifacts used by a running app.
func (r *Runner) prepareDefault(options runOptions) (prepared preparedRun, err error) {
	defer func() {
		if err != nil {
			prepared.report.outcome = outcomeRejected
		}
	}()
	root := options.root
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	absRoot, err := resolveProjectRoot(root)
	if err != nil {
		return preparedRun{}, err
	}
	target := r.resolveApp()
	paths := defaultPaths(target)
	expectedRouteComposition := paths.routeComposition
	paths = rootDefaultPaths(absRoot, paths)
	participation, err := resolveParticipation(absRoot, target)
	if err != nil {
		return preparedRun{report: runReport{appName: paths.appName}}, err
	}
	if participation.known && !participation.webAPI {
		if options.transient {
			return preparedRun{report: runReport{appName: paths.appName, outcome: outcomeSkipped, reason: noWebAPIReason}}, nil
		}
		active, err := readSnapshots(paths)
		if err != nil {
			return preparedRun{report: runReport{appName: paths.appName}}, err
		}
		outcome := outcomeSkipped
		if active.anyExists() {
			outcome = outcomeCleaned
		}
		report := runReport{appName: paths.appName, outcome: outcome, reason: noWebAPIReason}
		if !active.anyExists() {
			return preparedRun{report: report}, nil
		}
		return preparedRun{
			candidate: &preparedCandidate{
				paths:  paths,
				active: active,
				report: report,
				remove: true,
				locks:  webindexArtifactLockCoordinator{},
			},
			report: report,
		}, nil
	}
	routeComposition, err := existingRouteCompositionPath(target, paths.routeComposition)
	if err != nil {
		return preparedRun{report: runReport{appName: paths.appName}}, err
	}
	paths.routeComposition = routeComposition
	if paths.routeComposition == "" {
		if participation.known && participation.webAPI {
			return preparedRun{report: runReport{appName: paths.appName}}, fmt.Errorf("API index for app %q requires route composition %q", paths.appName, expectedRouteComposition)
		}
		report := runReport{appName: paths.appName, outcome: outcomeSkipped, reason: noRouteCompositionReason}
		return preparedRun{report: report}, nil
	}
	paths.root = absRoot
	return r.prepareDefaultPaths(target, paths, options)
}

// prepareDefaultPaths generates and validates all candidate artifacts in a directory on the active artifacts' filesystem.
func (r *Runner) prepareDefaultPaths(target project.App, paths paths, options runOptions) (prepared preparedRun, err error) {
	defer func() {
		if err != nil {
			prepared.report.outcome = outcomeRejected
		}
	}()
	appName := paths.appName
	paths, err = resolvePaths(paths)
	if err != nil {
		return preparedRun{report: runReport{appName: appName}}, err
	}
	prepared.report.appName = paths.appName
	var stagingDir string
	if options.transient {
		stagingDir, err = os.MkdirTemp("", "forj-api-index-build-")
	} else {
		stagingDir, err = createStagingDir(paths)
	}
	if err != nil {
		return preparedRun{report: runReport{appName: paths.appName}}, err
	}
	candidate := &preparedCandidate{
		transient:   options.transient,
		paths:       paths,
		stagedPaths: stagedPaths(paths, stagingDir),
		stagingDir:  stagingDir,
		locks:       webindexArtifactLockCoordinator{},
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, candidate.Discard())
		}
	}()

	// Serialize builds of this App while Go reads its file embed. Legacy Apps have no embed input.
	embed, err := projectlayout.InspectOpenAPIEmbed(paths.root, target)
	if err != nil {
		return prepared, err
	}
	if embed.Generated && !options.transient {
		candidate.buildLock, err = candidate.locks.acquire(paths)
		if err != nil {
			return prepared, err
		}
	}
	candidate.active, err = readSnapshots(paths)
	if err != nil {
		return prepared, err
	}
	if err := seedStagedArtifacts(paths, candidate.stagedPaths, candidate.active); err != nil {
		return prepared, err
	}
	if candidate.buildLock != nil {
		candidate.stagedPaths.embedCandidate = filepath.Join(stagingDir, "embed-candidate.json")
	}
	summary, err := r.runIndex(candidate.stagedPaths, options)
	prepared.report = runReport{appName: paths.appName, outcome: outcomeChanged, operations: summary.Operations, schemas: summary.Schemas, diagnostics: summary.Diagnostics}
	if err != nil {
		return prepared, err
	}
	candidate.candidates, err = readValidatedSnapshots(candidate.stagedPaths, summary)
	if err != nil {
		return prepared, err
	}
	if embed.Generated {
		if !summary.EmbedPrepared {
			candidate.stagedPaths.embedCandidate = ""
		}
		document := filepath.Join(paths.root, embed.Document)
		if options.transient {
			err = candidate.prepareOverlay(document)
		} else {
			err = candidate.prepareEmbed(document)
		}
		if err != nil {
			return prepared, err
		}
	}
	if !options.transient && candidate.active.equal(candidate.candidates) {
		prepared.report.outcome = outcomeUnchanged
		if candidate.buildLock == nil {
			unchanged, err := candidate.discardIfActiveUnchanged()
			if err != nil {
				return prepared, err
			}
			if unchanged {
				return prepared, nil
			}
			prepared.report.outcome = outcomeChanged
		}
	}
	candidate.report = prepared.report
	prepared.candidate = candidate
	return prepared, nil
}

// runIndex keeps Web's private analysis cache outside ephemeral candidate directories so every build can reuse it.
func (r *Runner) runIndex(paths paths, options runOptions) (webindex.BuildResult, error) {
	openAPIOptions, err := openAPIOptions(paths, options.buildTags)
	if err != nil {
		return webindex.BuildResult{}, err
	}
	indexOptions := webindex.IndexOptions{
		Root:                 paths.root,
		OutPath:              paths.out,
		DiagnosticsPath:      paths.diagnostics,
		OpenAPIPath:          paths.openAPI,
		OpenAPI:              openAPIOptions,
		DiscoverProviders:    true,
		RouteCompositionPath: paths.routeComposition,
		BuildTags:            options.buildTags,
		Strict:               options.strict,
	}
	path := apiIndexCachePath(paths)
	return r.runCached(context.Background(), indexOptions, webindex.BuildCache{AnalysisPath: path, EditsPath: path + ".edits", EmbedCandidate: paths.embedCandidate})
}

// status formats one compact summary suitable for standalone output and optional pipeline timings.
func (r runReport) status() string {
	appName := strings.TrimSpace(r.appName)
	if appName == "" {
		appName = project.DefaultAppName
	}
	parts := []string{"app " + appName}
	if r.outcome != "" {
		outcome := string(r.outcome)
		if reason := strings.TrimSpace(r.reason); reason != "" {
			outcome += " (" + reason + ")"
		}
		parts = append(parts, outcome)
	}
	parts = append(parts,
		countLabel(r.operations, "operation"),
		countLabel(r.schemas, "schema"),
		countLabel(r.diagnostics, "diagnostic"),
	)
	return strings.Join(parts, ", ")
}

// countLabel keeps summary grammar readable without introducing command-specific formatting branches.
func countLabel(count int, noun string) string {
	if count != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", count, noun)
}
