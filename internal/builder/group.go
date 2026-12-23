// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package builder

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"

	"github.com/elastic/elastic-package/internal/packages"
	"github.com/elastic/elastic-package/internal/yamledit"
)

// includeGroup adds the group of the package at packageRoot to its built
// package at buildPackageRoot: it sets the group field of the built manifest
// to the name of the group directory, and copies the group definition file and
// its icons. The group directory is read through a root opened on it inside
// repositoryRoot. Packages that are not in a group are left unchanged.
func includeGroup(repositoryRoot *os.Root, packageRoot, buildPackageRoot string) error {
	groupDir, found, err := packages.FindParentGroup(repositoryRoot.Name(), packageRoot)
	if err != nil {
		return fmt.Errorf("looking for the package group failed: %w", err)
	}
	if !found {
		return nil
	}
	if err := includeGroupFrom(repositoryRoot, groupDir, buildPackageRoot); err != nil {
		return fmt.Errorf("including group (path: %s) failed: %w", groupDir, err)
	}
	return nil
}

func includeGroupFrom(repositoryRoot *os.Root, groupDir, buildPackageRoot string) error {
	relGroupDir, err := filepath.Rel(repositoryRoot.Name(), groupDir)
	if err != nil {
		return fmt.Errorf("group directory is not in the repository: %w", err)
	}
	groupRoot, err := repositoryRoot.OpenRoot(relGroupDir)
	if err != nil {
		return fmt.Errorf("opening group directory failed: %w", err)
	}
	defer groupRoot.Close()

	buildRoot, err := os.OpenRoot(buildPackageRoot)
	if err != nil {
		return fmt.Errorf("opening built package failed: %w", err)
	}
	defer buildRoot.Close()

	manifest, err := buildRoot.ReadFile(packages.PackageManifestFile)
	if err != nil {
		return fmt.Errorf("reading built package manifest failed: %w", err)
	}
	updated, err := setManifestGroup(manifest, filepath.Base(groupDir))
	if err != nil {
		return err
	}
	if !bytes.Equal(updated, manifest) {
		if err := buildRoot.WriteFile(packages.PackageManifestFile, updated, 0o644); err != nil {
			return fmt.Errorf("writing built package manifest failed: %w", err)
		}
	}

	return copyGroupFiles(groupRoot, buildRoot)
}

// setManifestGroup returns the package manifest with its group field set to
// group, added right after the name field. A manifest that already sets the
// same group is returned unchanged, and one that sets a different group is an
// error. The group name itself is not validated here: package-spec validates
// the built manifest.
func setManifestGroup(manifest []byte, group string) ([]byte, error) {
	doc, err := yamledit.NewDocumentBytes(manifest)
	if err != nil {
		return nil, fmt.Errorf("parsing package manifest failed: %w", err)
	}
	root, err := doc.GetMappingNode("$")
	if err != nil {
		return nil, fmt.Errorf("package manifest is empty or not a mapping: %w", err)
	}

	var fields struct {
		Group string `yaml:"group"`
	}
	if err := doc.Parse(&fields); err != nil {
		return nil, fmt.Errorf("parsing package manifest failed: %w", err)
	}
	if fields.Group == group {
		return manifest, nil
	}
	if fields.Group != "" {
		return nil, fmt.Errorf("package manifest sets group %q, but the package is in the group directory %q", fields.Group, group)
	}

	// Compare the key value: the key string keeps the quotes of a quoted key.
	nameIndex := slices.IndexFunc(root.Values, func(kv *ast.MappingValueNode) bool {
		key, ok := kv.Key.(*ast.StringNode)
		return ok && key.Value == "name"
	})
	if nameIndex < 0 {
		return nil, errors.New("package manifest has no name field")
	}

	if _, err := doc.SetKeyValue("$", "group", group, nameIndex+1); err != nil {
		return nil, fmt.Errorf("setting group in package manifest failed: %w", err)
	}

	var buf bytes.Buffer
	if _, err := doc.Write(&buf); err != nil {
		return nil, fmt.Errorf("writing package manifest failed: %w", err)
	}
	return buf.Bytes(), nil
}

// copyGroupFiles copies the group definition file and the icons it declares
// from groupRoot into buildRoot, at the same paths. Files are read through
// groupRoot, so paths and symlinks resolving outside the group fail. A file
// that already exists in buildRoot is an error, even if it is identical, and so
// is an icon path listed more than once.
func copyGroupFiles(groupRoot, buildRoot *os.Root) error {
	definition, err := groupRoot.ReadFile(packages.GroupDefinitionFile)
	if err != nil {
		return fmt.Errorf("reading %q failed: %w", packages.GroupDefinitionFile, err)
	}
	var group struct {
		Icons []struct {
			Src string `yaml:"src"`
		} `yaml:"icons"`
	}
	if err := yaml.Unmarshal(definition, &group); err != nil {
		return fmt.Errorf("parsing %q failed: %w", packages.GroupDefinitionFile, err)
	}

	if err := writeNewFile(buildRoot, packages.GroupDefinitionFile, definition); err != nil {
		return fmt.Errorf("copying %q failed: %w", packages.GroupDefinitionFile, err)
	}
	copied := make(map[string]bool, len(group.Icons))
	for _, icon := range group.Icons {
		if icon.Src == "" {
			return fmt.Errorf("group icon in %q has no src", packages.GroupDefinitionFile)
		}
		name := filepath.FromSlash(strings.TrimPrefix(icon.Src, "/"))
		// Reported here, as writeNewFile would blame a package file instead.
		if copied[name] {
			return fmt.Errorf("group icon %q is listed more than once in %q", icon.Src, packages.GroupDefinitionFile)
		}
		copied[name] = true
		content, err := groupRoot.ReadFile(name)
		if err != nil {
			return fmt.Errorf("copying group icon %q failed: %w", icon.Src, err)
		}
		if err := writeNewFile(buildRoot, name, content); err != nil {
			return fmt.Errorf("copying group icon %q failed: %w", icon.Src, err)
		}
	}
	return nil
}

// writeNewFile writes content to name in root, creating its parent
// directories. It fails if name already exists.
func writeNewFile(root *os.Root, name string, content []byte) error {
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return fmt.Errorf("creating directory failed: %w", err)
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("file %q already exists in the package, group files must not overwrite package files (rename the group file)", filepath.ToSlash(name))
	}
	if err != nil {
		return err
	}
	// Close is not deferred: its error can report a failed write and must be
	// returned, not dropped.
	if _, err := f.Write(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
