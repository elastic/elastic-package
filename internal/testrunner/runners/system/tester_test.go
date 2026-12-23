// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package system

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/elastic-package/internal/common"
	"github.com/elastic/elastic-package/internal/configuration/locations"
	"github.com/elastic/elastic-package/internal/elasticsearch"
	estest "github.com/elastic/elastic-package/internal/elasticsearch/test"
	"github.com/elastic/elastic-package/internal/kibana"
	"github.com/elastic/elastic-package/internal/packages"
	"github.com/elastic/elastic-package/internal/profile"
	"github.com/elastic/elastic-package/internal/stack"
	"github.com/elastic/elastic-package/internal/testrunner"
)

func TestFindPolicyTemplateForInput(t *testing.T) {
	const policyTemplateName = "my_policy_template"
	const dataStreamName = "my_data_stream"
	const inputName = "logfile"

	var testCases = []struct {
		testName string
		err      string
		pkg      *packages.PackageManifest
		input    string
	}{
		{
			testName: "single policy_template",
			pkg: &packages.PackageManifest{
				PolicyTemplates: []packages.PolicyTemplate{
					{
						Name:        policyTemplateName,
						DataStreams: nil,
						Inputs: []packages.Input{
							{
								Type: inputName,
							},
						},
					},
				},
			},
			input: inputName,
		},
		{
			testName: "unspecified input name",
			pkg: &packages.PackageManifest{
				PolicyTemplates: []packages.PolicyTemplate{
					{
						Name:        policyTemplateName,
						DataStreams: nil,
						Inputs: []packages.Input{
							{
								Type: inputName,
							},
						},
					},
				},
			},
		},
		{
			testName: "input matching",
			pkg: &packages.PackageManifest{
				PolicyTemplates: []packages.PolicyTemplate{
					{
						Name:        policyTemplateName,
						DataStreams: nil,
						Inputs: []packages.Input{
							{
								Type: inputName,
							},
						},
					},
					{
						Name:        policyTemplateName + "1",
						DataStreams: nil,
						Inputs: []packages.Input{
							{
								Type: "not_" + inputName,
							},
						},
					},
				},
			},
			input: inputName,
		},
		{
			testName: "data stream not specified",
			err:      "no policy template was found",
			pkg: &packages.PackageManifest{
				PolicyTemplates: []packages.PolicyTemplate{
					{
						Name:        policyTemplateName,
						DataStreams: []string{"not_" + dataStreamName},
						Inputs: []packages.Input{
							{
								Type: inputName,
							},
						},
					},
				},
			},
			input: inputName,
		},
		{
			testName: "multiple matches",
			err:      "ambiguous result",
			pkg: &packages.PackageManifest{
				PolicyTemplates: []packages.PolicyTemplate{
					{
						Name:        policyTemplateName,
						DataStreams: []string{dataStreamName},
						Inputs: []packages.Input{
							{
								Type: inputName,
							},
						},
					},
					{
						Name:        policyTemplateName + "1",
						DataStreams: []string{dataStreamName},
						Inputs: []packages.Input{
							{
								Type: inputName,
							},
						},
					},
				},
			},
			input: inputName,
		},
	}

	ds := &packages.DataStreamManifest{
		Name: dataStreamName,
		Streams: []packages.Stream{
			{Input: inputName},
		},
	}

	t.Parallel()
	for _, tc := range testCases {
		tc := tc

		t.Run(tc.testName, func(t *testing.T) {
			name, err := packages.FindPolicyTemplateForInput(tc.pkg, ds, inputName)

			if tc.err != "" {
				require.Errorf(t, err, "expected err containing %q", tc.err)
				assert.Contains(t, err.Error(), tc.err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, policyTemplateName, name)
		})
	}
}

func TestCheckAgentLogs(t *testing.T) {
	var testCases = []struct {
		testName        string
		startingTime    string
		errorPatterns   []logsByContainer
		sampleLogs      map[string][]string
		expectedErrors  int
		expectedMessage []string
		expectedDetails []string
	}{
		{
			testName:     "all logs found",
			startingTime: "2023-05-15T12:00:00.000Z",
			errorPatterns: []logsByContainer{
				logsByContainer{
					containerName: "service",
					patterns: []logsRegexp{
						logsRegexp{
							includes: regexp.MustCompile(".*"),
						},
					},
				},
			},
			sampleLogs: map[string][]string{
				"service": []string{
					`service_1 | {"@timestamp": "2023-05-15T13:00:00.000Z", "message": "something"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:01.000Z", "message": "foo"}`,
				},
			},
			expectedErrors: 1,
			expectedMessage: []string{
				"test case failed: one or more errors found while examining service.log",
			},
			expectedDetails: []string{
				"[0] found error \"something\"\n[1] found error \"foo\"",
			},
		},
		{
			testName:     "remove old logs",
			startingTime: "2023-05-15T13:00:02.000Z",
			errorPatterns: []logsByContainer{
				logsByContainer{
					containerName: "service",
					patterns: []logsRegexp{
						logsRegexp{
							includes: regexp.MustCompile(".*"),
						},
					},
				},
			},
			sampleLogs: map[string][]string{
				"service": []string{
					`service_1 | {"@timestamp": "2023-05-15T13:00:00.000Z", "message": "something"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:05.000Z", "message": "foo"}`,
				},
			},
			expectedErrors:  1,
			expectedMessage: []string{"test case failed: one or more errors found while examining service.log"},
			expectedDetails: []string{"[0] found error \"foo\""},
		},
		{
			testName:     "all logs older",
			startingTime: "2023-05-15T14:00:00.000Z",
			errorPatterns: []logsByContainer{
				logsByContainer{
					containerName: "service",
					patterns: []logsRegexp{
						logsRegexp{
							includes: regexp.MustCompile(".*"),
						},
					},
				},
			},
			sampleLogs: map[string][]string{
				"service": []string{
					`service_1 | {"@timestamp": "2023-05-15T13:00:00.000Z", "message": "something"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:05.000Z", "message": "foo"}`,
				},
			},
			expectedErrors: 0,
		},
		{
			testName:     "filter logs by regex",
			startingTime: "2023-05-15T12:00:00.000Z",
			errorPatterns: []logsByContainer{
				logsByContainer{
					containerName: "service",
					patterns: []logsRegexp{
						logsRegexp{
							includes: regexp.MustCompile(".*thing$"),
						},
					},
				},
			},
			sampleLogs: map[string][]string{
				"service": []string{
					`service_1 | {"@timestamp": "2023-05-15T13:00:00.000Z", "message": "initial"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:02.000Z", "message": "something"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:05.000Z", "message": "foo"}`,
				},
			},
			expectedErrors:  1,
			expectedMessage: []string{"test case failed: one or more errors found while examining service.log"},
			expectedDetails: []string{"[0] found error \"something\""},
		},
		{
			testName:     "logs found for two services",
			startingTime: "2023-05-15T13:00:01.000Z",
			errorPatterns: []logsByContainer{
				logsByContainer{
					containerName: "service",
					patterns: []logsRegexp{
						logsRegexp{
							includes: regexp.MustCompile(".*thing$"),
						},
					},
				},
				logsByContainer{
					containerName: "external",
					patterns: []logsRegexp{
						logsRegexp{
							includes: regexp.MustCompile(" foo$"),
						},
					},
				},
			},
			sampleLogs: map[string][]string{
				"service": []string{
					`service_1 | {"@timestamp": "2023-05-15T13:00:00.000Z", "message": "service: initial"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:02.000Z", "message": "service: something"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:05.000Z", "message": "service: foo"}`,
				},
				"external": []string{
					`external_1 | {"@timestamp": "2023-05-15T13:00:00.000Z", "message": "external: initial"}`,
					`external_1 | {"@timestamp": "2023-05-15T13:00:05.000Z", "message": "external: foo"}`,
					`external_1 | {"@timestamp": "2023-05-15T13:00:08.000Z", "message": "external: any other foo"}`,
				},
			},
			expectedErrors: 2,
			expectedMessage: []string{
				"test case failed: one or more errors found while examining service.log",
				"test case failed: one or more errors found while examining external.log",
			},
			expectedDetails: []string{
				"[0] found error \"service: something\"",
				"[0] found error \"external: foo\"\n[1] found error \"external: any other foo\"",
			},
		},
		{
			testName:     "usage of includes and excludes",
			startingTime: "2023-05-15T12:00:00.000Z",
			errorPatterns: []logsByContainer{
				logsByContainer{
					containerName: "service",
					patterns: []logsRegexp{
						logsRegexp{
							includes: regexp.MustCompile("^(something|foo)"),
							excludes: []*regexp.Regexp{
								regexp.MustCompile("foo$"),
								regexp.MustCompile("42"),
							},
						},
					},
				},
			},
			sampleLogs: map[string][]string{
				"service": []string{
					`service_1 | {"@timestamp": "2023-05-15T13:00:00.000Z", "message": "something"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:05.000Z", "message": "something foo"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:10.000Z", "message": "foo bar"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:15.000Z", "message": "foo bar 42"}`,
					`service_1 | {"@timestamp": "2023-05-15T13:00:20.000Z", "message": "other message"}`,
				},
			},
			expectedErrors:  1,
			expectedMessage: []string{"test case failed: one or more errors found while examining service.log"},
			expectedDetails: []string{"[0] found error \"something\"\n[1] found error \"foo bar\""},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.testName, func(t *testing.T) {
			logsDirTemp := t.TempDir()

			startTime, err := time.Parse(time.RFC3339, tc.startingTime)
			require.NoError(t, err)

			err = os.MkdirAll(filepath.Join(logsDirTemp, "logs"), 0755)
			require.NoError(t, err)

			var dump []stack.DumpResult
			for service, logs := range tc.sampleLogs {
				logsFile := filepath.Join(logsDirTemp, "logs", fmt.Sprintf("%s.log", service))
				file, err := os.Create(logsFile)
				require.NoError(t, err)

				_, err = file.WriteString(strings.Join(logs, "\n"))
				require.NoError(t, err)
				file.Close()

				dump = append(dump, stack.DumpResult{
					ServiceName: service,
					LogsFile:    logsFile,
				})
			}

			tester := tester{
				testFolder: testrunner.TestFolder{
					Package:    "package",
					DataStream: "datastream",
				},
			}
			results, err := tester.checkAgentLogs(dump, startTime, tc.errorPatterns)
			require.NoError(t, err)
			require.Len(t, results, tc.expectedErrors)

			if tc.expectedErrors == 0 {
				assert.Nil(t, results)
				return
			}

			for i := 0; i < tc.expectedErrors; i++ {
				assert.Equal(t, tc.expectedMessage[i], results[i].FailureMsg)
				assert.Equal(t, tc.expectedDetails[i], results[i].FailureDetails)
			}
		})
	}
}

func TestIsSyntheticSourceModeEnabled(t *testing.T) {
	cases := []struct {
		title          string
		record         string
		dataStreamName string
		expected       bool
	}{
		{
			title:          "no synthetics",
			record:         "testdata/elasticsearch-8-mock-synthetic-mode-nginx",
			dataStreamName: "logs-nginx.access-12345",
			expected:       false,
		},
		{
			// This test case is generated with -U stack.logsdb_enabled=true
			title:          "logsdb mode but no synthetics otherwise",
			record:         "testdata/elasticsearch-8-mock-synthetic-mode-nginx-logsdb",
			dataStreamName: "logs-nginx.access-12345",
			expected:       true,
		},
		{
			title:          "time_series mode",
			record:         "testdata/elasticsearch-8-mock-synthetic-mode-couchdb",
			dataStreamName: "metrics-couchdb.server-12345",
			expected:       true,
		},
		{
			// This test case is generated with the logs_synthetic_mode test package from the Package Spec.
			title:          "synthetic mode explicitly enabled in package",
			record:         "testdata/elasticsearch-8-mock-synthetic-mode-dummy",
			dataStreamName: "logs-logs_synthetic_mode.synthetic-12345",
			expected:       true,
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			client := estest.NewClient(t, c.record, nil)
			enabled, err := isSyntheticSourceModeEnabled(t.Context(), client.API, c.dataStreamName)
			require.NoError(t, err)
			assert.Equal(t, c.expected, enabled)
		})
	}
}
func TestSearchDataStreams(t *testing.T) {
	const pattern = "*-foo.bar-default"

	t.Run("happy path returns two streams", func(t *testing.T) {
		client := estest.NewClient(t, "testdata/elasticsearch-8-mock-discover-datastreams-found", nil)
		r := &tester{esAPI: client.API}

		streams, err := r.searchDataStreams(t.Context(), []string{pattern})
		require.NoError(t, err)
		require.Len(t, streams, 2)

		assert.Equal(t, "logs-foo.bar-default", streams[0].name)
		assert.Equal(t, "logs-foo.bar", streams[0].indexTemplate)

		assert.Equal(t, "metrics-foo.bar-default", streams[1].name)
		assert.Equal(t, "metrics-foo.bar", streams[1].indexTemplate)
	})

	t.Run("404 returns empty slice with no error", func(t *testing.T) {
		client := estest.NewClient(t, "testdata/elasticsearch-8-mock-discover-datastreams-notfound", nil)
		r := &tester{esAPI: client.API}

		streams, err := r.searchDataStreams(t.Context(), []string{pattern})
		require.NoError(t, err)
		assert.Empty(t, streams)
	})
}

