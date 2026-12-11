// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package stack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/elastic/go-resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/elastic/elastic-package/internal/configuration/locations"
	"github.com/elastic/elastic-package/internal/install"
	"github.com/elastic/elastic-package/internal/profile"
	"github.com/elastic/elastic-package/internal/registry"
)

func TestApplyResourcesWithCustomGeoipDir(t *testing.T) {
	const expectedGeoipPath = "/some/path/ingest-geoip"
	const profileName = "custom_geoip"

	elasticPackagePath := t.TempDir()
	profilesPath := filepath.Join(elasticPackagePath, "profiles")

	t.Setenv("ELASTIC_PACKAGE_DATA_HOME", elasticPackagePath)

	// Create profile.
	err := profile.CreateProfile(profile.Options{
		ProfilesDirPath: profilesPath,
		Name:            profileName,
	})
	require.NoError(t, err)

	// Write configuration to the profile.
	configPath := filepath.Join(profilesPath, profileName, profile.PackageProfileConfigFile)
	config := fmt.Sprintf("stack.geoip_dir: %q", expectedGeoipPath)
	err = os.WriteFile(configPath, []byte(config), 0644)
	require.NoError(t, err)

	p, err := profile.LoadProfile(profileName)
	require.NoError(t, err)
	t.Logf("Profile name: %s, path: %s", p.ProfileName, p.ProfilePath)

	// Smoke test to check that we are actually loading the profile we want and it has the setting.
	v := p.Config("stack.geoip_dir", "")
	require.Equal(t, expectedGeoipPath, v)

	// Now, apply resources and check that the variable has been used.
	stackVersion := "8.6.1"

	appConfig, err := install.Configuration()
	require.NoError(t, err)

	err = applyResources(p, appConfig, stackVersion, stackVersion)
	require.NoError(t, err)

	d, err := os.ReadFile(p.Path(ProfileStackPath, ComposeFile))
	require.NoError(t, err)

	var composeFile struct {
		Services struct {
			Elasticsearch struct {
				Volumes []string `yaml:"volumes"`
			} `yaml:"elasticsearch"`
		} `yaml:"services"`
	}
	err = yaml.Unmarshal(d, &composeFile)
	require.NoError(t, err)

	volumes := composeFile.Services.Elasticsearch.Volumes
	expectedVolume := fmt.Sprintf("%s:/usr/share/elasticsearch/config/ingest-geoip", expectedGeoipPath)
	assert.Contains(t, volumes, expectedVolume)
}

