// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package static

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/elastic-package/internal/files"
	"github.com/elastic/elastic-package/internal/requiredinputs"
	"github.com/elastic/elastic-package/internal/testrunner"
)

func TestGetTests_PackageName(t *testing.T) {
	cases := []struct {
		title       string
		packageRoot string
		packageName string
	}{
		{
			// Folder name (apache_basic_license) differs from the manifest name (apache).
			title:       "integration package",
			packageRoot: "../../../../test/packages/parallel/apache_basic_license",
			packageName: "apache",
		},
		{
			// Folder name (01_ci_input_pkg) differs from the manifest name (ci_input_pkg).
			title:       "input package",
			packageRoot: "../../../../test/packages/composable/01_ci_input_pkg",
			packageName: "ci_input_pkg",
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			r := NewStaticTestRunner(StaticTestRunnerOptions{
				PackageRoot: c.packageRoot,
			})

			testers, err := r.GetTests(context.Background())
			require.NoError(t, err)
			require.NotEmpty(t, testers)

			for _, tt := range testers {
				st, ok := tt.(*tester)
				require.True(t, ok)
				assert.Equal(t, c.packageName, st.testFolder.Package)
			}
		})
	}
}

// TestRunSuite_ComposablePackage checks that the sample events of a composable package
// using otelcol input packages are validated as OTel documents, without depending on a
// previous build of the package.
func TestRunSuite_ComposablePackage(t *testing.T) {
	repositoryRoot, err := files.FindRepositoryRoot()
	require.NoError(t, err)
	t.Cleanup(func() { _ = repositoryRoot.Close() })

	testPackages := filepath.Join(repositoryRoot.Name(), "test", "packages")
	otelcolInputPackage := filepath.Join(testPackages, "parallel", "httpcheck")

	r := NewStaticTestRunner(StaticTestRunnerOptions{
		PackageRoot:    filepath.Join(testPackages, "parallel", "nginx_composable"),
		RepositoryRoot: repositoryRoot,
		RequiredInputsResolver: requiredinputs.NewRequiredInputsResolver(
			nil,
			requiredinputs.WithSourceOverrides(map[string]string{
				"filelog_otel":     otelcolInputPackage,
				"nginx_otel_input": otelcolInputPackage,
			}),
		),
	})
	// Avoid writing to the build directory of the repository.
	buildDir := t.TempDir()
	r.build.options.BuildDir = buildDir

	results, err := testrunner.RunSuite(context.Background(), r)
	require.NoError(t, err)
	require.Len(t, results, 2)
	for _, result := range results {
		assert.Empty(t, result.ErrorMsg, "data stream %s", result.DataStream)
		assert.Empty(t, result.FailureMsg, "data stream %s: %s", result.DataStream, result.FailureDetails)
	}

	// The package is built once, in the build directory, and kept there as in other test runners.
	assert.DirExists(t, filepath.Join(buildDir, "packages", "nginx_composable", "0.1.0"))
}