func TestDiscoverDataStreams(t *testing.T) {
	const pattern = "*-myreceiver.otel-default"

	t.Run("returns error when no streams appear within timeout", func(t *testing.T) {
		client := estest.NewClient(t, "testdata/elasticsearch-8-mock-wait-for-all-datastreams-timeout", nil)
		r := &tester{esAPI: client.API}
		cfg := &testConfig{
			WaitForDataTimeout:          100 * time.Millisecond,
			WaitForDynamicStreamsStable: 2 * time.Second,
		}

		_, err := r.discoverDataStreams(t.Context(), cfg, []string{pattern})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no data streams matching")
	})

	t.Run("phase 2 picks up late-arriving stream", func(t *testing.T) {
		client := estest.NewClient(t, "testdata/elasticsearch-8-mock-wait-for-all-datastreams", nil)
		r := &tester{esAPI: client.API}
		cfg := &testConfig{
			WaitForDynamicStreamsStable: 2 * time.Second,
		}

		streams, err := r.discoverDataStreams(t.Context(), cfg, []string{pattern})
		require.NoError(t, err)
		require.Len(t, streams, 2)

		names := make(map[string]string)
		for _, s := range streams {
			names[s.name] = s.indexTemplate
		}
		assert.Equal(t, "logs-myreceiver.otel", names["logs-myreceiver.otel-default"])
		assert.Equal(t, "metrics-myreceiver.otel", names["metrics-myreceiver.otel-default"])
	})
}