func TestApplyResourcesWithPackageRegistryConfigurations(t *testing.T) {
	cases := []struct {
		name                  string
		profileData           string
		configData            string
		expectedEPRProfile    string
		expectedEPRConfig     string
		expectedEPRDockerfile string
	}{
		{
			name:                  "default package registry URL",
			profileData:           "",
			configData:            "",
			expectedEPRProfile:    "",
			expectedEPRConfig:     registry.ProductionURL,
			expectedEPRDockerfile: registry.ProductionURL,
		},
		{
			name: "define package registry URL in profile proxy to",
			profileData: `
stack.epr.proxy_to: "https://localhost"
`,
			configData:            "",
			expectedEPRProfile:    "https://localhost",
			expectedEPRConfig:     registry.ProductionURL,
			expectedEPRDockerfile: "https://localhost",
		},
		{
			name: "define package registry URL in profile base_url",
			profileData: `
stack.epr.base_url: "https://default.com"
`,
			configData:            "",
			expectedEPRProfile:    "https://default.com",
			expectedEPRConfig:     registry.ProductionURL,
			expectedEPRDockerfile: "https://default.com",
		},
		{
			name: "define package registry URL in profile proxy to and base_url",
			profileData: `
stack.epr.proxy_to: "https://localhost"
stack.epr.base_url: "https://default.com"
`,
			configData:            "",
			expectedEPRProfile:    "https://localhost",
			expectedEPRConfig:     registry.ProductionURL,
			expectedEPRDockerfile: "https://localhost",
		},
		{
			name:        "define package registry URL in config",
			profileData: "",
			configData: `
package_registry:
  base_url: "https://default.com"
`,
			expectedEPRProfile:    "",
			expectedEPRConfig:     "https://default.com",
			expectedEPRDockerfile: "https://default.com",
		},
		{
			name: "define package registry URL both in profile proxy to and config",
			profileData: `
stack.epr.proxy_to: "https://localhost"
`,
			configData: `
package_registry:
  base_url: "https://default.com"
`,
			expectedEPRProfile:    "https://localhost",
			expectedEPRConfig:     "https://default.com",
			expectedEPRDockerfile: "https://localhost",
		},
		{
			name: "define package registry URL both in profile base_url to and config",
			profileData: `
stack.epr.base_url: "https://localhost:8081"
`,
			configData: `
package_registry:
  base_url: "https://default.com"
`,
			expectedEPRProfile:    "https://localhost:8081",
			expectedEPRConfig:     "https://default.com",
			expectedEPRDockerfile: "https://localhost:8081",
		},
		{
			name: "define package registry URL both in profile proxy and base_url to and config",
			profileData: `
stack.epr.proxy_to: "https://localhost"
stack.epr.base_url: "https://localhost:8081"
`,
			configData: `
package_registry:
  base_url: "https://default.com"
`,
			expectedEPRProfile:    "https://localhost",
			expectedEPRConfig:     "https://default.com",
			expectedEPRDockerfile: "https://localhost",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const profileName = "custom_package_registry"

			elasticPackagePath := t.TempDir()
			profilesPath := filepath.Join(elasticPackagePath, "profiles")

			t.Setenv("ELASTIC_PACKAGE_DATA_HOME", elasticPackagePath)

			// Create profile.
			err := profile.CreateProfile(profile.Options{
				ProfilesDirPath: profilesPath,
				Name:            profileName,
			})
			require.NoError(t, err)

			if tc.profileData != "" {
				// Write configuration to the profile.
				configPath := filepath.Join(profilesPath, profileName, profile.PackageProfileConfigFile)
				err = os.WriteFile(configPath, []byte(tc.profileData), 0644)
				require.NoError(t, err)
			}

			p, err := profile.LoadProfile(profileName)
			require.NoError(t, err)
			t.Logf("Profile name: %s, path: %s", p.ProfileName, p.ProfilePath)

			actualProfileRegistryURL := p.Config(configElasticEPRProxyTo, p.Config(configElasticEPRURL, ""))
			assert.Equal(t, tc.expectedEPRProfile, actualProfileRegistryURL)

			configPath, err := locations.NewLocationManager()
			require.NoError(t, err)

			if tc.configData != "" {
				configFilePath := filepath.Join(configPath.RootDir(), "config.yml")

				err = os.WriteFile(configFilePath, []byte(tc.configData), 0644)
				require.NoError(t, err)
			}

			config, err := install.Configuration()
			require.NoError(t, err)
			assert.Equal(t, tc.expectedEPRConfig, config.PackageRegistryBaseURL())
			t.Logf("EPR base URL: %s", config.PackageRegistryBaseURL())

			// Now, apply resources and check that the variable has been used.
			stackVersion := "8.6.1"
			err = applyResources(p, config, stackVersion, stackVersion)
			require.NoError(t, err)

			d, err := os.ReadFile(p.Path(ProfileStackPath, DockerfilePackageRegistryFile))
			require.NoError(t, err)

			assert.Contains(t, string(d), fmt.Sprintf("ENV EPR_PROXY_TO=%s", tc.expectedEPRDockerfile))

		})
	}
}

func TestKibanaConfigWorkflowAssets(t *testing.T) {
	cases := []struct {
		name         string
		profileData  string
		version      string
		expectEnable bool
	}{
		{name: "enabled on 9.7", profileData: "stack.fleet_workflow_assets_enabled: true\n", version: "9.7.0", expectEnable: true},
		{name: "enabled on 9.7 snapshot", profileData: "stack.fleet_workflow_assets_enabled: true\n", version: "9.7.0-SNAPSHOT", expectEnable: true},
		{name: "enabled on older stack", profileData: "stack.fleet_workflow_assets_enabled: true\n", version: "9.6.0"},
		{name: "default on 9.7", version: "9.7.0"},
		{name: "disabled on 9.7", profileData: "stack.fleet_workflow_assets_enabled: false\n", version: "9.7.0"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ELASTIC_PACKAGE_DATA_HOME", t.TempDir())

			p := createTestProfile(t)
			if tc.profileData != "" {
				configPath := filepath.Join(p.ProfilePath, profile.PackageProfileConfigFile)
				require.NoError(t, os.WriteFile(configPath, []byte(tc.profileData), 0644))
				var err error
				p, err = profile.LoadProfileFrom(filepath.Dir(p.ProfilePath), p.ProfileName)
				require.NoError(t, err)
			}

			config, err := install.Configuration()
			require.NoError(t, err)
			require.NoError(t, applyResources(p, config, tc.version, tc.version))

			d, err := os.ReadFile(p.Path(ProfileStackPath, KibanaConfigFile))
			require.NoError(t, err)

			setting := "feature_flags.overrides.fleet.enableWorkflowAssets: true"
			if tc.expectEnable {
				assert.Contains(t, string(d), setting)
			} else {
				assert.NotContains(t, string(d), setting)
			}
		})
	}
}

