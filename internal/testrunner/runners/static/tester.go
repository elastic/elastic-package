// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package static

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/elastic/elastic-package/internal/benchrunner/runners/stream"
	"github.com/elastic/elastic-package/internal/fields"
	"github.com/elastic/elastic-package/internal/files"
	"github.com/elastic/elastic-package/internal/logger"
	"github.com/elastic/elastic-package/internal/packages"
	"github.com/elastic/elastic-package/internal/signal"
	"github.com/elastic/elastic-package/internal/testrunner"
)

type tester struct {
	testFolder       testrunner.TestFolder
	packageRoot      string
	globalTestConfig testrunner.GlobalRunnerTestConfig
	withCoverage     bool
	coverageType     string
	schemaURLs       fields.SchemaURLs
	build            *packageBuild
}

type staticTesterOptions struct {
	TestFolder       testrunner.TestFolder
	PackageRoot      string
	GlobalTestConfig testrunner.GlobalRunnerTestConfig
	WithCoverage     bool
	CoverageType     string
	SchemaURLs       fields.SchemaURLs

	// build is shared by the testers of a runner to build the package at most once.
	build *packageBuild
}

func newStaticTester(options staticTesterOptions) *tester {
	runner := tester{
		testFolder:       options.TestFolder,
		packageRoot:      options.PackageRoot,
		globalTestConfig: options.GlobalTestConfig,
		withCoverage:     options.WithCoverage,
		coverageType:     options.CoverageType,
		schemaURLs:       options.SchemaURLs,
		build:            options.build,
	}
	return &runner
}

// Ensures that runner implements testrunner.Tester interface
var _ testrunner.Tester = new(tester)

func (r tester) Type() testrunner.TestType {
	return TestType
}

func (r tester) String() string {
	return "static files"
}

// Parallel indicates if this tester can run in parallel or not.
func (r tester) Parallel() bool {
	// Not supported yet parallel tests even if it is indicated in the global config r.globalTestConfig
	return false
}

func (r tester) Run(ctx context.Context) ([]testrunner.TestResult, error) {
	return r.run(ctx)
}

func (r tester) run(ctx context.Context) ([]testrunner.TestResult, error) {
	result := testrunner.NewResultComposer(testrunner.TestResult{
		TestType:   TestType,
		Package:    r.testFolder.Package,
		DataStream: r.testFolder.DataStream,
	})

	testConfig, err := newConfig(r.testFolder.Path)
	if err != nil {
		return result.WithError(fmt.Errorf("unable to load asset loading test config file: %w", err))
	}

	skipConfigs := []*testrunner.SkipConfig{r.globalTestConfig.Skip}
	if testConfig != nil {
		skipConfigs = append(skipConfigs, testConfig.Skip)
	}

	if skip := testrunner.AnySkipConfig(skipConfigs...); skip != nil {
		logger.Warnf("skipping %s test for %s/%s: %s (details: %s)",
			TestType, r.testFolder.Package, r.testFolder.DataStream,
			skip.Reason, skip.Link)
		return result.WithSkip(skip)
	}

	pkgManifest, err := packages.ReadPackageManifestFromPackageRoot(r.packageRoot)
	if err != nil {
		return result.WithError(fmt.Errorf("failed to read manifest: %w", err))
	}

	// join together results from verifyStreamConfig and verifySampleEvents
	return append(r.verifyStreamConfig(ctx, r.packageRoot), r.verifySampleEvents(pkgManifest)...), nil
}

func (r tester) verifyStreamConfig(ctx context.Context, packageRoot string) []testrunner.TestResult {
	resultComposer := testrunner.NewResultComposer(testrunner.TestResult{
		Name:       "Verify benchmark config",
		TestType:   TestType,
		Package:    r.testFolder.Package,
		DataStream: r.testFolder.DataStream,
	})

	withOpts := []stream.OptionFunc{
		stream.WithPackageRoot(packageRoot),
	}

	ctx, stop := signal.Enable(ctx, logger.Info)
	defer stop()

	hasBenchmark, err := stream.StaticValidation(ctx, stream.NewOptions(withOpts...), r.testFolder.DataStream)
	if err != nil {
		results, _ := resultComposer.WithError(err)
		return results
	}

	if !hasBenchmark {
		return []testrunner.TestResult{}
	}

	results, _ := resultComposer.WithSuccess()
	return results
}