func TestBuildDataStreamName(t *testing.T) {
	cases := []struct {
		title          string
		dsType         string
		dsDataset      string
		namespace      string
		policyTemplate packages.PolicyTemplate
		expected       string
	}{
		{
			title:          "non-otelcol input: no suffix added",
			dsType:         "logs",
			dsDataset:      "nginx.access",
			namespace:      "default",
			policyTemplate: packages.PolicyTemplate{Input: "logfile"},
			expected:       "logs-nginx.access-default",
		},
		{
			title:          "otelcol input package: .otel suffix appended",
			dsType:         "logs",
			dsDataset:      "httpcheck",
			namespace:      "default",
			policyTemplate: packages.PolicyTemplate{Input: otelCollectorInputName},
			expected:       "logs-httpcheck.otel-default",
		},
		{
			title:          "otelcol input: policy dataset already ending in .otel yields ...otel.otel (agent still appends)",
			dsType:         "logs",
			dsDataset:      "custom.otel",
			namespace:      "default",
			policyTemplate: packages.PolicyTemplate{Input: otelCollectorInputName},
			expected:       "logs-custom.otel.otel-default",
		},
		{
			title:          "otelcol input on integration (composable) package type: .otel suffix added",
			dsType:         "metrics",
			dsDataset:      "myreceiver",
			namespace:      "default",
			policyTemplate: packages.PolicyTemplate{Input: otelCollectorInputName},
			expected:       "metrics-myreceiver.otel-default",
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			got := BuildDataStreamName(c.dsType, c.dsDataset, c.namespace, c.policyTemplate)
			assert.Equal(t, c.expected, got)
		})
	}
}

