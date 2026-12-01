// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package static

import (
	"errors"
	"fmt"
	"sync"

	"github.com/elastic/elastic-package/internal/builder"
	"github.com/elastic/elastic-package/internal/logger"
	"github.com/elastic/elastic-package/internal/packages"
)

// packageBuild builds a package on demand, so the static tests can read the input types
// that composable integration packages only materialise from their required input
// packages at build time. As in other test runners, the package is built in the build
// directory, so it does not depend on a previous build. The package is built at most
// once, and the build is shared by all the testers of a runner.
type packageBuild struct {
	options builder.BuildOptions

	once        sync.Once
	packageRoot string
	err         error
}

// builtPackageRoot returns the root of the built package, building it on the first call.
func (b *packageBuild) builtPackageRoot() (string, error) {
	b.once.Do(func() {
		b.packageRoot, b.err = b.build()
	})
	return b.packageRoot, b.err
}

func (b *packageBuild) build() (string, error) {
	if b.options.RequiredInputsResolver == nil {
		return "", errors.New("required inputs resolver is needed to build the package")
	}

	options := b.options
	options.SkipValidation = true

	logger.Debugf("Building package to resolve its required input packages (path: %s)", options.PackageRoot)
	packageRoot, err := builder.BuildPackage(options)
	if err != nil {
		return "", fmt.Errorf("building package failed: %w", err)
	}
	return packageRoot, nil
}

// isComposableIntegration reports whether the package is an integration that requires
// input packages, whose input types are only resolved when the package is built.
func isComposableIntegration(manifest *packages.PackageManifest) bool {
	return manifest.Type == "integration" && manifest.Requires != nil && len(manifest.Requires.Input) > 0
}
