// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package system

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	"github.com/elastic/elastic-package/internal/servicedeployer"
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
		{
			// This test case is generated with nginx installed and its logsdb_columnar index mode turned on in Fleet.
			title:          "logsdb_columnar mode",
			record:         "testdata/elasticsearch-9-mock-synthetic-mode-nginx-logsdb-columnar",
			dataStreamName: "logs-nginx.access-12345",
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

func TestCheckLogsDBColumnarIndexMode(t *testing.T) {
	cases := []struct {
		title          string
		record         string
		dataStreamName string
		expectedFailed bool
	}{
		{
			// This test case is generated with nginx installed and its logsdb_columnar index mode turned on in Fleet.
			title:          "logsdb_columnar data stream",
			record:         "testdata/elasticsearch-9-mock-index-mode-nginx-logsdb-columnar",
			dataStreamName: "logs-nginx.access-12345",
		},
		{
			// This test case is generated with nginx installed and its logsdb_columnar index mode turned off in Fleet.
			title:          "logsdb data stream",
			record:         "testdata/elasticsearch-9-mock-index-mode-nginx-logsdb",
			dataStreamName: "logs-nginx.access-12345",
			expectedFailed: true,
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			client := estest.NewClient(t, c.record, nil)
			err := checkLogsDBColumnarIndexMode(t.Context(), client.API, c.dataStreamName, true)
			if !c.expectedFailed {
				assert.NoError(t, err)
				return
			}
			var failed testrunner.ErrTestCaseFailed
			require.ErrorAs(t, err, &failed)
			assert.Contains(t, failed.Reason, c.dataStreamName)
			assert.Contains(t, failed.Details, `index mode "logsdb"`)
		})
	}

	t.Run("not a logs data stream", func(t *testing.T) {
		// Fleet only applies logsdb_columnar to logs data streams, so other data streams aren't requested.
		err := checkLogsDBColumnarIndexMode(t.Context(), nil, "metrics-nginx.stubstatus-12345", true)
		assert.NoError(t, err)
	})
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

func TestValidateLogsDBWriter(t *testing.T) {
	const stream = "logs-example-qa"
	for _, payload := range []string{
		`{}`,
		`null`,
		`{"data_streams":[]}`,
		`{"data_streams":[{"name":"logs-example-qa","indices":[]}]}`,
		`{"data_streams":[{"name":"other","indices":[{"index_name":"a","index_mode":"logsdb_columnar"}]}]}`,
		`{"data_streams":[{"name":"logs-example-qa","indices":[{"index_mode":"logsdb_columnar"}]}]}`,
		`{"data_streams":[{"name":"logs-example-qa","rollover_on_write":true,"indices":[{"index_name":"a","index_mode":"logsdb_columnar"}]}]}`,
	} {
		for _, enabled := range []bool{true, false} {
			require.Error(t, validateLogsDBWriter([]byte(payload), stream, enabled))
		}
	}
	for _, mode := range []string{"logsdb", "standard", "logsdb_columnar", "time_series", ""} {
		payload := []byte(fmt.Sprintf(`{"data_streams":[{"name":"logs-example-qa","indices":[{"index_name":"past","index_mode":"logsdb"},{"index_name":"current","index_mode":"%s"}]}]}`, mode))
		assert.Equal(t, mode == "logsdb_columnar", validateLogsDBWriter(payload, stream, true) == nil)
		assert.Equal(t, mode == "logsdb" || mode == "standard", validateLogsDBWriter(payload, stream, false) == nil)
	}
}

func TestParallelLogsDBColumnar(t *testing.T) {
	enabled, disabled := true, false
	base := tester{
		runIndependentElasticAgent: true,
		globalTestConfig:           testrunner.GlobalRunnerTestConfig{Parallel: true},
	}
	assert.True(t, base.Parallel())

	withTrue := base
	withTrue.logsdbColumnar = &enabled
	assert.False(t, withTrue.Parallel())

	withFalse := base
	withFalse.logsdbColumnar = &disabled
	assert.False(t, withFalse.Parallel())
}

const readyNginxPackage = `{"item":{
	"name":"nginx","elasticsearch":{"logsdb_columnar":"opt_in"},
	"data_streams":[{"type":"logs"},{"type":"logs","elasticsearch":{"index_mode":"time_series"}},{"type":"metrics"}],
	"installationInfo":{"logsdb_columnar_enabled":%t}
}}`

func TestSetLogsDBColumnarAndTeardownRestore(t *testing.T) {
	for _, tc := range []struct {
		name        string
		prior       bool
		requested   bool
		wantChanged bool
	}{
		{name: "off to on restores off", prior: false, requested: true, wantChanged: true},
		{name: "on to off restores on", prior: true, requested: false, wantChanged: true},
		{name: "matching choice still reconciles without flip-back", prior: true, requested: true, wantChanged: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var putPayloads []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch req.Method {
				case http.MethodGet:
					if req.URL.Path == "/api/status" {
						fmt.Fprint(w, `{"version":{"number":"9.7.0","build_snapshot":false}}`)
						return
					}
					fmt.Fprintf(w, readyNginxPackage, tc.prior)
				case http.MethodPut:
					b, _ := io.ReadAll(req.Body)
					putPayloads = append(putPayloads, string(b))
					fmt.Fprint(w, `{}`)
				}
			}))
			defer server.Close()

			kbClient, err := kibana.NewClient(kibana.Address(server.URL))
			require.NoError(t, err)

			r := tester{
				kibanaClient: kbClient,
				pkgManifest:  &packages.PackageManifest{Name: "nginx"},
			}
			orig, err := r.setLogsDBColumnar(t.Context(), tc.requested)
			require.NoError(t, err)
			require.Len(t, putPayloads, 1)
			assert.JSONEq(t, fmt.Sprintf(`{"logsdb_columnar":%t}`, tc.requested), putPayloads[0])

			if !tc.wantChanged {
				assert.Nil(t, orig)
				assert.Nil(t, r.resetLogsDBColumnarHandler)
				return
			}

			require.NotNil(t, orig)
			assert.Equal(t, tc.prior, *orig)
			require.NotNil(t, r.resetLogsDBColumnarHandler)
			require.NoError(t, r.resetLogsDBColumnarHandler(t.Context()))
			require.Len(t, putPayloads, 2)
			assert.JSONEq(t, fmt.Sprintf(`{"logsdb_columnar":%t}`, tc.prior), putPayloads[1])
		})
	}
}