func TestExpectedDatasets(t *testing.T) {
	cases := []struct {
		title       string
		packageType string // tester.pkgManifest.Type; empty leaves pkgManifest nil (no otel append)
		scenario    *scenarioTest
		expected    []string
	}{
		{
			title: "non-otelcol package: dataset returned as-is",
			scenario: &scenarioTest{
				dataStreamDataset: "nginx.access",
				policyTemplate:    packages.PolicyTemplate{Input: "logfile"},
			},
			expected: []string{"nginx.access"},
		},
		{
			title:       "otelcol input package: .otel suffix appended like Elastic Agent",
			packageType: "input",
			scenario: &scenarioTest{
				dataStreamDataset: "httpcheck",
				policyTemplate:    packages.PolicyTemplate{Input: otelCollectorInputName},
			},
			expected: []string{"httpcheck.otel"},
		},
		{
			title:       "otelcol input package: policy value already ending in .otel still gets agent suffix",
			packageType: "input",
			scenario: &scenarioTest{
				dataStreamDataset: "generic.otel",
				policyTemplate:    packages.PolicyTemplate{Input: otelCollectorInputName},
			},
			expected: []string{"generic.otel.otel"},
		},
		{
			title:       "otelcol dynamic_signal_types: uses stored dataset, not policyTemplate.Name",
			packageType: "input",
			scenario: &scenarioTest{
				dataStreamDataset: "sqlserverreceiver",
				policyTemplate: packages.PolicyTemplate{
					Name:               "sqlserverreceiver",
					Input:              otelCollectorInputName,
					DynamicSignalTypes: true,
				},
			},
			expected: []string{"sqlserverreceiver.otel"},
		},
		{
			title:       "otelcol dynamic_signal_types: policy value ending in .otel gets agent suffix",
			packageType: "input",
			scenario: &scenarioTest{
				dataStreamDataset: "generic.otel",
				policyTemplate: packages.PolicyTemplate{
					Name:               "sqlserverreceiver",
					Input:              otelCollectorInputName,
					DynamicSignalTypes: true,
				},
			},
			expected: []string{"generic.otel.otel"},
		},
		{
			title:       "otelcol integration (composable) package: .otel suffix appended like Elastic Agent",
			packageType: "integration",
			scenario: &scenarioTest{
				dataStreamDataset: "nginx_composable.access",
				policyTemplate:    packages.PolicyTemplate{Input: otelCollectorInputName},
			},
			expected: []string{"nginx_composable.access.otel"},
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			r := &tester{}
			if c.packageType != "" {
				r.pkgManifest = &packages.PackageManifest{Type: c.packageType}
			}
			got, err := r.expectedDatasets(c.scenario)
			require.NoError(t, err)
			assert.Equal(t, c.expected, got)
		})
	}
}