func (r tester) verifySampleEvents(pkgManifest *packages.PackageManifest) []testrunner.TestResult {
	defaultResultComposer := testrunner.NewResultComposer(testrunner.TestResult{
		Name:       "Verify " + sampleEventJSON,
		TestType:   TestType,
		Package:    r.testFolder.Package,
		DataStream: r.testFolder.DataStream,
	})

	sampleEventPaths, err := r.getSampleEventPaths()
	if err != nil {
		results, _ := defaultResultComposer.WithError(err)
		return results
	}
	if len(sampleEventPaths) == 0 {
		// Nothing to do.
		return []testrunner.TestResult{}
	}

	usesOTel, err := r.isDataStreamUsingOTelCollectorInput(pkgManifest)
	if err != nil {
		results, _ := defaultResultComposer.WithErrorf("cannot determine if the otelcol input is used: %w", err)
		return results
	}

	expectedDatasets, err := r.getExpectedDatasets(pkgManifest, usesOTel)
	if err != nil {
		results, _ := defaultResultComposer.WithError(err)
		return results
	}
	repositoryRoot, err := files.FindRepositoryRootFrom(r.packageRoot)
	if err != nil {
		results, _ := defaultResultComposer.WithErrorf("cannot find repository root from %s: %w", r.packageRoot, err)
		return results
	}
	defer repositoryRoot.Close()

	var allResults []testrunner.TestResult
	for _, sampleEventPath := range sampleEventPaths {
		results := r.verifySampleEvent(sampleEventPath, pkgManifest, expectedDatasets, usesOTel, repositoryRoot)
		allResults = append(allResults, results...)
	}
	return allResults
}

func (r tester) verifySampleEvent(sampleEventPath string, pkgManifest *packages.PackageManifest, expectedDatasets []string, usesOTel bool, repositoryRoot *os.Root) []testrunner.TestResult {
	resultComposer := testrunner.NewResultComposer(testrunner.TestResult{
		Name:       "Verify " + filepath.Base(sampleEventPath),
		TestType:   TestType,
		Package:    r.testFolder.Package,
		DataStream: r.testFolder.DataStream,
	})

	if r.withCoverage {
		coverage, err := testrunner.GenerateBaseFileCoverageReport(resultComposer.CoveragePackageName(), sampleEventPath, r.coverageType, true)
		if err != nil {
			results, _ := resultComposer.WithErrorf("coverage report generation failed: %w", err)
			return results
		}
		resultComposer = resultComposer.WithCoverage(coverage)
	}

	fieldsDir := filepath.Join(filepath.Dir(sampleEventPath), "fields")
	fieldsValidator, err := fields.CreateValidator(repositoryRoot, r.packageRoot, fieldsDir,
		fields.WithSpecVersion(pkgManifest.SpecVersion),
		fields.WithDefaultNumericConversion(),
		fields.WithExpectedDatasets(expectedDatasets),
		fields.WithEnabledImportAllECSSChema(true),
		fields.WithOTelValidation(usesOTel),
		fields.WithSchemaURLs(r.schemaURLs),
	)
	if err != nil {
		results, _ := resultComposer.WithError(fmt.Errorf("creating fields validator for data stream failed: %w", err))
		return results
	}

	content, err := os.ReadFile(sampleEventPath)
	if err != nil {
		results, _ := resultComposer.WithError(fmt.Errorf("can't read file: %w", err))
		return results
	}

	multiErr := fieldsValidator.ValidateDocumentBody(content)
	if len(multiErr) > 0 {
		results, _ := resultComposer.WithError(testrunner.ErrTestCaseFailed{
			Reason:  "one or more errors found in document",
			Details: multiErr.Unique().Error(),
		})
		return results
	}

	results, _ := resultComposer.WithSuccess()
	return results
}

