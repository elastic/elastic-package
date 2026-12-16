// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package policy

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
	"gopkg.in/yaml.v3"

	"github.com/elastic/elastic-package/internal/common"
	"github.com/elastic/elastic-package/internal/kibana"
	"github.com/elastic/elastic-package/internal/logger"
)

func dumpExpectedAgentPolicy(ctx context.Context, kibanaClient *kibana.Client, testPath string, policyID string) error {
	policy, err := kibanaClient.DownloadPolicy(ctx, policyID)
	if err != nil {
		return fmt.Errorf("failed to download policy %q: %w", policyID, err)
	}

	d, err := cleanPolicy(policy, policyEntryFilters)
	if err != nil {
		return fmt.Errorf("failed to prepare policy to store: %w", err)
	}

	err = os.WriteFile(expectedPathFor(testPath), d, 0644)
	if err != nil {
		return fmt.Errorf("failed to write policy: %w", err)
	}

	return nil
}

func assertExpectedAgentPolicy(ctx context.Context, kibanaClient *kibana.Client, testPath string, policyID string, ignoreFields []string) error {
	policy, err := kibanaClient.DownloadPolicy(ctx, policyID)
	if err != nil {
		return fmt.Errorf("failed to download policy %q: %w", policyID, err)
	}
	expectedPolicy, err := os.ReadFile(expectedPathFor(testPath))
	if err != nil {
		return fmt.Errorf("failed to read expected policy: %w", err)
	}

	filters := filtersWithIgnoreFields(policyEntryFilters, ignoreFields)
	diff, err := comparePolicies(expectedPolicy, policy, filters)
	if err != nil {
		return fmt.Errorf("failed to compare policies: %w", err)
	}
	if len(diff) > 0 {
		return fmt.Errorf("unexpected content in policy: %s", diff)
	}

	return nil
}

func comparePolicies(expected, found []byte, filters []policyEntryFilter) (string, error) {
	logger.Tracef("expected policy before cleaning:\n%s", string(expected))
	logger.Tracef("found policy before cleaning:\n%s", string(found))
	want, err := cleanPolicy(expected, filters)
	if err != nil {
		return "", fmt.Errorf("failed to prepare expected policy: %w", err)
	}
	got, err := cleanPolicy(found, filters)
	if err != nil {
		return "", fmt.Errorf("failed to prepare found policy: %w", err)
	}
	logger.Tracef("expected policy after cleaning:\n%s", want)
	logger.Tracef("found policy after cleaning:\n%s", got)

	if bytes.Equal(want, got) {
		return "", nil
	}

	var diff bytes.Buffer
	err = difflib.WriteUnifiedDiff(&diff, difflib.UnifiedDiff{
		A:        difflib.SplitLines(string(want)),
		B:        difflib.SplitLines(string(got)),
		FromFile: "want",
		ToFile:   "got",
		Context:  1,
	})
	if err != nil {
		return "", fmt.Errorf("failed to compare policies: %w", err)
	}
	return diff.String(), nil
}

func expectedPathFor(testPath string) string {
	ext := filepath.Ext(testPath)
	return strings.TrimSuffix(testPath, ext) + ".expected"
}

// filtersWithIgnoreFields appends dynamic stream-level field removal filters
// derived from the test config's ignore_fields list to the base filters.
func filtersWithIgnoreFields(base []policyEntryFilter, ignoreFields []string) []policyEntryFilter {
	if len(ignoreFields) == 0 {
		return base
	}
	streamFilters := make([]policyEntryFilter, len(ignoreFields))
	for i, f := range ignoreFields {
		streamFilters[i] = policyEntryFilter{name: f}
	}
	return append(slices.Clone(base), policyEntryFilter{
		name: "inputs",
		elementsEntries: []policyEntryFilter{
			{name: "streams", elementsEntries: streamFilters},
		},
	})
}

type policyEntryFilter struct {
	name               string
	elementsEntries    []policyEntryFilter
	mapValues          []policyEntryFilter
	keyPattern         *regexp.Regexp
	memberReplace      *policyEntryReplace
	stringValueReplace *policyEntryReplace
	deletePattern      *regexp.Regexp
	onlyIfEmpty        bool
	ignoreValues       []any
}

type policyEntryReplace struct {
	regexp  *regexp.Regexp
	replace string
}

// beatsauthPattern matches OTel component IDs for the beatsauth extension injected by Fleet.
var beatsauthPattern = regexp.MustCompile(`^beatsauth/`)