func TestLogsDBColumnarRequiresSupportedKibanaBeforeSetup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		assert.Equal(t, "/api/status", req.URL.Path)
		fmt.Fprint(w, `{"version":{"number":"9.6.0","build_snapshot":false}}`)
	}))
	defer server.Close()
	client, err := kibana.NewClient(kibana.Address(server.URL))
	require.NoError(t, err)
	es, err := elasticsearch.NewClient(elasticsearch.OptionWithAddress(server.URL))
	require.NoError(t, err)
	root, err := filepath.Abs("testdata/nginx")
	require.NoError(t, err)
	r := NewSystemTestRunner(SystemTestRunnerOptions{
		Profile:     &profile.Profile{ProfilePath: t.TempDir()},
		PackageRoot: root, KibanaClient: client, API: es.API,
	})
	// RunSuite must stop during discovery, before SetupRunner uploads the package.
	_, err = r.GetTests(t.Context())
	require.ErrorContains(t, err, "requires Kibana 9.7.0 or later")

	r.globalTestConfig.Skip = &testrunner.SkipConfig{Reason: "pending Fleet support"}
	tests, err := r.GetTests(t.Context())
	require.NoError(t, err)
	require.Len(t, tests, 2)
}

func TestLogsDBColumnarWriterDeadlineIncludesRequest(t *testing.T) {
	previous := logsdbWriterSettleTimeout
	logsdbWriterSettleTimeout = 20 * time.Millisecond
	t.Cleanup(func() { logsdbWriterSettleTimeout = previous })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		select {
		case <-req.Context().Done():
		case <-time.After(time.Second):
			http.Error(w, "request was not canceled", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	es, err := elasticsearch.NewClient(elasticsearch.OptionWithAddress(server.URL))
	require.NoError(t, err)
	err = checkLogsDBColumnarIndexMode(t.Context(), es.API, "logs-nginx.access-ep", true)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestCheckLogsDBColumnarIndexModeWaitsForPendingRollover(t *testing.T) {
	oldInterval, oldTimeout := logsdbWriterPollInterval, logsdbWriterSettleTimeout
	logsdbWriterPollInterval = time.Millisecond
	t.Cleanup(func() { logsdbWriterPollInterval, logsdbWriterSettleTimeout = oldInterval, oldTimeout })

	for _, tc := range []struct {
		name        string
		pending     int // responses reporting rollover_on_write before the writer settles
		timeout     time.Duration
		expectedErr string
	}{
		{name: "settles after lazy rollover", pending: 2, timeout: 5 * time.Second},
		{name: "never settles", pending: 1 << 30, timeout: 50 * time.Millisecond, expectedErr: "no settled write index"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logsdbWriterSettleTimeout = tc.timeout
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("X-Elastic-Product", "Elasticsearch")
				w.Header().Set("Content-Type", "application/json")
				calls++
				if calls <= tc.pending {
					fmt.Fprint(w, `{"data_streams":[{"name":"logs-nginx.access-ep","rollover_on_write":true,"indices":[{"index_name":"old","index_mode":"logsdb"}]}]}`)
					return
				}
				fmt.Fprint(w, `{"data_streams":[{"name":"logs-nginx.access-ep","indices":[{"index_name":"old","index_mode":"logsdb"},{"index_name":"new","index_mode":"logsdb_columnar"}]}]}`)
			}))
			defer server.Close()
			es, err := elasticsearch.NewClient(elasticsearch.OptionWithAddress(server.URL))
			require.NoError(t, err)

			err = checkLogsDBColumnarIndexMode(t.Context(), es.API, "logs-nginx.access-ep", true)
			if tc.expectedErr != "" {
				require.ErrorContains(t, err, tc.expectedErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.pending+1, calls)
		})
	}
}

