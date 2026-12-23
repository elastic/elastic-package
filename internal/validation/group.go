// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package validation

import (
	"fmt"

	"github.com/elastic/package-spec/v3/code/go/pkg/validator"
)

// ValidateGroupFromPath validates a package group directory. Errors are prefixed
// with the group path, so they are not taken for errors of a member package.
func ValidateGroupFromPath(groupRoot string) error {
	if err := validator.ValidateGroupDirectory(groupRoot); err != nil {
		return fmt.Errorf("package group (path: %s) is not valid: %w", groupRoot, err)
	}
	return nil
}
