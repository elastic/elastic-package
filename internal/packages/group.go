// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package packages

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// GroupDefinitionFile is the name of the file defining a group of packages.
// It lives in the group directory, next to the directories of its member packages.
const GroupDefinitionFile = "group.yml"

// FindParentGroup returns the root of the group the package at packageRoot
// belongs to. Only the direct parent of packageRoot is checked: it is the group
// root when it is a group directory (see IsGroupDirectory) inside
// repositoryRoot, or repositoryRoot itself. The returned group root is an
// absolute path.
func FindParentGroup(repositoryRoot, packageRoot string) (string, bool, error) {
	absRepositoryRoot, err := filepath.Abs(repositoryRoot)
	if err != nil {
		return "", false, fmt.Errorf("resolving absolute path of %q failed: %w", repositoryRoot, err)
	}
	absPackageRoot, err := filepath.Abs(packageRoot)
	if err != nil {
		return "", false, fmt.Errorf("resolving absolute path of %q failed: %w", packageRoot, err)
	}

	// A group directory outside the repository is not the group of its packages,
	// as for a package at the root of the repository.
	parent := filepath.Dir(absPackageRoot)
	rel, err := filepath.Rel(absRepositoryRoot, parent)
	if err != nil {
		return "", false, fmt.Errorf("locating %q in the repository failed: %w", parent, err)
	}
	if !filepath.IsLocal(rel) {
		return "", false, nil
	}

	isGroup, err := IsGroupDirectory(parent)
	if err != nil {
		return "", false, err
	}
	if !isGroup {
		return "", false, nil
	}
	return parent, true, nil
}

// IsGroupDirectory reports whether dir is the root of a group of packages: it
// contains a group definition file and no package manifest.
func IsGroupDirectory(dir string) (bool, error) {
	hasGroupDefinition, err := isFile(filepath.Join(dir, GroupDefinitionFile))
	if err != nil || !hasGroupDefinition {
		return false, err
	}

	hasPackageManifest, err := isFile(filepath.Join(dir, PackageManifestFile))
	if err != nil {
		return false, err
	}
	return !hasPackageManifest, nil
}

// isFile reports whether path exists and is not a directory, following
// symlinks, as FindPackageRootFrom does for package manifests. A path that
// does not exist is not an error.
func isFile(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking file %q failed: %w", path, err)
	}
	return !info.IsDir(), nil
}