func TestFilterOtelAPMRollupDataStreams(t *testing.T) {
	cases := []struct {
		name     string
		input    []discoveredDataStream
		expected []string
	}{
		{
			name:     "empty input returns empty output",
			input:    []discoveredDataStream{},
			expected: []string{},
		},
		{
			name: "APM rollup streams with 1m interval are filtered",
			input: []discoveredDataStream{
				{name: "traces-myreceiver.otel-default"},
				{name: "metrics-service_destination.1m.otel-default"},
			},
			expected: []string{"traces-myreceiver.otel-default"},
		},
		{
			name: "APM rollup streams with 10m interval are filtered",
			input: []discoveredDataStream{
				{name: "traces-myreceiver.otel-default"},
				{name: "metrics-service_destination.10m.otel-default"},
			},
			expected: []string{"traces-myreceiver.otel-default"},
		},
		{
			name: "APM rollup streams with 60m interval are filtered",
			input: []discoveredDataStream{
				{name: "traces-myreceiver.otel-default"},
				{name: "metrics-service_summary.60m.otel-default"},
			},
			expected: []string{"traces-myreceiver.otel-default"},
		},
		{
			name: "all known APM rollup stream types are filtered",
			input: []discoveredDataStream{
				{name: "traces-zipkinreceiver.otel-default"},
				{name: "metrics-service_destination.1m.otel-default"},
				{name: "metrics-service_destination.10m.otel-default"},
				{name: "metrics-service_summary.1m.otel-default"},
				{name: "metrics-service_summary.10m.otel-default"},
				{name: "metrics-service_transaction.1m.otel-default"},
				{name: "metrics-service_transaction.10m.otel-default"},
				{name: "metrics-transaction.1m.otel-default"},
				{name: "metrics-transaction.10m.otel-default"},
			},
			expected: []string{"traces-zipkinreceiver.otel-default"},
		},
		{
			name: "legitimate metrics stream without interval suffix is not filtered",
			input: []discoveredDataStream{
				{name: "traces-myreceiver.otel-default"},
				{name: "metrics-myreceiver.otel-default"},
			},
			expected: []string{"traces-myreceiver.otel-default", "metrics-myreceiver.otel-default"},
		},
		{
			name: "no streams match the filter, all are returned",
			input: []discoveredDataStream{
				{name: "traces-myreceiver.otel-default"},
				{name: "logs-myreceiver.otel-default"},
				{name: "metrics-myreceiver.otel-default"},
			},
			expected: []string{"traces-myreceiver.otel-default", "logs-myreceiver.otel-default", "metrics-myreceiver.otel-default"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := filterOtelAPMRollupDataStreams(c.input)
			names := make([]string, len(got))
			for i, s := range got {
				names[i] = s.name
			}
			assert.Equal(t, c.expected, names)
		})
	}
}