func (r tester) getSampleEventPaths() ([]string, error) {
	var dir string
	if r.testFolder.DataStream != "" {
		dir = filepath.Join(r.packageRoot, "data_stream", r.testFolder.DataStream)
	} else {
		dir = r.packageRoot
	}
	matches, err := filepath.Glob(filepath.Join(dir, sampleEventGlob))
	if err != nil {
		return nil, fmt.Errorf("globbing for sample event files failed: %w", err)
	}
	return matches, nil
}

func (r tester) getExpectedDatasets(pkgManifest *packages.PackageManifest, usesOTel bool) ([]string, error) {
	dsName := r.testFolder.DataStream
	if dsName == "" {
		// TODO: This should return the package name plus the policy name, but we don't know
		// what policy created this event, so we cannot reliably know it here. Skip the check
		// by now.
		return nil, nil
	}

	dataStreamManifest, err := packages.ReadDataStreamManifestFromPackageRoot(r.packageRoot, dsName)
	if err != nil {
		return nil, fmt.Errorf("failed to read data stream manifest: %w", err)
	}
	dataset := pkgManifest.Name + "." + dsName
	if ds := dataStreamManifest.Dataset; ds != "" {
		dataset = ds
	}
	if usesOTel {
		dataset = dataset + ".otel"
	}
	return []string{dataset}, nil
}

func (r tester) TearDown(ctx context.Context) error {
	return nil // it's a static test runner, no state is stored
}

// isDataStreamUsingOTelCollectorInput returns true if the data stream under test uses the
// otelcol input type or sets use_otel_suffix, which is only allowed on data streams without
// inputs. For input packages the singular PolicyTemplate.Input field is checked
// directly. For composable integration packages the package is built and its manifests
// are read, as the input types are materialised from the required input packages at
// build time. For other integration packages the source manifests are read.
func (r tester) isDataStreamUsingOTelCollectorInput(manifest *packages.PackageManifest) (bool, error) {
	// Input packages expose the input type directly in the singular Input field.
	if slices.ContainsFunc(manifest.PolicyTemplates, func(t packages.PolicyTemplate) bool {
		return t.Input == "otelcol"
	}) {
		return true, nil
	}

	if r.testFolder.DataStream == "" {
		return false, nil
	}

	// Data streams with use_otel_suffix have no inputs to resolve, so the source
	// manifest is enough.
	dsManifest, err := packages.ReadDataStreamManifestFromPackageRoot(r.packageRoot, r.testFolder.DataStream)
	if err != nil {
		return false, fmt.Errorf("failed to read data stream manifest: %w", err)
	}
	if dsManifest.UseOtelSuffix {
		return true, nil
	}
	// The build doesn't add or remove streams, so data streams without streams
	// don't need to be built.
	if len(dsManifest.Streams) == 0 {
		return false, nil
	}

	if manifest.IsComposableIntegration() {
		// For composable integration packages, "package:" references are only
		// materialised into concrete input types in the built package.
		builtPackageRoot, err := r.build.builtPackageRoot()
		if err != nil {
			return false, fmt.Errorf("failed to build composable package: %w", err)
		}
		manifest, err = packages.ReadPackageManifestFromPackageRoot(builtPackageRoot)
		if err != nil {
			return false, fmt.Errorf("failed to read built package manifest: %w", err)
		}
		dsManifest, err = packages.ReadDataStreamManifestFromPackageRoot(builtPackageRoot, r.testFolder.DataStream)
		if err != nil {
			return false, fmt.Errorf("failed to read built data stream manifest: %w", err)
		}
	}

	inputName := dsManifest.Streams[0].Input
	for _, pt := range manifest.PolicyTemplates {
		if input := pt.FindInput(inputName); input != nil {
			return input.Type == "otelcol", nil
		}
	}
	return false, nil
}