func TestStagedLogsDBColumnarRestore(t *testing.T) {
	// prepareScenario reads both the source config and the built manifests.
	source, err := filepath.Abs("testdata/nginx")
	require.NoError(t, err)
	pkg, err := packages.ReadPackageManifestFromPackageRoot(source)
	require.NoError(t, err)
	ds, err := packages.ReadDataStreamManifestFromPackageRoot(source, "access")
	require.NoError(t, err)
	t.Chdir(t.TempDir())
	require.NoError(t, os.CopyFS(filepath.Join("build", "packages", pkg.Name, pkg.Version), os.DirFS(source)))

	for _, prior := range []bool{false, true} {
		t.Run(fmt.Sprintf("prior=%t", prior), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var calls []string
			const agent = `{"id":"agent","policy_id":"policy","policy_revision":1}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("X-Elastic-Product", "Elasticsearch")
				w.Header().Set("Content-Type", "application/json")
				path := req.URL.Path
				switch {
				case path == "/api/status" || path == "/":
					fmt.Fprint(w, `{"version":{"number":"9.7.0","build_snapshot":true}}`)
				case strings.HasPrefix(path, "/api/fleet/epm/packages/nginx") && req.Method == http.MethodGet:
					fmt.Fprintf(w, readyNginxPackage, prior)
				case path == "/api/fleet/epm/packages/nginx" && req.Method == http.MethodPut:
					var body map[string]bool
					assert.NoError(t, json.NewDecoder(req.Body).Decode(&body))
					assert.Contains(t, body, "logsdb_columnar")
					calls = append(calls, fmt.Sprint(body["logsdb_columnar"]))
					fmt.Fprint(w, `{}`)
				case path == "/api/fleet/package_policies":
					calls = append(calls, "create package policy")
					fmt.Fprint(w, `{"item":{"id":"nginx"}}`)
				case strings.HasPrefix(path, "/api/fleet/agent_policies"):
					fmt.Fprint(w, `{"item":{"id":"policy","namespace":"stage","revision":1}}`)
				case path == "/api/fleet/agents":
					fmt.Fprintf(w, `{"items":[%s]}`, agent)
				case strings.HasPrefix(path, "/api/fleet/agents/agent"):
					fmt.Fprintf(w, `{"item":%s}`, agent)
				case strings.HasSuffix(path, "/_search"):
					fmt.Fprint(w, `{"hits":{"total":{"value":1},"hits":[{"_source":{"message":"test"},"fields":{"message":["test"]}}]}}`)
				case strings.HasSuffix(path, "/_migration/deprecations"):
					fmt.Fprint(w, `{}`)
				case strings.HasPrefix(path, "/_index_template/_simulate_index/"):
					fmt.Fprint(w, `{"template":{"settings":{"index":{"mode":"logsdb"}}}}`)
				case req.Method == http.MethodDelete && strings.HasPrefix(path, "/_data_stream/"):
					calls = append(calls, "delete streams")
					fmt.Fprint(w, `{"acknowledged":true}`)
				default:
					t.Errorf("unexpected %s %s", req.Method, path)
					http.NotFound(w, req)
				}
			}))
			defer server.Close()
			client, err := kibana.NewClient(kibana.Address(server.URL))
			require.NoError(t, err)
			es, err := elasticsearch.NewClient(elasticsearch.OptionWithAddress(server.URL))
			require.NoError(t, err)
			statePath := filepath.Join(t.TempDir(), serviceStateFileName)
			configPath := filepath.Join(source, "data_stream", "access", "_dev", "test", "system", fmt.Sprintf("test-%t-config.yml", !prior))
			run := func(stage string) {
				t.Helper()
				var info servicedeployer.ServiceInfo
				config, err := newConfig(configPath, info, "")
				require.NoError(t, err)
				require.NotNil(t, config.LogsDBColumnar)
				require.Equal(t, !prior, *config.LogsDBColumnar)
				r := tester{
					runSetup: stage == "setup", runTestsOnly: stage == "no-provision", runTearDown: stage == "tear-down",
					profile: &profile.Profile{ProfilePath: t.TempDir()}, packageRoot: source,
					pkgManifest: pkg, dataStreamManifest: ds, logsdbColumnar: config.LogsDBColumnar,
					kibanaClient: client, esAPI: es.API, serviceStateFilePath: statePath,
				}
				_, err = r.prepareScenario(ctx, config, stack.Config{}, info)
				require.NoError(t, err)
				if !r.runSetup {
					require.NoError(t, r.tearDownTest(ctx, true))
				}
			}
			run("setup")
			raw, err := os.ReadFile(statePath)
			require.NoError(t, err)
			require.Contains(t, string(raw), fmt.Sprintf(`"orig_logsdb_columnar":%t`, prior))
			expected := []string{fmt.Sprint(!prior), "create package policy"}
			require.Equal(t, expected, calls)
			run("no-provision")
			expected = append(expected, "create package policy", "delete streams")
			require.Equal(t, expected, calls)
			run("tear-down")
			require.Equal(t, append(expected, "delete streams", fmt.Sprint(prior)), calls)
		})
	}
}

func TestColumnarPreservesUnavailableOptIn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		assert.Equal(t, http.MethodGet, req.Method)
		if req.URL.Path == "/api/status" {
			fmt.Fprint(w, `{"version":{"number":"9.7.0","build_snapshot":true}}`)
			return
		}
		fmt.Fprint(w, `{"item":{"name":"nginx","elasticsearch":{"logsdb_columnar":"default"},
			"data_streams":[{"type":"logs"},{"type":"logs","elasticsearch":{"logsdb_columnar":"unsupported"}}],
			"installationInfo":{"logsdb_columnar_enabled":true}}}`)
	}))
	defer server.Close()
	client, err := kibana.NewClient(kibana.Address(server.URL))
	require.NoError(t, err)
	r := tester{kibanaClient: client, pkgManifest: &packages.PackageManifest{Name: "nginx"}}
	_, err = r.setLogsDBColumnar(t.Context(), false)
	require.ErrorContains(t, err, "restoring the saved opt-in")
	assert.Nil(t, r.resetLogsDBColumnarHandler)
}
