// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package kibana

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSupportsAlertRuleTemplates(t *testing.T) {
	cases := []struct {
		number   string
		snapshot bool
		expected bool
	}{
		{number: "8.19.0", expected: false},
		{number: "9.1.9", expected: false},
		{number: "9.2.0", expected: true},
		{number: "9.2.0", snapshot: true, expected: true},
		{number: "9.6.0", snapshot: true, expected: true},
		{number: "", expected: true},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s snapshot=%t", c.number, c.snapshot), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"version":{"number":%q,"build_snapshot":%t}}`, c.number, c.snapshot)
			}))
			defer server.Close()

			client, err := NewClient(Address(server.URL))
			require.NoError(t, err)
			assert.Equal(t, c.expected, client.SupportsAlertRuleTemplates())
		})
	}
}

func TestSetLogsDBColumnar(t *testing.T) {
	cases := []struct {
		title        string
		enabled      bool
		status       int
		expectedBody string
		expectedErr  string
	}{
		{
			title:        "turn on",
			enabled:      true,
			status:       http.StatusOK,
			expectedBody: `{"logsdb_columnar":true}`,
		},
		{
			title:        "turn off",
			enabled:      false,
			status:       http.StatusOK,
			expectedBody: `{"logsdb_columnar":false}`,
		},
		{
			title:        "refused by Fleet",
			enabled:      true,
			status:       http.StatusBadRequest,
			expectedBody: `{"logsdb_columnar":true}`,
			expectedErr:  "could not set logsdb_columnar to true for package nginx; API status code = 400",
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			var method, path, body string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method, path = r.Method, r.URL.Path
				b, _ := io.ReadAll(r.Body)
				body = string(b)
				w.WriteHeader(c.status)
				fmt.Fprint(w, `{}`)
			}))
			t.Cleanup(server.Close)

			client := newTestClient(t, server.URL)
			err := client.SetLogsDBColumnar(t.Context(), "nginx", c.enabled)
			if c.expectedErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), c.expectedErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, http.MethodPut, method)
			assert.Equal(t, "/api/fleet/epm/packages/nginx", path)
			assert.JSONEq(t, c.expectedBody, body)
		})
	}
}

func TestGetPackageLogsDBColumnarEnabled(t *testing.T) {
	cases := []struct {
		title    string
		response string
		expected bool
	}{
		{
			title:    "enabled",
			response: `{"item":{"name":"nginx","installationInfo":{"logsdb_columnar_enabled":true}}}`,
			expected: true,
		},
		{
			title:    "disabled",
			response: `{"item":{"name":"nginx","installationInfo":{"logsdb_columnar_enabled":false}}}`,
			expected: false,
		},
		{
			title:    "not returned by Kibana",
			response: `{"item":{"name":"nginx","installationInfo":{}}}`,
			expected: false,
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, c.response)
			}))
			t.Cleanup(server.Close)

			client := newTestClient(t, server.URL)
			pkg, err := client.GetPackage(t.Context(), "nginx")
			require.NoError(t, err)
			require.NotNil(t, pkg.InstallationInfo)
			assert.Equal(t, c.expected, pkg.InstallationInfo.LogsDBColumnarEnabled)
		})
	}
}

func newTestClient(t *testing.T, address string) *Client {
	version := func(c *Client) {
		c.versionInfo = VersionInfo{Number: "9.6.0"}
		c.semver = semver.MustParse(c.versionInfo.Number)
	}
	client, err := NewClient(version, Address(address), RetryMax(0))
	require.NoError(t, err)
	return client
}

func TestSupportsLogsDBColumnar(t *testing.T) {
	cases := []struct {
		number   string
		snapshot bool
		expected bool
	}{
		{number: "8.19.0", expected: false},
		{number: "9.6.3", expected: false},
		{number: "9.7.0", expected: true},
		{number: "9.7.0", snapshot: true, expected: true},
		{number: "9.7.0-SNAPSHOT", expected: true},
		{number: "9.7.0-rc1", expected: true},
		{number: "9.6.99", expected: false},
		{number: "10.0.0", expected: true},
		{number: "", expected: true},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s snapshot=%t", c.number, c.snapshot), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"version":{"number":%q,"build_snapshot":%t}}`, c.number, c.snapshot)
			}))
			defer server.Close()

			client, err := NewClient(Address(server.URL))
			require.NoError(t, err)
			assert.Equal(t, c.expected, client.SupportsLogsDBColumnar())
		})
	}
}

func TestSetLogsDBColumnarConflicts(t *testing.T) {
	old := logsdbColumnarRetryInterval
	logsdbColumnarRetryInterval = time.Millisecond
	t.Cleanup(func() { logsdbColumnarRetryInterval = old })

	cases := []struct {
		title            string
		responses        []string // 409 bodies before a final 200; "" means stop with 200
		expectedAttempts int
		expectedErr      string
	}{
		{
			// The delayed recovery task holds the package lock while it reconciles writers.
			title:            "lock held by recovery task",
			responses:        []string{`{"statusCode":409,"message":"A columnar update is in progress for nginx. Retry later."}`, ""},
			expectedAttempts: 2,
		},
		{
			title:            "installation in progress, then concurrent save",
			responses:        []string{`{"statusCode":409,"message":"Could not change the logsdb_columnar index mode of nginx: an installation or upgrade is currently in progress."}`, `{"statusCode":409,"message":"Installation changed while updating nginx. Retry the change."}`, ""},
			expectedAttempts: 3,
		},
		{
			title:            "reinstall required is final",
			responses:        []string{`{"statusCode":409,"message":"Could not change the logsdb_columnar index mode of nginx: missing index templates logs-nginx.access. Reinstall the package to restore them, then try again."}`},
			expectedAttempts: 1,
			expectedErr:      "API status code = 409",
		},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			attempts := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := ""
				if attempts < len(c.responses) {
					body = c.responses[attempts]
				}
				attempts++
				if body == "" {
					fmt.Fprint(w, `{}`)
					return
				}
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, body)
			}))
			t.Cleanup(server.Close)

			client := newTestClient(t, server.URL)
			err := client.SetLogsDBColumnar(t.Context(), "nginx", true)
			if c.expectedErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), c.expectedErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, c.expectedAttempts, attempts)
		})
	}
}

func TestSetLogsDBColumnarDeadlineIncludesRequest(t *testing.T) {
	previous := logsdbColumnarUpdateTimeout
	logsdbColumnarUpdateTimeout = 20 * time.Millisecond
	t.Cleanup(func() { logsdbColumnarUpdateTimeout = previous })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
			http.Error(w, "request was not canceled", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	client := newTestClient(t, server.URL)
	err := client.SetLogsDBColumnar(context.WithoutCancel(t.Context()), "nginx", false)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