func TestSemverLessThan(t *testing.T) {
	b, err := semverLessThan("8.9.0", "8.10.0-SNAPSHOT")
	require.NoError(t, err)
	assert.True(t, b)

	b, err = semverLessThan("8.10.0-SNAPSHOT", "8.10.0")
	require.NoError(t, err)
	assert.True(t, b)
}

func TestIndent(t *testing.T) {
	s := indent(`-----BEGIN CERTIFICATE-----
MIIByDCCAW+gAwIBAgIRAKZ7t5czbExcLrfZnBchSzUwCgYIKoZIzj0EAwIwHTEb
MBkGA1UEAxMSZWxhc3RpYy1wYWNrYWdlIENBMB4XDTI0MDIxMzA5MjM0M1oXDTI2
MDQyMzA5MjM0M1owGDEWMBQGA1UEAxMNZWxhc3RpYy1hZ2VudDBZMBMGByqGSM49
AgEGCCqGSM49AwEHA0IABBv3HqeW3NWIfp408trMNvBiSIHv4Dahc+os52yXN5/b
ho1G3WGLj0WYErCzJbB4He18pCV4c0/33o/lEYW3JjijgZQwgZEwDgYDVR0PAQH/
BAQDAgWgMBMGA1UdJQQMMAoGCCsGAQUFBwMCMAwGA1UdEwEB/wQCMAAwHwYDVR0j
BBgwFoAUw0L8p+5q7uZycR3T7xj5pyWOIU8wOwYDVR0RBDQwMoIJbG9jYWxob3N0
gg1lbGFzdGljLWFnZW50hwR/AAABhxAAAAAAAAAAAAAAAAAAAAABMAoGCCqGSM49
BAMCA0cAMEQCIFukH6qlkBvHkZAccsFZZtX4vHQ7foeNTQhursBMmynOAiA0wwwQ
vvG/LwXVsGCXgSJahuOLkBPOaX2N+oDdYt267A==
-----END CERTIFICATE-----`, "        ")

	exp :=
		`-----BEGIN CERTIFICATE-----
        MIIByDCCAW+gAwIBAgIRAKZ7t5czbExcLrfZnBchSzUwCgYIKoZIzj0EAwIwHTEb
        MBkGA1UEAxMSZWxhc3RpYy1wYWNrYWdlIENBMB4XDTI0MDIxMzA5MjM0M1oXDTI2
        MDQyMzA5MjM0M1owGDEWMBQGA1UEAxMNZWxhc3RpYy1hZ2VudDBZMBMGByqGSM49
        AgEGCCqGSM49AwEHA0IABBv3HqeW3NWIfp408trMNvBiSIHv4Dahc+os52yXN5/b
        ho1G3WGLj0WYErCzJbB4He18pCV4c0/33o/lEYW3JjijgZQwgZEwDgYDVR0PAQH/
        BAQDAgWgMBMGA1UdJQQMMAoGCCsGAQUFBwMCMAwGA1UdEwEB/wQCMAAwHwYDVR0j
        BBgwFoAUw0L8p+5q7uZycR3T7xj5pyWOIU8wOwYDVR0RBDQwMoIJbG9jYWxob3N0
        gg1lbGFzdGljLWFnZW50hwR/AAABhxAAAAAAAAAAAAAAAAAAAAABMAoGCCqGSM49
        BAMCA0cAMEQCIFukH6qlkBvHkZAccsFZZtX4vHQ7foeNTQhursBMmynOAiA0wwwQ
        vvG/LwXVsGCXgSJahuOLkBPOaX2N+oDdYt267A==
        -----END CERTIFICATE-----`

	assert.Equal(t, exp, s)

	s = indent("\n", "        ")
	exp = "\n        "
	assert.Equal(t, exp, s)
}

