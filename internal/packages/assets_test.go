// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package packages

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadAlertRuleTemplateAssets(t *testing.T) {
	root := "../../test/packages/parallel/alert_rule_templates_v2"
	dir := filepath.Join(root, "kibana", "alerting_rule_template")

	assets, err := loadKibanaAssets(root)
	require.NoError(t, err)
	ids := make([]string, 0, len(assets))
	for _, asset := range assets {
		require.Equal(t, AlertRuleTemplateType, asset.Type)
		require.Equal(t, filepath.Join(dir, asset.ID+".json"), asset.SourcePath)
		ids = append(ids, asset.ID)
	}
	require.ElementsMatch(t, []string{
		"alert_rule_templates_v2-errors-v2",
		"alert_rule_templates_v2-host-down-classic",
		"alert_rule_templates_v2-latency-classic",
		"alert_rule_templates_v2-latency-v2",
	}, ids)
}

func TestLoadAlertRuleTemplateAssetsWithoutID(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "kibana", "alerting_rule_template")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "invalid.json"), []byte(`{"attributes":{"engine":"v2"}}`), 0o644))

	_, err := loadKibanaAssets(root)
	require.ErrorContains(t, err, "empty asset ID")
}

func TestLoadPackageAssetsOTelIndexTemplates(t *testing.T) {
	root := t.TempDir()
	writeFile := func(path, content string) {
		t.Helper()
		path = filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	writeFile("manifest.yml", "name: pkg\nversion: 0.0.1\ntype: integration\n")
	writeFile("data_stream/ecs/manifest.yml", "title: ECS\ntype: logs\n")
	writeFile("data_stream/otel/manifest.yml", "title: OTel\ntype: logs\n")

	indexTemplates := func(assets []Asset) map[string]Asset {
		result := make(map[string]Asset)
		for _, asset := range assets {
			if asset.Type == AssetTypeElasticsearchIndexTemplate.typeName {
				result[asset.DataStream] = asset
			}
		}
		return result
	}

	t.Run("without otel data streams", func(t *testing.T) {
		assets, err := LoadPackageAssets(root, nil)
		require.NoError(t, err)
		templates := indexTemplates(assets)
		require.Equal(t, "logs-pkg.ecs", templates["ecs"].ID)
		require.Empty(t, templates["ecs"].FallbackIDs)
		require.Equal(t, "logs-pkg.otel", templates["otel"].ID)
		require.Empty(t, templates["otel"].FallbackIDs)
	})

	t.Run("with otel data streams", func(t *testing.T) {
		assets, err := LoadPackageAssets(root, map[string]bool{"otel": true})
		require.NoError(t, err)
		templates := indexTemplates(assets)
		require.Equal(t, "logs-pkg.ecs", templates["ecs"].ID)
		require.Empty(t, templates["ecs"].FallbackIDs)
		require.Equal(t, "logs-pkg.otel.otel", templates["otel"].ID)
		require.Equal(t, []string{"logs-pkg.otel"}, templates["otel"].FallbackIDs)
	})
}
