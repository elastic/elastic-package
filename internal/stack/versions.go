// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package stack

import "github.com/elastic/elastic-package/internal/install"

const (
	// PackageRegistryBaseImage is the base Docker image of the Elastic Package Registry.
	PackageRegistryBaseImage = "docker.elastic.co/package-registry/package-registry:v1.41.2"
)

// packageRegistryBaseImage returns the overridden base image of the package
// registry for the stack version, or PackageRegistryBaseImage.
func packageRegistryBaseImage(appConfig *install.ApplicationConfiguration, stackVersion string) string {
	if ref := appConfig.PackageRegistryImageRef(stackVersion); ref != "" {
		return ref
	}
	return PackageRegistryBaseImage
}
