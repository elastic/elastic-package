// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package packages

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVarValue_MarshalJSON(t *testing.T) {
	t.Run("null", func(t *testing.T) {
		var vv VarValue
		data, err := json.Marshal(vv)
		require.NoError(t, err)
		assert.Equal(t, string(data), "null")
	})

	t.Run("scalar", func(t *testing.T) {
		vv := VarValue{
			scalar: "hello",
		}
		data, err := json.Marshal(vv)
		require.NoError(t, err)
		assert.Equal(t, string(data), `"hello"`)
	})

	t.Run("array", func(t *testing.T) {
		vv := VarValue{
			list: []interface{}{
				"hello",
				"world",
			},
		}

		data, err := json.Marshal(vv)
		require.NoError(t, err)
		assert.Equal(t, string(data), `["hello","world"]`)
	})
}

func TestVarValueYamlString(t *testing.T) {
	t.Run("nil value returns empty", func(t *testing.T) {
		var vv VarValue
		assert.Equal(t, "", VarValueYamlString(vv, "default"))
	})

	t.Run("simple scalar", func(t *testing.T) {
		vv := VarValue{scalar: "10s"}
		assert.Equal(t, "default: 10s", VarValueYamlString(vv, "default"))
	})

	t.Run("scalar with special characters is quoted", func(t *testing.T) {
		vv := VarValue{scalar: "hello: world"}
		assert.Equal(t, "default: 'hello: world'", VarValueYamlString(vv, "default"))
	})

	t.Run("integer scalar", func(t *testing.T) {
		vv := VarValue{scalar: 42}
		assert.Equal(t, "default: 42", VarValueYamlString(vv, "default"))
	})

	t.Run("boolean scalar", func(t *testing.T) {
		vv := VarValue{scalar: true}
		assert.Equal(t, "default: true", VarValueYamlString(vv, "default"))
	})

	t.Run("list with default indent adds padding for template embedding", func(t *testing.T) {
		vv := VarValue{list: []interface{}{"a", "b", "c"}}
		result := VarValueYamlString(vv, "default")
		lines := strings.Split(result, "\n")
		require.Len(t, lines, 4)
		assert.Equal(t, "default:", lines[0])
		pad := strings.Repeat(" ", 4)
		for _, line := range lines[1:] {
			assert.True(t, strings.HasPrefix(line, pad), "continuation line %q should start with 4-space pad", line)
		}
	})

	t.Run("list with custom indent 6", func(t *testing.T) {
		vv := VarValue{list: []interface{}{"x", "y"}}
		result := VarValueYamlString(vv, "default", 6)
		lines := strings.Split(result, "\n")
		require.Len(t, lines, 3)
		assert.Equal(t, "default:", lines[0])
		pad := strings.Repeat(" ", 6)
		for _, line := range lines[1:] {
			assert.True(t, strings.HasPrefix(line, pad), "continuation line %q should start with 6-space pad", line)
		}
	})

	t.Run("list continuation lines are padded for template embedding", func(t *testing.T) {
		vv := VarValue{list: []interface{}{"/var/log/*.log", "/tmp/*.log"}}
		result := VarValueYamlString(vv, "default", 6)
		lines := strings.Split(result, "\n")
		require.Len(t, lines, 3)
		assert.Equal(t, "default:", lines[0])
		pad := strings.Repeat(" ", 6)
		for _, line := range lines[1:] {
			assert.True(t, strings.HasPrefix(line, pad), "continuation line %q should start with 6-space pad", line)
		}
	})

	t.Run("single element list", func(t *testing.T) {
		vv := VarValue{list: []interface{}{"only"}}
		result := VarValueYamlString(vv, "default")
		lines := strings.Split(result, "\n")
		require.Len(t, lines, 2)
		assert.Equal(t, "default:", lines[0])
		assert.True(t, strings.HasPrefix(lines[1], "    "), "continuation line should start with 4-space pad")
		assert.Contains(t, lines[1], "- only")
	})

	t.Run("multiline list embeds correctly in template at indent 6", func(t *testing.T) {
		// Simulates how the dataStream-manifest.yml.tmpl uses yamlString:
		//   "      {[ yamlString .Default "default" 6 ]}"
		// The template provides 6 leading spaces for the first line only.
		// The function must pad continuation lines so the full embedded
		// result is valid YAML. The YAML encoder indents list items by 6
		// (its SetIndent value), and the function prepends another 6 spaces
		// so continuation lines align at column 12 (matching the template's
		// 6-space base + the encoder's 6-space relative indent).
		vv := VarValue{list: []interface{}{"/var/log/*.log", "/tmp/*.log"}}
		result := VarValueYamlString(vv, "default", 6)

		templateIndent := "      "
		var embedded strings.Builder
		for i, line := range strings.Split(result, "\n") {
			if i == 0 {
				embedded.WriteString(templateIndent)
			}
			embedded.WriteString(line)
			embedded.WriteByte('\n')
		}

		expected := "      default:\n            - /var/log/*.log\n            - /tmp/*.log\n"
		assert.Equal(t, expected, embedded.String())
	})
}