func TestBuildDataStreamScenarios(t *testing.T) {
	t.Run("standard single stream", func(t *testing.T) {
		r := &tester{pkgManifest: &packages.PackageManifest{Type: "integration"}}
		pt := packages.PolicyTemplate{Name: "bar"}
		cfg := &testConfig{}

		got, err := r.buildDataStreamScenarios(t.Context(), "logs", "foo.bar", "default", pt, cfg)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "logs-foo.bar-default", got[0].dataStream)
		assert.Equal(t, "logs-foo.bar", got[0].indexTemplateName)
	})

	t.Run("otelcol input expects the index template with the otel suffix", func(t *testing.T) {
		r := &tester{pkgManifest: &packages.PackageManifest{Type: "input"}}
		pt := packages.PolicyTemplate{Name: "bar", Input: "otelcol"}

		got, err := r.buildDataStreamScenarios(t.Context(), "logs", "foo.bar", "default", pt, &testConfig{})
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "logs-foo.bar.otel-default", got[0].dataStream)
		assert.Equal(t, "logs-foo.bar.otel", got[0].indexTemplateName)
		assert.Equal(t, "logs-foo.bar", got[0].fallbackIndexTemplateName)
	})

	t.Run("explicit signal_types produce one entry per type", func(t *testing.T) {
		client := estest.NewClient(t, "testdata/elasticsearch-8-mock-build-datastream-scenarios-explicit-signal-types", nil)
		r := &tester{pkgManifest: &packages.PackageManifest{Type: "input"}, esAPI: client.API}
		pt := packages.PolicyTemplate{Name: "myreceiver", Input: "otelcol", DynamicSignalTypes: true}
		cfg := &testConfig{
			SignalTypes:                 []string{"logs", "metrics"},
			WaitForDynamicStreamsStable: 2 * time.Second,
		}

		got, err := r.buildDataStreamScenarios(t.Context(), "logs", "myreceiver", "default", pt, cfg)
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, "logs-myreceiver.otel-default", got[0].dataStream)
		assert.Equal(t, "logs-myreceiver", got[0].indexTemplateName)
		assert.Equal(t, "metrics-myreceiver.otel-default", got[1].dataStream)
		assert.Equal(t, "metrics-myreceiver", got[1].indexTemplateName)
	})

	t.Run("otelcol traces package filters APM rollup streams, keeps legitimate streams", func(t *testing.T) {
		client := estest.NewClient(t, "testdata/elasticsearch-8-mock-build-datastream-scenarios-apm-rollup-filtered", nil)
		r := &tester{pkgManifest: &packages.PackageManifest{Type: "input"}, esAPI: client.API}
		pt := packages.PolicyTemplate{Name: "zipkinreceiver", Input: "otelcol", Type: "traces"}
		cfg := &testConfig{
			WaitForDynamicStreamsStable: 2 * time.Second,
		}

		got, err := r.buildDataStreamScenarios(t.Context(), "traces", "zipkinreceiver", "default", pt, cfg)
		require.NoError(t, err)

		// Only the two legitimate streams should remain; the four APM rollup streams must be filtered.
		require.Len(t, got, 2)
		names := make(map[string]bool)
		for _, s := range got {
			names[s.dataStream] = true
		}
		assert.True(t, names["traces-zipkinreceiver.otel-default"], "traces stream should be present")
		assert.True(t, names["metrics-zipkinreceiver.otel-default"], "legitimate metrics stream should be present")
	})
}

func TestPipelineErrorMessage(t *testing.T) {
	testCases := []struct {
		name     string
		doc      common.MapStr
		expected string
	}{
		{
			name:     "empty doc",
			doc:      common.MapStr{},
			expected: "",
		},
		{
			name: "doc without event.kind",
			doc: common.MapStr{
				"message": "something",
			},
			expected: "",
		},
		{
			name: "event.kind is not pipeline_error",
			doc: common.MapStr{
				"event": common.MapStr{
					"kind": "event",
				},
			},
			expected: "",
		},
		{
			name: "event.kind is non-string",
			doc: common.MapStr{
				"event": common.MapStr{
					"kind": 42,
				},
			},
			expected: "",
		},
		{
			name: "pipeline_error without error.message",
			doc: common.MapStr{
				"event": common.MapStr{
					"kind": "pipeline_error",
				},
			},
			expected: "found pipeline_error in document: no error message",
		},
		{
			name: "pipeline_error with empty error.message",
			doc: common.MapStr{
				"event": common.MapStr{
					"kind": "pipeline_error",
				},
				"error": common.MapStr{
					"message": "",
				},
			},
			expected: "found pipeline_error in document with error message: \"\"",
		},
		{
			name: "pipeline_error with non-string error.message",
			doc: common.MapStr{
				"event": common.MapStr{
					"kind": "pipeline_error",
				},
				"error": common.MapStr{
					"message": 123,
				},
			},
			expected: "found pipeline_error in document: no error message",
		},
		{
			name: "pipeline_error with error.message",
			doc: common.MapStr{
				"event": common.MapStr{
					"kind": "pipeline_error",
				},
				"error": common.MapStr{
					"message": "ingest pipeline failed",
				},
			},
			expected: "found pipeline_error in document with error message: \"ingest pipeline failed\"",
		},
		{
			name: "pipeline_error with error.message as array",
			doc: common.MapStr{
				"event": common.MapStr{
					"kind": "pipeline_error",
				},
				"error": common.MapStr{
					"message": []any{"ingest pipeline failed"},
				},
			},
			expected: "found pipeline_error in document with error message: \"ingest pipeline failed\"",
		},
		{
			name: "pipeline_error using synthetic source mode",
			doc: common.MapStr{
				"event": common.MapStr{
					"kind": []any{"pipeline_error"},
				},
				"error": common.MapStr{
					"message": []any{"ingest pipeline failed"},
				},
			},
			expected: "found pipeline_error in document with error message: \"ingest pipeline failed\"",
		},
		{
			name: "unexpected type for event field",
			doc: common.MapStr{
				"event": []any{"foo"},
				"error": common.MapStr{
					"message": "ingest pipeline failed",
				},
			},
			expected: "",
		},
		{
			name: "unexpected type for error field",
			doc: common.MapStr{
				"event": common.MapStr{
					"kind": "pipeline_error",
				},
				"error": []any{
					"404 error code",
				},
			},
			expected: "found pipeline_error in document: no error message",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := pipelineErrorMessage(tc.doc)
			assert.Equal(t, tc.expected, got)
		})
	}
}

