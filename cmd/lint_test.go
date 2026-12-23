// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package cmd

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLintAndCheckGroupDirectory runs lint and check in a group directory. Both
// validate the group. check does not build: building in a group directory fails.
func TestLintAndCheckGroupDirectory(t *testing.T) {
	commands := map[string]func() *cobra.Command{
		"lint":  func() *cobra.Command { return setupLintCommand().Command },
		"check": func() *cobra.Command { return setupCheckCommand().Command },
	}
	groups := []struct {
		name          string
		groupRoot     string
		expectedError string
	}{
		{
			name:      "valid group",
			groupRoot: filepath.Join("..", "test", "packages", "groups", "nginx_grouped"),
		},
		{
			name:          "group with a missing icon",
			groupRoot:     filepath.Join("..", "internal", "validation", "testdata", "groups", "missing_icon"),
			expectedError: "field icons.0.src: relative path is invalid",
		},
	}
	for commandName, newCommand := range commands {
		for _, group := range groups {
			t.Run(commandName+"/"+group.name, func(t *testing.T) {
				groupRoot, err := filepath.Abs(group.groupRoot)
				require.NoError(t, err)
				t.Chdir(groupRoot)

				cmd := newCommand()
				cmd.SetOut(io.Discard)
				err = cmd.RunE(cmd, nil)
				if group.expectedError == "" {
					assert.NoError(t, err)
					return
				}
				require.Error(t, err)
				assert.ErrorContains(t, err, "linting package group failed: package group (path: "+groupRoot+")")
				assert.ErrorContains(t, err, group.expectedError)
			})
		}
	}
}