func TestDataStreamManifest_IndexTemplateName(t *testing.T) {
	cases := map[string]struct {
		dsm                       DataStreamManifest
		pkgName                   string
		usesOTel                  bool
		expectedIndexTemplateName string
	}{
		"no_dataset": {
			dsm: DataStreamManifest{
				Name: "foo",
				Type: dataStreamTypeLogs,
			},
			pkgName:                   "pkg",
			expectedIndexTemplateName: dataStreamTypeLogs + "-pkg.foo",
		},
		"no_dataset_hidden": {
			dsm: DataStreamManifest{
				Name:   "foo",
				Type:   dataStreamTypeLogs,
				Hidden: true,
			},
			pkgName:                   "pkg",
			expectedIndexTemplateName: "." + dataStreamTypeLogs + "-pkg.foo",
		},
		"with_dataset": {
			dsm: DataStreamManifest{
				Name:    "foo",
				Type:    dataStreamTypeLogs,
				Dataset: "custom",
			},
			pkgName:                   "pkg",
			expectedIndexTemplateName: dataStreamTypeLogs + "-custom",
		},
		"with_dataset_hidden": {
			dsm: DataStreamManifest{
				Name:    "foo",
				Type:    dataStreamTypeLogs,
				Dataset: "custom",
				Hidden:  true,
			},
			pkgName:                   "pkg",
			expectedIndexTemplateName: "." + dataStreamTypeLogs + "-custom",
		},
		"otel_no_dataset": {
			dsm: DataStreamManifest{
				Name: "foo",
				Type: dataStreamTypeMetrics,
			},
			pkgName:                   "pkg",
			usesOTel:                  true,
			expectedIndexTemplateName: dataStreamTypeMetrics + "-pkg.foo.otel",
		},
		"otel_with_dataset": {
			dsm: DataStreamManifest{
				Name:    "foo",
				Type:    dataStreamTypeLogs,
				Dataset: "custom",
			},
			pkgName:                   "pkg",
			usesOTel:                  true,
			expectedIndexTemplateName: dataStreamTypeLogs + "-custom.otel",
		},
		// Kibana doesn't add the dot prefix to the index templates of hidden OTel data streams.
		"otel_hidden": {
			dsm: DataStreamManifest{
				Name:    "foo",
				Type:    dataStreamTypeLogs,
				Dataset: "custom",
				Hidden:  true,
			},
			pkgName:                   "pkg",
			usesOTel:                  true,
			expectedIndexTemplateName: dataStreamTypeLogs + "-custom.otel",
		},
	}

	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			actualIndexTemplateName := test.dsm.IndexTemplateName(test.pkgName, test.usesOTel)
			require.Equal(t, test.expectedIndexTemplateName, actualIndexTemplateName)
		})
	}
}

func TestDataStreamManifest_UsesOTelCollectorInput(t *testing.T) {
	integration := func(inputs ...Input) *PackageManifest {
		return &PackageManifest{
			Type:            "integration",
			PolicyTemplates: []PolicyTemplate{{Name: "pt", Inputs: inputs}},
		}
	}

	cases := map[string]struct {
		pkg      *PackageManifest
		dsm      DataStreamManifest
		expected bool
	}{
		"input package with otelcol": {
			pkg:      &PackageManifest{Type: "input", PolicyTemplates: []PolicyTemplate{{Name: "pt", Input: "otelcol"}}},
			expected: true,
		},
		"input package with another input": {
			pkg: &PackageManifest{Type: "input", PolicyTemplates: []PolicyTemplate{{Name: "pt", Input: "logfile"}}},
		},
		"use_otel_suffix": {
			pkg:      integration(),
			dsm:      DataStreamManifest{UseOtelSuffix: true},
			expected: true,
		},
		"stream with otelcol input": {
			pkg:      integration(Input{Type: "otelcol"}),
			dsm:      DataStreamManifest{Streams: []Stream{{Input: "otelcol"}}},
			expected: true,
		},
		"stream with named otelcol input": {
			pkg:      integration(Input{Type: "otelcol", Name: "metrics_otel"}, Input{Type: "logfile"}),
			dsm:      DataStreamManifest{Streams: []Stream{{Input: "metrics_otel"}}},
			expected: true,
		},
		"stream with another input": {
			pkg: integration(Input{Type: "otelcol", Name: "metrics_otel"}, Input{Type: "logfile"}),
			dsm: DataStreamManifest{Streams: []Stream{{Input: "logfile"}}},
		},
		"stream with unknown input": {
			pkg: integration(Input{Type: "logfile"}),
			dsm: DataStreamManifest{Streams: []Stream{{Input: "other"}}},
		},
		"no streams": {
			pkg: integration(Input{Type: "logfile"}),
		},
	}

	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, test.expected, test.dsm.UsesOTelCollectorInput(test.pkg))
		})
	}
}