// TestBuildIntegrationPackagePolicyFromBuilt_InputKeys verifies that policy inputs
// use non-empty Fleet keys (policyTemplate-effectiveInputName). Composable source manifests
// leave type empty until RequiredInputsResolver runs on the built tree; building
// from built manifests must yield keys like "nginx-logfile", never "nginx-".
func TestBuildIntegrationPackagePolicyFromBuilt_InputKeys(t *testing.T) {
	builtRoot := t.TempDir()
	pkgManifest := `format_version: 3.0.0
name: composable_fixture
title: Composable fixture
version: 1.0.0
type: integration
description: Fixture for built-manifest policy keys.
categories: []
conditions:
  kibana:
    version: "^8.0.0"
policy_templates:
  - name: nginx
    title: Nginx
    data_streams:
      - access
    inputs:
      - type: logfile
        title: Access logs
`
	dsManifest := `title: Access logs
type: logs
streams:
  - input: logfile
    title: Nginx access
`
	require.NoError(t, os.WriteFile(filepath.Join(builtRoot, "manifest.yml"), []byte(pkgManifest), 0644))
	require.NoError(t, os.MkdirAll(filepath.Join(builtRoot, "data_stream", "access"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(builtRoot, "data_stream", "access", "manifest.yml"), []byte(dsManifest), 0644))

	kp := &kibana.Policy{ID: "policy-id", Namespace: "default"}

	builtPkg, err := packages.ReadPackageManifestFromPackageRoot(builtRoot)
	if err != nil {
		t.Fatalf("failed to read built package manifest: %v", err)
	}
	builtDS, err := packages.ReadDataStreamManifestFromPackageRoot(builtRoot, "access")
	if err != nil {
		t.Fatalf("failed to read built data stream manifest: %v", err)
	}
	allDatastreams, err := packages.ReadAllDataStreamManifests(builtRoot)
	if err != nil {
		t.Fatalf("failed to read all built data stream manifests: %v", err)
	}
	pp, _, _, err := kibana.BuildPackagePolicy(kp, "nginx", "access", "cfgName", nil, nil, "suffix", *builtPkg, builtDS, allDatastreams)
	require.NoError(t, err)

	_, bad := pp.Inputs["nginx-"]
	assert.False(t, bad, "Fleet rejects bare policyTemplate- key when input ref is empty; got keys: %v", keysOf(pp.Inputs))
	_, hasLogfile := pp.Inputs["nginx-logfile"]
	assert.True(t, hasLogfile, "expected input key nginx-logfile, got keys: %v", keysOf(pp.Inputs))
}

func keysOf(m map[string]kibana.PackagePolicyInput) []string {
	return slices.Sorted(maps.Keys(m))
}
func TestDataStreamTypeFromPolicy(t *testing.T) {
	cases := []struct {
		title    string
		policy   kibana.PackagePolicy
		fallback string
		expected string
	}{
		{
			title:    "no enabled input: returns fallback",
			policy:   kibana.PackagePolicy{},
			fallback: "logs",
			expected: "logs",
		},
		{
			title: "enabled stream without data_stream.type var: returns fallback",
			policy: kibana.PackagePolicy{
				Inputs: map[string]kibana.PackagePolicyInput{
					"logs-logfile": {
						Enabled: true,
						Streams: map[string]kibana.PackagePolicyStream{
							"log.logs": {
								Enabled: true,
								Vars:    map[string]any{"data_stream.dataset": "log.custom"},
							},
						},
					},
				},
			},
			fallback: "logs",
			expected: "logs",
		},
		{
			title: "enabled stream with data_stream.type var overrides fallback",
			policy: kibana.PackagePolicy{
				Inputs: map[string]kibana.PackagePolicyInput{
					"logs-logfile": {
						Enabled: true,
						Streams: map[string]kibana.PackagePolicyStream{
							"log.logs": {
								Enabled: true,
								Vars: map[string]any{
									"data_stream.dataset": "log.custom",
									"data_stream.type":    "metrics",
								},
							},
						},
					},
				},
			},
			fallback: "logs",
			expected: "metrics",
		},
		{
			title: "disabled input is skipped: returns fallback",
			policy: kibana.PackagePolicy{
				Inputs: map[string]kibana.PackagePolicyInput{
					"logs-logfile": {
						Enabled: false,
						Streams: map[string]kibana.PackagePolicyStream{
							"log.logs": {
								Enabled: true,
								Vars:    map[string]any{"data_stream.type": "metrics"},
							},
						},
					},
				},
			},
			fallback: "logs",
			expected: "logs",
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			got := kibana.DataStreamTypeFromPolicy(c.policy, c.fallback)
			assert.Equal(t, c.expected, got)
		})
	}
}

