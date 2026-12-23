// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package builder

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// insertAfterLine returns data with line inserted right after the first line
// starting with prefix.
func insertAfterLine(t *testing.T, data []byte, prefix, line string) []byte {
	t.Helper()
	lines := bytes.SplitAfter(data, []byte("\n"))
	i := slices.IndexFunc(lines, func(l []byte) bool { return bytes.HasPrefix(l, []byte(prefix)) })
	require.GreaterOrEqual(t, i, 0, "no line starting with %q", prefix)
	return bytes.Join(slices.Insert(lines, i+1, []byte(line+"\n")), nil)
}

func TestSetManifestGroup(t *testing.T) {
	cases := []struct {
		title    string
		manifest string
		group    string
	}{
		{
			title:    "integration without group",
			manifest: "../../test/packages/groups/nginx_grouped/nginx_grouped/manifest.yml",
			group:    "nginx_grouped",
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
		manifest, err := os.ReadFile("../../test/packages/groups/nginx_grouped/nginx_grouped_otel/manifest.yml")
		require.NoError(t, err)

		result, err := setManifestGroup(manifest, "nginx_grouped")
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

	t.Run("quoted name key", func(t *testing.T) {
		for _, name := range []string{`"name"`, `'name'`} {
			result, err := setManifestGroup([]byte(name+": member\ntitle: Member\n"), "some_group")
			require.NoError(t, err, "name key %s", name)
			assert.Equal(t, name+": member\ngroup: some_group\ntitle: Member\n", string(result))
		}
	})

	t.Run("manifest without name, empty or not a mapping fails", func(t *testing.T) {
		for _, manifest := range []string{"title: No name\nversion: 0.1.0\n", "", "\n", "- name\n- title\n"} {
			_, err := setManifestGroup([]byte(manifest), "some_group")
			require.Error(t, err, "manifest %q", manifest)
		}
	})
}

// copyMemberToBuildDir copies the member package directory into a temporary
// directory standing for its built package, and returns that directory.
func copyMemberToBuildDir(t *testing.T, memberDir string) string {
	t.Helper()
	buildDir := t.TempDir()
	require.NoError(t, os.CopyFS(buildDir, os.DirFS(memberDir)))
	return buildDir
}

// skipIfNotSymlink skips the test when path is not checked out as a symlink,
// as happens with git on Windows without core.symlinks.
func skipIfNotSymlink(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	if info.Mode()&os.ModeSymlink == 0 {
		t.Skipf("%s is not checked out as a symlink", path)
	}
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { root.Close() })
	return root
}

func TestCopyGroupFiles(t *testing.T) {
	// run copies the group files into a copy of the member package and returns
	// that copy. symlink, when set, is a path in the group that must be a
	// symlink on disk for the case to make sense.
	run := func(t *testing.T, groupDir, member, symlink string) (string, error) {
		t.Helper()
		if symlink != "" {
			skipIfNotSymlink(t, filepath.Join(groupDir, symlink))
		}
		buildDir := copyMemberToBuildDir(t, filepath.Join(groupDir, member))
		return buildDir, copyGroupFiles(openRoot(t, groupDir), openRoot(t, buildDir))
	}

	cases := []struct {
		title    string
		groupDir string
		member   string
		copied   []string
		symlink  string
	}{
		{
			title:    "group with icon",
			groupDir: "../../test/packages/groups/nginx_grouped",
			member:   "nginx_grouped",
			copied:   []string{"group.yml", "img/group_nginx_grouped.svg"},
		},
		{
			title:    "group without icons",
			groupDir: "testdata/groups/no_icons",
			member:   "member",
			copied:   []string{"group.yml"},
		},
		{
			title:    "icon is a symlink inside the group",
			groupDir: "testdata/groups/inner_symlink",
			member:   "member",
			copied:   []string{"group.yml", "img/group_logo.svg"},
			symlink:  "img/group_logo.svg",
		},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			buildDir, err := run(t, c.groupDir, c.member, c.symlink)
			require.NoError(t, err)

			for _, name := range c.copied {
				expected, err := os.ReadFile(filepath.Join(c.groupDir, name))
				require.NoError(t, err)

				info, err := os.Lstat(filepath.Join(buildDir, name))
				require.NoError(t, err)
				assert.True(t, info.Mode().IsRegular(), "%s must be copied as a regular file", name)

				copied, err := os.ReadFile(filepath.Join(buildDir, name))
				require.NoError(t, err)
				assert.Equal(t, string(expected), string(copied), name)
			}
		})
	}

	failures := []struct {
		title       string
		groupDir    string
		errContains []string
		notExist    bool
		symlink     string
	}{
		{
			title:       "icon already exists in the package, even if identical",
			groupDir:    "testdata/groups/icon_collision",
			errContains: []string{`"/img/logo_member.svg"`, "already exists"},
		},
		{
			title:       "icon src listed more than once",
			groupDir:    "testdata/groups/duplicate_icon",
			errContains: []string{`"/img/group_logo.svg"`, "listed more than once"},
		},
		{
			title:       "missing icon",
			groupDir:    "testdata/groups/missing_icon",
			errContains: []string{`"/img/missing.svg"`},
			notExist:    true,
		},
		{
			title:       "icon path escaping the group",
			groupDir:    "testdata/groups/escaping_path",
			errContains: []string{`"/img/../../outside.svg"`, "path escapes from parent"},
		},
		{
			title:       "icon symlink escaping the group",
			groupDir:    "testdata/groups/escaping_symlink",
			errContains: []string{`"/img/group_logo.svg"`, "path escapes from parent"},
			symlink:     "img/group_logo.svg",
		},
	}
	for _, c := range failures {
		t.Run(c.title, func(t *testing.T) {
			_, err := run(t, c.groupDir, "member", c.symlink)
			require.Error(t, err)
			for _, s := range c.errContains {
				assert.Contains(t, err.Error(), s)
			}
			assert.Equal(t, c.notExist, errors.Is(err, fs.ErrNotExist))
		})
	}

	t.Run("group definition already exists in the package", func(t *testing.T) {
		groupDir := "testdata/groups/no_icons"
		buildDir := copyMemberToBuildDir(t, filepath.Join(groupDir, "member"))
		require.NoError(t, os.WriteFile(filepath.Join(buildDir, "group.yml"), []byte("title: Other\n"), 0o644))

		err := copyGroupFiles(openRoot(t, groupDir), openRoot(t, buildDir))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `"group.yml"`)
		assert.Contains(t, err.Error(), "already exists")
	})
}

