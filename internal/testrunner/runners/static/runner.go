// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package static

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/elastic/elastic-package/internal/builder"
	"github.com/elastic/elastic-package/internal/fields"
	"github.com/elastic/elastic-package/internal/packages"
	"github.com/elastic/elastic-package/internal/requiredinputs"
	"github.com/elastic/elastic-package/internal/testrunner"
)

const (
	// TestType defining asset loading tests
	TestType testrunner.TestType = "static"

	sampleEventJSON = "sample_event.json"
	sampleEventGlob = "sample_event*.json"
)

type runner struct {
	packageRoot        string
	failOnMissingTests bool
	dataStreams        []string
	globalTestConfig   testrunner.GlobalRunnerTestConfig
	withCoverage       bool
	coverageType       string
	schemaURLs         fields.SchemaURLs

	// build is shared with the testers, which build composable integration packages
	// on demand to resolve the input types of their data streams.
	build *packageBuild
}

type StaticTestRunnerOptions struct {
	PackageRoot        string
	FailOnMissingTests bool
	DataStreams        []string
	GlobalTestConfig   testrunner.GlobalRunnerTestConfig
	WithCoverage       bool
	CoverageType       string
	SchemaURLs         fields.SchemaURLs

	// RepositoryRoot and RequiredInputsResolver are used to build composable
	// integration packages, whose input types are only known after resolving
	// their required input packages.
	RepositoryRoot         *os.Root
	RequiredInputsResolver requiredinputs.Resolver
}

func NewStaticTestRunner(options StaticTestRunnerOptions) *runner {
	runner := runner{
		packageRoot:        options.PackageRoot,
		failOnMissingTests: options.FailOnMissingTests,
		dataStreams:        options.DataStreams,
		globalTestConfig:   options.GlobalTestConfig,
		withCoverage:       options.WithCoverage,
		coverageType:       options.CoverageType,
		schemaURLs:         options.SchemaURLs,
		build: &packageBuild{
			options: builder.BuildOptions{
				PackageRoot:            options.PackageRoot,
				RepositoryRoot:         options.RepositoryRoot,
				SchemaURLs:             options.SchemaURLs,
				RequiredInputsResolver: options.RequiredInputsResolver,
				SkipValidation:         true,
			},
		},
	}
	return &runner
}

// Ensures that runner implements testrunner.TestRunner interface
var _ testrunner.TestRunner = new(runner)

func (r *runner) SetupRunner(ctx context.Context) error {
	return nil
}

func (r *runner) TearDownRunner(ctx context.Context) error {
	return nil
}

func (r *runner) GetTests(ctx context.Context) ([]testrunner.Tester, error) {
	var tests []testrunner.TestFolder
	manifest, err := packages.ReadPackageManifestFromPackageRoot(r.packageRoot)
	if err != nil {
		return nil, fmt.Errorf("reading package manifest failed (path: %s): %w", r.packageRoot, err)
	}

	hasDataStreams, err := testrunner.PackageHasDataStreams(manifest)
	if err != nil {
		return nil, fmt.Errorf("cannot determine if package has data streams: %w", err)
	}

	if hasDataStreams {
		tests, err = testrunner.AssumeTestFolders(r.packageRoot, r.dataStreams, r.Type())
		if err != nil {
			return nil, fmt.Errorf("unable to assume test folder paths: %w", err)
		}

		if r.failOnMissingTests && len(tests) == 0 {
			if len(r.dataStreams) > 0 {
				return nil, fmt.Errorf("no %s tests found for %s data stream(s)", r.Type(), strings.Join(r.dataStreams, ","))
			}
			return nil, fmt.Errorf("no %s tests found", r.Type())
		}
	} else {
		tests = []testrunner.TestFolder{
			{
				Package: manifest.Name,
			},
		}
	}

	var testers []testrunner.Tester
	for _, t := range tests {
		testers = append(testers, newStaticTester(staticTesterOptions{
			PackageRoot:      r.packageRoot,
			TestFolder:       t,
			GlobalTestConfig: r.globalTestConfig,
			WithCoverage:     r.withCoverage,
			CoverageType:     r.coverageType,
			SchemaURLs:       r.schemaURLs,
			build:            r.build,
		}))
	}
	return testers, nil
}

func (r *runner) Type() testrunner.TestType {
	return TestType
}
