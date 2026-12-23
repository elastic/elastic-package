// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package stack

import (
	"net/url"
	"os"
	"strings"

	"github.com/elastic/elastic-package/internal/install"
	"github.com/elastic/elastic-package/internal/profile"
	"github.com/elastic/elastic-package/internal/registry"
)

// packageRegistryProxyToURL returns the package registry URL to be used, considering
// profile settings and application configuration. The priority is given to
// profile settings over application configuration.
func packageRegistryProxyToURL(profile *profile.Profile, appConfig *install.ApplicationConfiguration) string {
	if registryURL := profile.Config(configElasticEPRProxyTo, ""); registryURL != "" {
		return registryURL
	}
	if registryURL := profile.Config(configElasticEPRURL, ""); registryURL != "" {
		return registryURL
	}
	if appConfig != nil {
		if registryURL := appConfig.PackageRegistryBaseURL(); registryURL != "" {
			return registryURL
		}
	}
	return registry.ProductionURL
}

// packageRegistryProxyMode returns the value of EPR_FEATURE_PROXY_MODE for the
// package registry of the stack. It is "false" only if stack.epr.proxy_mode is false.
func packageRegistryProxyMode(profile *profile.Profile) string {
	if profile.Config(configElasticEPRProxyMode, "true") == "false" {
		return "false"
	}
	return "true"
}

// PackageRegistryBaseURL returns the package registry base URL to be used, considering
// profile settings and application configuration. The priority is given to
// profile settings over application configuration.
func PackageRegistryBaseURL(profile *profile.Profile, appConfig *install.ApplicationConfiguration) string {
	if registryURL := profile.Config(configElasticEPRURL, ""); registryURL != "" {
		return registryURL
	}
	if appConfig != nil {
		if registryURL := appConfig.PackageRegistryBaseURL(); registryURL != "" {
			return registryURL
		}
	}
	return registry.ProductionURL
}

// RegistryClientOptions returns TLS options for the registry client so it works
// with the elastic-package stack (same CA as Kibana/ES) or local HTTPS registries.
// Profile may be nil (e.g. in build); then only CACertificateEnv is used for CA.
func RegistryClientOptions(registryBaseURL string, profile *profile.Profile) []registry.ClientOption {
	var opts []registry.ClientOption
	caPath := os.Getenv(CACertificateEnv)
	if caPath == "" && profile != nil {
		caPath, _ = FindCACertificate(profile)
	}
	if caPath != "" {
		if _, err := os.Stat(caPath); err == nil {
			opts = append(opts, registry.CertificateAuthority(caPath))
			return opts
		}
	}
	u, err := url.Parse(registryBaseURL)
	if err != nil {
		return opts
	}
	if u.Scheme == "https" && (strings.ToLower(u.Hostname()) == "localhost" || u.Hostname() == "127.0.0.1") {
		opts = append(opts, registry.TLSSkipVerify())
	}
	return opts
}
