// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package builder

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// insertAfterLine returns data with line inserted right after the first line
// starting with prefix.
func insertAfterLine(t *testing.T, data []byte, prefix, line string) []byte {
	t.Helper()
	lines := bytes.SplitAfter(data, []byte("\n"))
	for i, l := range lines {
		if bytes.HasPrefix(l, []byte(prefix)) {
			var result []byte
			for _, before := range lines[:i+1] {
				result = append(result, before...)
			}
			result = append(result, []byte(line+"\n")...)
			for _, after := range lines[i+1:] {
				result = append(result, after...)
			}
			return result
		}
	}
	t.Fatalf("no line starting with %q", prefix)
	return nil
}

func TestSetManifestGroup(t *testing.T) {
	cases := []struct {
		title    string
		manifest string
		group    string
	}{
		{
			title:    "integration without group",
			manifest: "../../test/packages/groups/nginx/nginx/manifest.yml",
			group:    "nginx",
		},
		{
			title:    "name is not the first key and the file has comments",
			manifest: "testdata/manifest_group/name_not_first.yml",
			group:    "some_group",
		},
		{
			title:    "comment right after name stays with the next key",
			manifest: "testdata/manifest_group/comment_after_name.yml",
			group:    "some_group",
		},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			manifest, err := os.ReadFile(c.manifest)
			require.NoError(t, err)

			result, err := setManifestGroup(manifest, c.group)
			require.NoError(t, err)

			expected := insertAfterLine(t, manifest, "name: ", "group: "+c.group)
			assert.Equal(t, string(expected), string(result))
		})
	}

	t.Run("same group is left unchanged", func(t *testing.T) {
		manifest, err := os.ReadFile("../../test/packages/groups/nginx/nginx_otel/manifest.yml")
		require.NoError(t, err)

		result, err := setManifestGroup(manifest, "nginx")
		require.NoError(t, err)
		assert.Equal(t, string(manifest), string(result))
	})

	t.Run("different group fails", func(t *testing.T) {
		manifest, err := os.ReadFile("testdata/groups/conflicting_group/member/manifest.yml")
		require.NoError(t, err)

		_, err = setManifestGroup(manifest, "conflicting_group")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `"other"`)
		assert.Contains(t, err.Error(), `"conflicting_group"`)
	})

	t.Run("empty group is replaced in place", func(t *testing.T) {
		result, err := setManifestGroup([]byte("name: member\ngroup:\ntitle: Member\n"), "some_group")
		require.NoError(t, err)
		assert.Equal(t, "name: member\ngroup: some_group\ntitle: Member\n", string(result))
	})

	t.Run("manifest without name fails", func(t *testing.T) {
		_, err := setManifestGroup([]byte("title: No name\nversion: 0.1.0\n"), "some_group")
		require.Error(t, err)
	})

	t.Run("empty manifest fails", func(t *testing.T) {
		for _, manifest := range []string{"", "\n"} {
			_, err := setManifestGroup([]byte(manifest), "some_group")
			require.Error(t, err)
		}
	})

	t.Run("manifest that is not a mapping fails", func(t *testing.T) {
		_, err := setManifestGroup([]byte("- name\n- title\n"), "some_group")
		require.Error(t, err)
	})
}
