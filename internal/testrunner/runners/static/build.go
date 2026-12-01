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
		// BuildPackage silently skips the resolution of the required input packages
		// without a resolver, leaving the input types unresolved.
		if b.options.RequiredInputsResolver == nil {
			b.err = errors.New("required inputs resolver is needed to build the package")
			return
		}
		logger.Debugf("Building package to resolve its required input packages (path: %s)", b.options.PackageRoot)
		b.packageRoot, b.err = builder.BuildPackage(b.options)
		if b.err != nil {
			b.err = fmt.Errorf("building package failed: %w", b.err)
		}
	})
	return b.packageRoot, b.err
}