func TestDataStreamsUsingOTelCollectorInput(t *testing.T) {
	root := t.TempDir()
	writeFile := func(path, content string) {
		t.Helper()
		path = filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	writeFile("manifest.yml", `format_version: 3.6.0
name: pkg
title: Package
version: 0.0.1
type: integration
policy_templates:
  - name: pt
    title: Policy template
    description: Policy template
    inputs:
      - type: otelcol
        title: OTel
        description: OTel
      - type: logfile
        title: Logs
        description: Logs
`)
	writeFile("data_stream/ecs/manifest.yml", `title: ECS
type: logs
streams:
  - input: logfile
    title: Logs
    description: Logs
`)
	writeFile("data_stream/otel/manifest.yml", `title: OTel
type: metrics
streams:
  - input: otelcol
    title: Metrics
    description: Metrics
`)
	writeFile("data_stream/suffix/manifest.yml", `title: Suffix
type: logs
use_otel_suffix: true
`)

	got, err := DataStreamsUsingOTelCollectorInput(root)
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"otel": true, "suffix": true}, got)

	t.Run("missing package", func(t *testing.T) {
		_, err := DataStreamsUsingOTelCollectorInput(t.TempDir())
		require.Error(t, err)
	})
}

func TestReadTransformDefinitionFile(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		packageManifest                    string
		transformManifest                  string
		createIngestPipelineFile           bool
		createIngestPipelineFileDatastream bool
		ingestPipelineName                 string
		expectedError                      bool
		expectedErrorMessage               string
		expectedTransform                  string
	}{
		"valid transform manifest with package version": {
			packageManifest: `
name: test-package
version: 1.2.3
`,
			createIngestPipelineFile:           true,
			createIngestPipelineFileDatastream: false,
			ingestPipelineName:                 "my-pipeline",
			transformManifest: `
source:
  index: "logs-package.dataset"
dest:
  index: "logs-package_latest-index-1"
  pipeline: "{{ ingestPipelineName "my-pipeline" }}"
latest:
  unique_key:
    - event.dataset
`,
			expectedTransform: `
source:
  index: "logs-package.dataset"
dest:
  index: "logs-package_latest-index-1"
  pipeline: "1.2.3-my-pipeline"
latest:
  unique_key:
    - event.dataset
`,
			expectedError: false,
		},
		"invalid transform manifest without package version": {
			packageManifest: `
name: test-package
`,
			createIngestPipelineFile:           false,
			createIngestPipelineFileDatastream: false,
			ingestPipelineName:                 "my-pipeline",
			transformManifest: `
source:
  index: "logs-package.dataset"
dest:
  index: "logs-package_latest-index-1"
  pipeline: "{{ ingestPipelineName "my-pipeline" }}"
latest:
  unique_key:
    - event.dataset
`,
			expectedError:        true,
			expectedErrorMessage: "package version is not defined in the package manifest",
		},
		"ingest_pipeline not exists": {
			packageManifest: `
name: test-package
version: 1.2.3
`,
			createIngestPipelineFile:           false,
			createIngestPipelineFileDatastream: false,
			ingestPipelineName:                 "my-pipeline",
			transformManifest: `
source:
  index: "logs-package.dataset"
dest:
  index: "logs-package_latest-index-1"
  pipeline: "{{ ingestPipelineName "my-pipeline" }}"
latest:
  unique_key:
    - event.dataset
`,
			expectedError:        true,
			expectedErrorMessage: "destination ingest pipeline file my-pipeline.yml not found: incorrect version used in pipeline or unknown pipeline",
		},
		"ingest_pipeline name empty": {
			packageManifest: `
name: test-package
version: 1.2.3
`,
			createIngestPipelineFile:           false,
			createIngestPipelineFileDatastream: false,
			ingestPipelineName:                 "my-pipeline",
			transformManifest: `
source:
  index: "logs-package.dataset"
dest:
  index: "logs-package_latest-index-1"
  pipeline: "{{ ingestPipelineName "" }}"
latest:
  unique_key:
    - event.dataset
`,
			expectedError:        true,
			expectedErrorMessage: "error calling ingestPipelineName: ingest pipeline name is empty",
		},
		"ingest_pipeline exists on data stream": {
			packageManifest: `
name: test-package
version: 1.2.3
`,
			createIngestPipelineFile:           false,
			createIngestPipelineFileDatastream: true,
			ingestPipelineName:                 "my-pipeline",
			transformManifest: `
source:
  index: "logs-package.dataset"
dest:
  index: "logs-package_latest-index-1"
  pipeline: "logs-test_package.test-{{ ingestPipelineName "my-pipeline" }}"
latest:
  unique_key:
    - event.dataset
`,
			expectedError: false,
			expectedTransform: `
source:
  index: "logs-package.dataset"
dest:
  index: "logs-package_latest-index-1"
  pipeline: "logs-test_package.test-1.2.3-my-pipeline"
latest:
  unique_key:
    - event.dataset
`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Setup temporary directory for the package
			packageDir := t.TempDir()
			packageManifestPath := filepath.Join(packageDir, "manifest.yml")
			err := os.WriteFile(packageManifestPath, []byte(tc.packageManifest), 0644)
			require.NoError(t, err)

			// Optionally create an ingest pipeline file
			if tc.createIngestPipelineFile {
				ingestPipelineDir := filepath.Join(packageDir, "elasticsearch", "ingest_pipeline")
				err = os.MkdirAll(ingestPipelineDir, 0755)
				require.NoError(t, err)
				ingestPipelinePath := filepath.Join(ingestPipelineDir, tc.ingestPipelineName+".yml")
				err = os.WriteFile(ingestPipelinePath, []byte(`---\nprocessors: {}\n`), 0644)
				require.NoError(t, err)
			}

			if tc.createIngestPipelineFileDatastream {
				ingestPipelineDir := filepath.Join(packageDir, "data_stream", "test", "elasticsearch", "ingest_pipeline")
				err = os.MkdirAll(ingestPipelineDir, 0755)
				require.NoError(t, err)
				ingestPipelinePath := filepath.Join(ingestPipelineDir, tc.ingestPipelineName+".yml")
				err = os.WriteFile(ingestPipelinePath, []byte(`---\nprocessors: {}\n`), 0644)
				require.NoError(t, err)
			}

			// Setup temporary directory for the transform
			transformDir := filepath.Join(packageDir, "elasticsearch", "transform", "latest")
			err = os.MkdirAll(transformDir, 0755)
			require.NoError(t, err)
			transformManifestPath := filepath.Join(transformDir, "transform.yml")
			err = os.WriteFile(transformManifestPath, []byte(tc.transformManifest), 0644)
			require.NoError(t, err)

			// Call the function under test
			contents, _, err := ReadTransformDefinitionFile(transformManifestPath, packageDir)
			if tc.expectedError {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.expectedErrorMessage)
			} else {
				require.NoError(t, err)
				require.NotEmpty(t, contents)

				assert.Equal(t, tc.expectedTransform, string(contents))
			}
		})
	}
}

