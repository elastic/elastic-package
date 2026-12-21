// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package builder

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/goccy/go-yaml/ast"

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
