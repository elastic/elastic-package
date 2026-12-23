// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package validation

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateGroupFromPath(t *testing.T) {
	tests := []struct {
		name          string
		groupRoot     string
		expectedError string
	}{
		{
			name:      "valid group",
			groupRoot: filepath.Join("..", "..", "test", "packages", "groups", "nginx_grouped"),
		},
		{
			name:          "group name not matching the pattern",
			groupRoot:     filepath.Join("testdata", "groups", "Bad-Name"),
			expectedError: "must match the pattern '^[a-z0-9_]+$'",
		},
		{
			name:          "missing icon",
			groupRoot:     filepath.Join("testdata", "groups", "missing_icon"),
			expectedError: "field icons.0.src: relative path is invalid",
		},
		{
			name:          "file not allowed in img",
			groupRoot:     filepath.Join("testdata", "groups", "bad_img_content"),
			expectedError: "item [notes.txt] is not allowed in folder",
		},
		{
			name:          "child that is not a package",
			groupRoot:     filepath.Join("testdata", "groups", "bad_child"),
			expectedError: "expecting to find [manifest.yml] file in folder",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateGroupFromPath(tt.groupRoot)
			if tt.expectedError == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorContains(t, err, "package group (path: "+tt.groupRoot+")")
			assert.ErrorContains(t, err, tt.expectedError)
		})
	}
}
