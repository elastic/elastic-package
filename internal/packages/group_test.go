// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package packages

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const groupFixture = "../../test/packages/groups/nginx_grouped"

func absPath(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	require.NoError(t, err)
	return abs
}

// mixedGroupAndPackageDir returns a directory holding both group.yml and
// manifest.yml, as a built package with a group does.
func mixedGroupAndPackageDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, GroupDefinitionFile), []byte("title: Mixed\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, PackageManifestFile), []byte("name: mixed\n"), 0o644))
	return dir
}

func TestFindParentGroup(t *testing.T) {
	cases := []struct {
		title          string
		repositoryRoot string // the repository when empty
		packageRoot    string
		groupRoot      string // empty when no group is expected
	}{
		{
			title:       "integration member",
			packageRoot: filepath.Join(groupFixture, "nginx_grouped"),
			groupRoot:   groupFixture,
		},
		{
			title:       "input member",
			packageRoot: filepath.Join(groupFixture, "nginx_grouped_otel"),
			groupRoot:   groupFixture,
		},
		{
			title:       "flat package",
			packageRoot: "../../test/packages/parallel/nginx",
		},
		{
			title:       "only the direct parent is checked",
			packageRoot: filepath.Join(groupFixture, "nginx_grouped", "data_stream", "access"),
		},
		{
			title:          "group at the repository root",
			repositoryRoot: groupFixture,
			packageRoot:    filepath.Join(groupFixture, "nginx_grouped"),
			groupRoot:      groupFixture,
		},
		{
			title:          "package at the repository root is not in a group",
			repositoryRoot: filepath.Join(groupFixture, "nginx_grouped"),
			packageRoot:    filepath.Join(groupFixture, "nginx_grouped"),
		},
	}

	// Package roots are relative: FindParentGroup returns an absolute group root.
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			repositoryRoot := c.repositoryRoot
			if repositoryRoot == "" {
				repositoryRoot = "../.."
			}
			groupRoot, found, err := FindParentGroup(repositoryRoot, c.packageRoot)
			require.NoError(t, err)
			assert.Equal(t, c.groupRoot != "", found)
			if c.groupRoot != "" {
				assert.Equal(t, absPath(t, c.groupRoot), groupRoot)
			} else {
				assert.Empty(t, groupRoot)
			}
		})
	}

	t.Run("parent with group.yml and manifest.yml is not a group", func(t *testing.T) {
		parent := mixedGroupAndPackageDir(t)
		member := filepath.Join(parent, "member")
		require.NoError(t, os.Mkdir(member, 0o755))

		groupRoot, found, err := FindParentGroup(parent, member)
		require.NoError(t, err)
		assert.False(t, found)
		assert.Empty(t, groupRoot)
	})
}

func TestFindPackageRootFromGroups(t *testing.T) {
	t.Run("group directory", func(t *testing.T) {
		groupRoot := absPath(t, groupFixture)

		_, err := FindPackageRootFrom(groupRoot)
		require.ErrorIs(t, err, ErrGroupDirectory)
		assert.NotErrorIs(t, err, ErrPackageRootNotFound)
		assert.Contains(t, err.Error(), groupRoot)
	})

	cases := []struct {
		title       string
		fromDir     string
		packageRoot string
	}{
		{
			title:       "member root",
			fromDir:     filepath.Join(groupFixture, "nginx_grouped"),
			packageRoot: filepath.Join(groupFixture, "nginx_grouped"),
		},
		{
			title:       "member subdirectory",
			fromDir:     filepath.Join(groupFixture, "nginx_grouped", "data_stream", "access"),
			packageRoot: filepath.Join(groupFixture, "nginx_grouped"),
		},
		{
			title:       "flat package subdirectory",
			fromDir:     "../../test/packages/parallel/nginx/data_stream",
			packageRoot: "../../test/packages/parallel/nginx",
		},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			packageRoot, err := FindPackageRootFrom(absPath(t, c.fromDir))
			require.NoError(t, err)
			assert.Equal(t, absPath(t, c.packageRoot), packageRoot)
		})
	}

	t.Run("group subdirectory behaves as any other directory", func(t *testing.T) {
		_, err := FindPackageRootFrom(absPath(t, filepath.Join(groupFixture, "img")))
		require.ErrorIs(t, err, ErrPackageRootNotFound)
		assert.NotErrorIs(t, err, ErrGroupDirectory)
	})
}

func TestIsGroupDirectory(t *testing.T) {
	cases := []struct {
		title    string
		dir      string
		expected bool
	}{
		{
			title:    "group directory",
			dir:      groupFixture,
			expected: true,
		},
		{
			title:    "group member",
			dir:      filepath.Join(groupFixture, "nginx_grouped"),
			expected: false,
		},
		{
			title:    "group img directory",
			dir:      filepath.Join(groupFixture, "img"),
			expected: false,
		},
		{
			title:    "flat package",
			dir:      "../../test/packages/parallel/nginx",
			expected: false,
		},
		{
			title:    "directory that does not exist",
			dir:      filepath.Join(groupFixture, "not_there"),
			expected: false,
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			isGroup, err := IsGroupDirectory(c.dir)
			require.NoError(t, err)
			assert.Equal(t, c.expected, isGroup)
		})
	}

	t.Run("group.yml and manifest.yml", func(t *testing.T) {
		isGroup, err := IsGroupDirectory(mixedGroupAndPackageDir(t))
		require.NoError(t, err)
		assert.False(t, isGroup)
	})

	t.Run("group.yml is a directory", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(dir, GroupDefinitionFile), 0o755))

		isGroup, err := IsGroupDirectory(dir)
		require.NoError(t, err)
		assert.False(t, isGroup)
	})

	t.Run("unreadable directory returns an error", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("directory permissions work differently on Windows")
		}
		if os.Getuid() == 0 {
			t.Skip("permissions are not enforced for root")
		}
		dir := t.TempDir()
		locked := filepath.Join(dir, "locked")
		require.NoError(t, os.Mkdir(locked, 0o000))
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

		_, err := IsGroupDirectory(locked)
		require.Error(t, err)
	})
}