func TestIncludeGroupPackageAtRepositoryRoot(t *testing.T) {
	// The group directory is outside the repository, so it is ignored.
	packageRoot, err := filepath.Abs("../../test/packages/groups/nginx_grouped/nginx_grouped")
	require.NoError(t, err)
	buildPackageRoot := copyMemberToBuildDir(t, packageRoot)

	require.NoError(t, includeGroup(openRoot(t, packageRoot), packageRoot, buildPackageRoot))

	source, err := os.ReadFile(filepath.Join(packageRoot, "manifest.yml"))
	require.NoError(t, err)
	built, err := os.ReadFile(filepath.Join(buildPackageRoot, "manifest.yml"))
	require.NoError(t, err)
	assert.Equal(t, string(source), string(built))
	assert.NoFileExists(t, filepath.Join(buildPackageRoot, "group.yml"))
}

// buildFromRepository builds the package at packageRoot, a path relative to
// this directory, with the repository as root and validation enabled. The
// build directory is a temporary one under the repository's build directory:
// linked files are written through the repository root, so it must be inside
// the repository.
func buildFromRepository(t *testing.T, packageRoot string) (string, error) {
	t.Helper()
	repositoryRoot, err := filepath.Abs("../..")
	require.NoError(t, err)
	packageRoot, err = filepath.Abs(packageRoot)
	require.NoError(t, err)

	repositoryBuildDir := filepath.Join(repositoryRoot, "build")
	require.NoError(t, os.MkdirAll(repositoryBuildDir, 0o755))
	buildDir, err := os.MkdirTemp(repositoryBuildDir, "test-build-groups-")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(buildDir) })

	return BuildPackage(BuildOptions{
		PackageRoot:    packageRoot,
		BuildDir:       buildDir,
		RepositoryRoot: openRoot(t, repositoryRoot),
	})
}

func TestBuildPackageGroups(t *testing.T) {
	const groupDir = "../../test/packages/groups/nginx_grouped"

	assertGroupFiles := func(t *testing.T, buildPackageRoot string) {
		t.Helper()
		for _, name := range []string{"group.yml", "img/group_nginx_grouped.svg"} {
			expected, err := os.ReadFile(filepath.Join(groupDir, name))
			require.NoError(t, err)
			built, err := os.ReadFile(filepath.Join(buildPackageRoot, name))
			require.NoError(t, err)
			assert.Equal(t, string(expected), string(built), name)
		}
	}

	t.Run("member without group in its manifest", func(t *testing.T) {
		packageRoot := filepath.Join(groupDir, "nginx_grouped")
		buildPackageRoot, err := buildFromRepository(t, packageRoot)
		require.NoError(t, err)

		source, err := os.ReadFile(filepath.Join(packageRoot, "manifest.yml"))
		require.NoError(t, err)
		built, err := os.ReadFile(filepath.Join(buildPackageRoot, "manifest.yml"))
		require.NoError(t, err)
		assert.Equal(t, string(insertAfterLine(t, source, "name: ", "group: nginx_grouped")), string(built))
		assertGroupFiles(t, buildPackageRoot)
	})

	t.Run("member with the same group in its manifest", func(t *testing.T) {
		packageRoot := filepath.Join(groupDir, "nginx_grouped_otel")
		buildPackageRoot, err := buildFromRepository(t, packageRoot)
		require.NoError(t, err)

		source, err := os.ReadFile(filepath.Join(packageRoot, "manifest.yml"))
		require.NoError(t, err)
		built, err := os.ReadFile(filepath.Join(buildPackageRoot, "manifest.yml"))
		require.NoError(t, err)
		assert.Equal(t, string(source), string(built))
		assertGroupFiles(t, buildPackageRoot)
	})

	t.Run("package outside a group is built as before", func(t *testing.T) {
		packageRoot := "../../test/packages/parallel/nginx"
		buildPackageRoot, err := buildFromRepository(t, packageRoot)
		require.NoError(t, err)

		source, err := os.ReadFile(filepath.Join(packageRoot, "manifest.yml"))
		require.NoError(t, err)
		built, err := os.ReadFile(filepath.Join(buildPackageRoot, "manifest.yml"))
		require.NoError(t, err)
		assert.Equal(t, string(source), string(built))
		assert.NoFileExists(t, filepath.Join(buildPackageRoot, "group.yml"))
	})

	t.Run("member with a different group fails", func(t *testing.T) {
		conflictingGroupDir, err := filepath.Abs("testdata/groups/conflicting_group")
		require.NoError(t, err)

		_, err = buildFromRepository(t, filepath.Join(conflictingGroupDir, "member"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), conflictingGroupDir)
		assert.Contains(t, err.Error(), `"other"`)
	})
}