// policyEntryFilter includes a list of filters to do to the policy. These filters
// are used to remove or control fields whose content is not relevant for the package
// test.
var policyEntryFilters = []policyEntryFilter{
	// IDs are not relevant.
	{name: "id"},
	{name: "inputs", elementsEntries: []policyEntryFilter{
		{name: "id"},
		{name: "package_policy_id"},
		{name: "streams", elementsEntries: []policyEntryFilter{
			{name: "id"},
		}},
		{name: "name", stringValueReplace: &policyEntryReplace{
			regexp:  regexp.MustCompile(`^(.+)-[0-9]+$`),
			replace: "$1",
		}},
	}},
	// Secret reference IDs change on every installation, so only the number of references
	// would be left to compare. Since kibana#287642 (9.4, 9.5, 9.6.0) Fleet no longer lists
	// references that the compiled inputs don't use, so even the number depends on the stack.
	{name: "secret_references"},

	// Avoid having to regenerate files every time the package version changes.
	{name: "inputs", elementsEntries: []policyEntryFilter{
		{name: "meta.package.version"},
	}},

	// Revision is not relevant, it is usually the same.
	{name: "revision"},
	{name: "inputs", elementsEntries: []policyEntryFilter{
		{name: "revision"},
	}},

	// Outputs, agent and fleet can depend on the deployment.
	{name: "agent"},
	{name: "fleet"},
	{name: "outputs"},
	{name: "exporters", mapValues: []policyEntryFilter{
		{name: "endpoints", memberReplace: &policyEntryReplace{
			regexp:  regexp.MustCompile(`^https?://.*$`),
			replace: "https://elasticsearch:9200",
		}},
		// auth is injected by Fleet since 9.4.0 and may appear in any exporter, not just
		// elasticsearch. Removed for backwards compatibility with older stacks.
		{name: "auth"},
	}},

	// Elasticsearch output settings translated by Fleet into explicit OTel elasticsearch
	// exporter fields since 9.5.5 (kibana#288039, buildOtelEsExporterConfig in Fleet's
	// otel_output_settings.ts — the source of truth for this list). Their values depend on
	// the output preset and deployment, not on the package, and they are absent on older
	// stacks, so they are removed for backwards compatibility.
	{name: "exporters", keyPattern: regexp.MustCompile(`^elasticsearch/`), mapValues: []policyEntryFilter{
		{name: "bulk_response_filter_path"},
		{name: "compression"},
		{name: "compression_params"},
		{name: "headers"},
		{name: "include_source_on_error"},
		{name: "logs_dynamic_id"},
		{name: "logs_dynamic_pipeline"},
		{name: "max_conns_per_host"},
		{name: "retry"},
		{name: "sending_queue"},
		{name: "suppress_conflict_errors"},
	}},

	// Fields injected by Fleet into OTel policies since 9.4.0 (beatsauth extension).
	{name: "extensions", deletePattern: beatsauthPattern},
	{name: "extensions", onlyIfEmpty: true},
	{name: "service.extensions", deletePattern: beatsauthPattern},
	{name: "service.extensions", onlyIfEmpty: true},

	// Signatures that change from installation to installation.
	{name: "agent.protection.uninstall_token_hash"},
	{name: "agent.protection.signing_key"},
	{name: "signed"},

	// We want to check permissions, but one is stored under a random UUID, replace it.
	{name: "output_permissions.default", memberReplace: &policyEntryReplace{
		// Match things that look like UUIDs.
		regexp:  regexp.MustCompile(`^[a-z0-9]{4,}(-[a-z0-9]{4,})+$`),
		replace: "uuid-for-permissions-on-related-indices",
	}},

	// Namespaces may not be present in older versions of the stack.
	{name: "namespaces", onlyIfEmpty: true, ignoreValues: []any{"default"}},

	// Values set by Fleet in input packages starting on 9.1.0.
	{name: "inputs", elementsEntries: []policyEntryFilter{
		{name: "streams", elementsEntries: []policyEntryFilter{
			{name: "data_stream.type"},
			{name: "data_stream.elasticsearch.dynamic_dataset"},
			{name: "data_stream.elasticsearch.dynamic_namespace"},
			{name: "data_stream.elasticsearch", onlyIfEmpty: true},
		}},
	}},

	// Fields present since 9.3.0.
	{name: "inputs", elementsEntries: []policyEntryFilter{
		{name: "meta.package.policy_template"},
		{name: "meta.package.release"},
	}},
}

// cleanPolicy prepares a policy YAML as returned by the download API to be compared with other
// policies. This preparation is based on removing contents that are generated, or replace them
// by controlled values.
func cleanPolicy(policy []byte, entriesToClean []policyEntryFilter) ([]byte, error) {
	var policyMap common.MapStr
	err := yaml.Unmarshal(policy, &policyMap)
	if err != nil {
		return nil, fmt.Errorf("failed to decode policy: %w", err)
	}

	policyMap, err = cleanPolicyMap(policyMap, entriesToClean)
	if err != nil {
		return nil, err
	}

	data, err := yaml.Marshal(policyMap)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal policy: %w", err)
	}

	return normalizePolicyToCanonical(data)
}
