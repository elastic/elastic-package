// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package static

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/elastic-package/internal/builder"
	"github.com/elastic/elastic-package/internal/files"
	"github.com/elastic/elastic-package/internal/packages"
	"github.com/elastic/elastic-package/internal/requiredinputs"
	"github.com/elastic/elastic-package/internal/testrunner"
)

func TestGetSampleEventPaths(t *testing.T) {
	repositoryRoot, err := files.FindRepositoryRoot()
	require.NoError(t, err)
	t.Cleanup(func() { _ = repositoryRoot.Close() })

	otelPackageRoot := filepath.Join(repositoryRoot.Name(), "test", "packages", "parallel", "sql_server_input_otel")

	cases := []struct {
		title         string
		packageRoot   string
		dataStream    string
		expectedNames []string
	}{
		{
			title:       "OTel input package with type-qualified sample events",
			packageRoot: otelPackageRoot,
			expectedNames: []string{
				"sample_event.json",
				"sample_event_logs.json",
				"sample_event_metrics.json",
			},
		},
		{
			title:         "Package root with no sample event files",
			packageRoot:   t.TempDir(),
			expectedNames: nil,
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			r := tester{
				packageRoot: c.packageRoot,
				testFolder: testrunner.TestFolder{
					DataStream: c.dataStream,
				},
			}

			paths, err := r.getSampleEventPaths()
			require.NoError(t, err)

			var names []string
			for _, p := range paths {
				names = append(names, filepath.Base(p))
			}
			assert.Equal(t, c.expectedNames, names)
		})
	}
}

func TestIsDataStreamUsingOTelCollectorInput(t *testing.T) {
	repositoryRoot, err := files.FindRepositoryRoot()
	require.NoError(t, err)
	t.Cleanup(func() { _ = repositoryRoot.Close() })

	testPackages := filepath.Join(repositoryRoot.Name(), "test", "packages")
	// otelcolInputPackage is used as local source for the required input packages of
	// nginx_composable, so they can be resolved without downloading them.
	otelcolInputPackage := filepath.Join(testPackages, "parallel", "httpcheck")

	cases := []struct {
		title           string
		packageRoot     string
		dataStream      string
		sourceOverrides map[string]string // a resolver is only set when defined
		expected        bool
		expectedErr     string
	}{
		{
			title:       "otelcol input package",
			packageRoot: filepath.Join(testPackages, "parallel", "sql_server_input_otel"),
			expected:    true,
		},
		{
			title:       "integration package not using otelcol",
			packageRoot: filepath.Join(testPackages, "parallel", "apache"),
			dataStream:  "access",
			expected:    false,
		},
		{
			title:       "composable package requiring otelcol input packages",
			packageRoot: filepath.Join(testPackages, "parallel", "nginx_composable"),
			dataStream:  "access",
			sourceOverrides: map[string]string{
				"filelog_otel":     otelcolInputPackage,
				"nginx_otel_input": otelcolInputPackage,
			},
			expected: true,
		},
		{
			title:       "composable package requiring logfile input package",
			packageRoot: filepath.Join(testPackages, "composable", "02_ci_composable_integration"),
			dataStream:  "ci_composable_logs",
			sourceOverrides: map[string]string{
				"ci_input_pkg": filepath.Join(testPackages, "composable", "01_ci_input_pkg"),
			},
			expected: false,
		},
		{
			title:       "composable package without required inputs resolver",
			packageRoot: filepath.Join(testPackages, "parallel", "nginx_composable"),
			dataStream:  "access",
			expectedErr: "required inputs resolver is needed",
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			build := &packageBuild{
				options: builder.BuildOptions{
					PackageRoot:    c.packageRoot,
					BuildDir:       t.TempDir(), // avoid writing to the build directory of the repository
					RepositoryRoot: repositoryRoot,
					SkipValidation: true,
				},
			}
			if c.sourceOverrides != nil {
				build.options.RequiredInputsResolver = requiredinputs.NewRequiredInputsResolver(
					nil,
					requiredinputs.WithSourceOverrides(c.sourceOverrides),
				)
			}

			r := newStaticTester(staticTesterOptions{
				PackageRoot: c.packageRoot,
				TestFolder: testrunner.TestFolder{
					DataStream: c.dataStream,
				},
				build: build,
			})

			manifest, err := packages.ReadPackageManifestFromPackageRoot(c.packageRoot)
			require.NoError(t, err)

			usesOTel, err := r.isDataStreamUsingOTelCollectorInput(manifest)
			if c.expectedErr != "" {
				require.ErrorContains(t, err, c.expectedErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.expected, usesOTel)
		})
	}
}