func TestReadPackageName(t *testing.T) {
	t.Run("folder name differs from manifest name", func(t *testing.T) {
		name, err := ReadPackageName("../../test/packages/parallel/apache_basic_license")
		require.NoError(t, err)
		assert.Equal(t, "apache", name)
	})

	t.Run("missing manifest", func(t *testing.T) {
		packageRoot := t.TempDir()
		name, err := ReadPackageName(packageRoot)
		require.Error(t, err)
		assert.ErrorContains(t, err, "reading package manifest failed")
		assert.ErrorContains(t, err, packageRoot)
		assert.Empty(t, name)
	})
}

func TestPackageManifest_IsComposableIntegration(t *testing.T) {
	cases := []struct {
		title       string
		packageRoot string
		expected    bool
	}{
		{
			title:       "integration requiring input packages",
			packageRoot: "../../test/packages/parallel/nginx_composable",
			expected:    true,
		},
		{
			title:       "integration without required input packages",
			packageRoot: "../../test/packages/parallel/apache",
			expected:    false,
		},
		{
			title:       "input package",
			packageRoot: "../../test/packages/composable/01_ci_input_pkg",
			expected:    false,
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			manifest, err := ReadPackageManifestFromPackageRoot(c.packageRoot)
			require.NoError(t, err)
			assert.Equal(t, c.expected, manifest.IsComposableIntegration())
		})
	}
}