func TestFileContentAppender(t *testing.T) {
	fcString := func(s string) resource.FileContent {
		return func(_ resource.Context, w io.Writer) error {
			_, err := io.WriteString(w, s)
			return err
		}
	}
	fcError := func(msg string) resource.FileContent {
		return func(_ resource.Context, w io.Writer) error {
			return errors.New(msg)
		}
	}

	cases := []struct {
		name       string
		sources    []resource.FileContent
		facters    resource.StaticFacter
		wantOutput string
		wantErr    string
	}{
		{
			name:       "no sources",
			wantOutput: "",
		},
		{
			name:       "single source",
			sources:    []resource.FileContent{fcString("hello")},
			wantOutput: "hello",
		},
		{
			name:       "multiple sources concatenated in order",
			sources:    []resource.FileContent{fcString("foo"), fcString("bar"), fcString("baz")},
			wantOutput: "foobarbaz",
		},
		{
			name:       "stops on first error",
			sources:    []resource.FileContent{fcString("first"), fcError("boom"), fcString("never reached")},
			wantOutput: "first",
			wantErr:    "boom",
		},
		{
			name:    "context passed through to each source",
			facters: resource.StaticFacter{"key": "value"},
			sources: []resource.FileContent{
				func(c resource.Context, w io.Writer) error {
					v, _ := c.Fact("key")
					_, err := io.WriteString(w, v)
					return err
				},
			},
			wantOutput: "value",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manager := resource.NewManager()
			if tc.facters != nil {
				manager.AddFacter(tc.facters)
			}
			ctx := manager.Context(context.Background())

			var buf bytes.Buffer
			err := fileContentAppender(tc.sources...)(ctx, &buf)

			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Equal(t, tc.wantErr, err.Error())
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantOutput, buf.String())
		})
	}
}

func TestApplyResourcesPackageRegistryProxyMode(t *testing.T) {
	cases := []struct {
		name        string
		profileData string
		expected    string
	}{
		{name: "default", expected: "ENV EPR_FEATURE_PROXY_MODE=true"},
		{name: "disabled", profileData: "stack.epr.proxy_mode: false\n", expected: "ENV EPR_FEATURE_PROXY_MODE=false"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const profileName = "proxy_mode"

			elasticPackagePath := t.TempDir()
			profilesPath := filepath.Join(elasticPackagePath, "profiles")
			t.Setenv("ELASTIC_PACKAGE_DATA_HOME", elasticPackagePath)

			require.NoError(t, profile.CreateProfile(profile.Options{ProfilesDirPath: profilesPath, Name: profileName}))
			if tc.profileData != "" {
				configPath := filepath.Join(profilesPath, profileName, profile.PackageProfileConfigFile)
				require.NoError(t, os.WriteFile(configPath, []byte(tc.profileData), 0644))
			}
			p, err := profile.LoadProfile(profileName)
			require.NoError(t, err)

			config, err := install.Configuration()
			require.NoError(t, err)
			require.NoError(t, applyResources(p, config, "9.5.6", "9.5.6"))

			d, err := os.ReadFile(p.Path(ProfileStackPath, DockerfilePackageRegistryFile))
			require.NoError(t, err)
			assert.Contains(t, string(d), tc.expected)
		})
	}
}

func TestApplyResourcesPackageRegistryBaseImage(t *testing.T) {
	cases := []struct {
		name     string
		envValue string
		expected string
	}{
		{name: "default", expected: "FROM " + PackageRegistryBaseImage},
		{name: "override", envValue: "mirror.example/package-registry/package-registry:v1.41.2", expected: "FROM mirror.example/package-registry/package-registry:v1.41.2"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const profileName = "registry_image"

			elasticPackagePath := t.TempDir()
			profilesPath := filepath.Join(elasticPackagePath, "profiles")
			t.Setenv("ELASTIC_PACKAGE_DATA_HOME", elasticPackagePath)
			t.Setenv("PACKAGE_REGISTRY_IMAGE_REF_OVERRIDE", tc.envValue)

			require.NoError(t, profile.CreateProfile(profile.Options{ProfilesDirPath: profilesPath, Name: profileName}))
			p, err := profile.LoadProfile(profileName)
			require.NoError(t, err)

			config, err := install.Configuration()
			require.NoError(t, err)
			require.NoError(t, applyResources(p, config, "9.5.6", "9.5.6"))

			d, err := os.ReadFile(p.Path(ProfileStackPath, DockerfilePackageRegistryFile))
			require.NoError(t, err)
			assert.Contains(t, string(d), tc.expected)
		})
	}
}
