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
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"

	"github.com/elastic/elastic-package/internal/packages"
	"github.com/elastic/elastic-package/internal/yamledit"
)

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
	docs := doc.AST().Docs
	if len(docs) == 0 || docs[0] == nil || docs[0].Body == nil {
		return nil, errors.New("package manifest is empty")
	}
	root, ok := docs[0].Body.(*ast.MappingNode)
	if !ok {
		return nil, errors.New("package manifest is not a mapping")
	}

	var fields struct {
		Group string `yaml:"group"`
	}
	if err := doc.Parse(&fields); err != nil {
		return nil, fmt.Errorf("parsing package manifest failed: %w", err)
	}
	switch fields.Group {
	case group:
		return manifest, nil
	case "":
	default:
		return nil, fmt.Errorf("package manifest sets group %q, but the package is in the group directory %q", fields.Group, group)
	}

	nameIndex := -1
	for i, kv := range root.Values {
		if kv.Key.String() == "name" {
			nameIndex = i
			break
		}
	}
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
// that already exists in buildRoot is an error, even if it is identical.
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
	for _, icon := range group.Icons {
		if icon.Src == "" {
			return fmt.Errorf("group icon in %q has no src", packages.GroupDefinitionFile)
		}
		name := filepath.FromSlash(strings.TrimPrefix(icon.Src, "/"))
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