func TestCreateServiceInfo_DefaultName(t *testing.T) {
	locationManager, err := locations.NewLocationManager()
	require.NoError(t, err)

	r := tester{
		// Folder name (apache_basic_license) differs from the manifest name (apache).
		packageRoot: filepath.Join("..", "..", "..", "..", "test", "packages", "parallel", "apache_basic_license"),
		testFolder: testrunner.TestFolder{
			Package:    "apache",
			DataStream: "access",
		},
		locationManager: locationManager,
		runTestsOnly:    true, // Avoid creating the output directory.
	}

	svcInfo, err := r.createServiceInfo()
	require.NoError(t, err)

	// The default service name is the name of the package in its manifest, it is expected to be
	// the name of the service in the docker-compose file of the package.
	assert.Equal(t, "apache", svcInfo.Name)
}

func TestCreateAgentInfo_ServiceLogsDir(t *testing.T) {
	r := tester{
		profile: &profile.Profile{ProfilePath: t.TempDir()},
		// Folder name (apache_basic_license) differs from the manifest name (apache).
		packageRoot: filepath.Join("..", "..", "..", "..", "test", "packages", "parallel", "apache_basic_license"),
		testFolder: testrunner.TestFolder{
			Package:    "apache",
			DataStream: "access",
		},
		pkgManifest: &packages.PackageManifest{},
	}

	info, err := r.createAgentInfo(&kibana.Policy{}, &testConfig{}, "12345")
	require.NoError(t, err)

	// The directory is named after the package in its manifest, as the rest of the agent resources.
	assert.Equal(t, "agent-apache-access-12345", filepath.Base(info.Logs.Folder.Local))
	assert.DirExists(t, info.Logs.Folder.Local)
}

func TestResolveIndexTemplateName(t *testing.T) {
	cases := []struct {
		title     string
		sds       scenarioDataStream
		installed []string
		expected  string
		requests  []string
	}{
		{
			title:     "no fallback",
			sds:       scenarioDataStream{indexTemplateName: "logs-foo.bar"},
			installed: []string{"logs-foo.bar"},
			expected:  "logs-foo.bar",
		},
		{
			title:     "expected template installed",
			sds:       scenarioDataStream{indexTemplateName: "logs-foo.bar.otel", fallbackIndexTemplateName: "logs-foo.bar"},
			installed: []string{"logs-foo.bar", "logs-foo.bar.otel"},
			expected:  "logs-foo.bar.otel",
			requests:  []string{"logs-foo.bar.otel"},
		},
		{
			title:     "only fallback template installed",
			sds:       scenarioDataStream{indexTemplateName: "logs-foo.bar.otel", fallbackIndexTemplateName: "logs-foo.bar"},
			installed: []string{"logs-foo.bar"},
			expected:  "logs-foo.bar",
			requests:  []string{"logs-foo.bar.otel", "logs-foo.bar"},
		},
		{
			title:     "no template installed",
			sds:       scenarioDataStream{indexTemplateName: "logs-foo.bar.otel", fallbackIndexTemplateName: "logs-foo.bar"},
			installed: nil,
			expected:  "logs-foo.bar.otel",
			requests:  []string{"logs-foo.bar.otel", "logs-foo.bar"},
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			var requests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("X-Elastic-Product", "Elasticsearch")
				if req.URL.Path == "/" {
					fmt.Fprint(w, `{"version":{"number":"9.0.0","build_flavor":"default"},"tagline":"You Know, for Search"}`)
					return
				}
				name := strings.TrimPrefix(req.URL.Path, "/_index_template/")
				requests = append(requests, name)
				if slices.Contains(c.installed, name) {
					w.WriteHeader(http.StatusOK)
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			t.Cleanup(server.Close)
			client, err := elasticsearch.NewClient(elasticsearch.OptionWithAddress(server.URL))
			require.NoError(t, err)
			r := &tester{esAPI: client.API}

			got, err := r.resolveIndexTemplateName(t.Context(), c.sds)
			require.NoError(t, err)
			assert.Equal(t, c.expected, got)
			assert.Equal(t, c.requests, requests)
		})
	}

	t.Run("unexpected response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("X-Elastic-Product", "Elasticsearch")
			if req.URL.Path == "/" {
				fmt.Fprint(w, `{"version":{"number":"9.0.0","build_flavor":"default"},"tagline":"You Know, for Search"}`)
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(server.Close)
		client, err := elasticsearch.NewClient(elasticsearch.OptionWithAddress(server.URL))
		require.NoError(t, err)
		r := &tester{esAPI: client.API}

		_, err = r.resolveIndexTemplateName(t.Context(), scenarioDataStream{indexTemplateName: "logs-foo.otel", fallbackIndexTemplateName: "logs-foo"})
		require.Error(t, err)
	})
}
