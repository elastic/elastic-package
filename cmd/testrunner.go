// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/elastic/elastic-package/internal/cobraext"
	"github.com/elastic/elastic-package/internal/common"
	"github.com/elastic/elastic-package/internal/environment"
	"github.com/elastic/elastic-package/internal/files"
	"github.com/elastic/elastic-package/internal/install"
	"github.com/elastic/elastic-package/internal/logger"
	"github.com/elastic/elastic-package/internal/packages"
	"github.com/elastic/elastic-package/internal/registry"
	"github.com/elastic/elastic-package/internal/requiredinputs"
	"github.com/elastic/elastic-package/internal/signal"
	"github.com/elastic/elastic-package/internal/stack"
	"github.com/elastic/elastic-package/internal/testrunner"
	"github.com/elastic/elastic-package/internal/testrunner/reporters/formats"
	"github.com/elastic/elastic-package/internal/testrunner/reporters/outputs"
	"github.com/elastic/elastic-package/internal/testrunner/runners/asset"
	"github.com/elastic/elastic-package/internal/testrunner/runners/pipeline"
	"github.com/elastic/elastic-package/internal/testrunner/runners/policy"
	"github.com/elastic/elastic-package/internal/testrunner/runners/static"
	"github.com/elastic/elastic-package/internal/testrunner/runners/system"
	"github.com/elastic/elastic-package/internal/testrunner/script"
	"github.com/elastic/elastic-package/internal/version"
)

// systemTestSetupReattemptsEnvVar allows setting the number of setup
// re-attempts of system tests without the --setup-reattempts flag, so it can
// be enabled in CI without changing the scripts. The flag takes precedence.
var systemTestSetupReattemptsEnvVar = environment.WithElasticPackagePrefix("TEST_SETUP_REATTEMPTS")

// maxSetupReattempts is the maximum number of setup re-attempts of a system test.
const maxSetupReattempts = 5

const testLongDescription = `Use this command to run tests on a package. Currently, the following types of tests are available:

#### Asset Loading Tests
These tests ensure that all the Elasticsearch and Kibana assets defined by your package get loaded up as expected.

For details on how to run asset loading tests for a package, see the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/asset_testing.md).

#### Pipeline Tests
These tests allow you to exercise any Ingest Node Pipelines defined by your packages.

For details on how to configure pipeline test for a package, review the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/pipeline_testing.md).

#### Static Tests
These tests allow you to verify if all static resources of the package are valid, e.g. if all fields of the sample_event.json are documented.

For details on how to run static tests for a package, see the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/static_testing.md).

#### System Tests
These tests allow you to test a package's ability to ingest data end-to-end.

For details on how to configure and run system tests, review the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/system_testing.md).

Note: the service used by the tests is the one named as the package in its manifest, not as its folder (previous versions used the folder name). Packages whose folder and manifest names differ may need to define the "service" setting in their tests.

#### Script Tests
These tests allow you to run scripted testing to exercise specific behaviors in a package.

For details on how to configure and run script tests, review the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/script_testing.md).

#### Policy Tests
These tests allow you to test different configuration options and the policies they generate, without needing to run a full scenario.

For details on how to configure and run policy tests, review the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/policy_testing.md).`

const testSystemLongDescription = `Run system tests for the package.

The service used by the tests is the one defined in the docker-compose file with the same name as the package in its manifest (not the name of its folder). Use the "service" setting in the test configuration to use a service with a different name. For details, see the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/system_testing.md).

Note: previous versions used the name of the package folder. Packages whose folder and manifest names differ need to define the "service" setting in their tests, or to rename the service in the docker-compose file.`

func setupTestCommand() *cobraext.Command {
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Run test suite for the package",
		Long:  testLongDescription,
		RunE: func(parent *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unsupported test type: %s", args[0])
			}
			return cobraext.ComposeCommandsParentContext(parent, args, parent.Commands()...)
		},
	}

	cmd.PersistentFlags().StringP(cobraext.ReportFormatFlagName, "", string(formats.ReportFormatHuman), cobraext.ReportFormatFlagDescription)
	cmd.PersistentFlags().StringP(cobraext.ReportOutputFlagName, "", string(outputs.ReportOutputSTDOUT), cobraext.ReportOutputFlagDescription)
	cmd.PersistentFlags().BoolP(cobraext.TestCoverageFlagName, "", false, cobraext.TestCoverageFlagDescription)
	cmd.PersistentFlags().StringP(cobraext.TestCoverageFormatFlagName, "", "cobertura", fmt.Sprintf(cobraext.TestCoverageFormatFlagDescription, strings.Join(testrunner.CoverageFormatsList(), ",")))
	cmd.PersistentFlags().StringP(cobraext.ProfileFlagName, "p", "", fmt.Sprintf(cobraext.ProfileFlagDescription, install.ProfileNameEnvVar))

	// Just used in pipeline and system tests
	// Keep it here for backwards compatibility
	cmd.PersistentFlags().DurationP(cobraext.DeferCleanupFlagName, "", 0, cobraext.DeferCleanupFlagDescription)

	assetCmd := getTestRunnerAssetCommand()
	cmd.AddCommand(assetCmd)

	staticCmd := getTestRunnerStaticCommand()
	cmd.AddCommand(staticCmd)

	pipelineCmd := getTestRunnerPipelineCommand()
	cmd.AddCommand(pipelineCmd)

	systemCmd := getTestRunnerSystemCommand()
	cmd.AddCommand(systemCmd)

	scriptCmd := getTestRunnerScriptCommand()
	cmd.AddCommand(scriptCmd)

	policyCmd := getTestRunnerPolicyCommand()
	cmd.AddCommand(policyCmd)

	return cobraext.NewCommand(cmd, cobraext.ContextPackage)
}

func getTestRunnerAssetCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "asset",
		Short: "Run asset tests",
		Long:  "Run asset loading tests for the package.",
		Args:  cobra.NoArgs,
		RunE:  testRunnerAssetCommandAction,
	}

	return cmd
}

func testRunnerAssetCommandAction(cmd *cobra.Command, args []string) error {
	cmd.Printf("Run asset tests for the package\n")
	testType := testrunner.TestType("asset")

	profile, err := cobraext.GetProfileFlag(cmd)
	if err != nil {
		return err
	}

	reportFormat, err := cmd.Flags().GetString(cobraext.ReportFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportFormatFlagName)
	}

	reportOutput, err := cmd.Flags().GetString(cobraext.ReportOutputFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportOutputFlagName)
	}

	testCoverage, err := cmd.Flags().GetBool(cobraext.TestCoverageFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFlagName)
	}

	testCoverageFormat, err := cmd.Flags().GetString(cobraext.TestCoverageFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFormatFlagName)
	}

	if !slices.Contains(testrunner.CoverageFormatsList(), testCoverageFormat) {
		return cobraext.FlagParsingError(fmt.Errorf("coverage format not available: %s", testCoverageFormat), cobraext.TestCoverageFormatFlagName)
	}

	packageRoot, err := packages.FindPackageRoot()
	if err != nil {
		return fmt.Errorf("locating package root failed: %w", err)
	}

	repositoryRoot, err := files.FindRepositoryRoot()
	if err != nil {
		return fmt.Errorf("locating repository root failed: %w", err)
	}
	defer repositoryRoot.Close()

	manifest, err := packages.ReadPackageManifestFromPackageRoot(packageRoot)
	if err != nil {
		return fmt.Errorf("reading package manifest failed (path: %s): %w", packageRoot, err)
	}

	ctx, stop := signal.Enable(cmd.Context(), logger.Info)
	defer stop()

	kibanaClient, err := stack.NewKibanaClientFromProfile(profile)
	if err != nil {
		return fmt.Errorf("can't create Kibana client: %w", err)
	}

	globalTestConfig, err := testrunner.ReadGlobalTestConfig(packageRoot)
	if err != nil {
		return fmt.Errorf("failed to read global config: %w", err)
	}

	stackVersion, err := kibanaClient.Version()
	if err != nil {
		return fmt.Errorf("fetching stack version failed: %w", err)
	}

	appConfig, err := install.Configuration()
	if err != nil {
		return fmt.Errorf("can't load configuration: %w", err)
	}

	baseURL := stack.PackageRegistryBaseURL(profile, appConfig)
	eprClient, err := registry.NewClient(baseURL, stack.RegistryClientOptions(baseURL, profile)...)
	if err != nil {
		return fmt.Errorf("failed to create package registry client: %w", err)
	}
	assetOverrides, err := globalTestConfig.Asset.RequiresSourceOverrides(packageRoot)
	if err != nil {
		return fmt.Errorf("failed to resolve requires source overrides: %w", err)
	}
	requiredInputsResolver := requiredinputs.NewRequiredInputsResolver(
		eprClient,
		requiredinputs.WithSourceOverrides(assetOverrides),
	)

	logger.Info(version.Version())
	logger.Infof("elastic-stack: %s\n", stackVersion.Version())
	runner := asset.NewAssetTestRunner(asset.AssetTestRunnerOptions{
		PackageRoot:            packageRoot,
		KibanaClient:           kibanaClient,
		GlobalTestConfig:       globalTestConfig.Asset,
		WithCoverage:           testCoverage,
		CoverageType:           testCoverageFormat,
		RepositoryRoot:         repositoryRoot,
		SchemaURLs:             appConfig.SchemaURLs(),
		RequiredInputsResolver: requiredInputsResolver,
	})

	results, err := testrunner.RunSuite(ctx, runner)
	if err != nil {
		return fmt.Errorf("error running package %s tests: %w", testType, err)
	}

	return processResults(results, testType, reportFormat, reportOutput, packageRoot, manifest.Name, manifest.Type, testCoverageFormat, testCoverage)
}

func getTestRunnerStaticCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "static",
		Short: "Run static tests",
		Long:  "Run static files tests for the package.",
		Args:  cobra.NoArgs,
		RunE:  testRunnerStaticCommandAction,
	}

	cmd.Flags().BoolP(cobraext.FailOnMissingFlagName, "m", false, cobraext.FailOnMissingFlagDescription)
	cmd.Flags().StringSliceP(cobraext.DataStreamsFlagName, "d", nil, cobraext.DataStreamsFlagDescription)

	return cmd
}

func testRunnerStaticCommandAction(cmd *cobra.Command, args []string) error {
	cmd.Printf("Run static tests for the package\n")
	testType := testrunner.TestType("static")

	profile, err := cobraext.GetProfileFlag(cmd)
	if err != nil {
		return err
	}

	failOnMissing, err := cmd.Flags().GetBool(cobraext.FailOnMissingFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.FailOnMissingFlagName)
	}

	reportFormat, err := cmd.Flags().GetString(cobraext.ReportFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportFormatFlagName)
	}

	reportOutput, err := cmd.Flags().GetString(cobraext.ReportOutputFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportOutputFlagName)
	}

	testCoverage, err := cmd.Flags().GetBool(cobraext.TestCoverageFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFlagName)
	}

	testCoverageFormat, err := cmd.Flags().GetString(cobraext.TestCoverageFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFormatFlagName)
	}

	if !slices.Contains(testrunner.CoverageFormatsList(), testCoverageFormat) {
		return cobraext.FlagParsingError(fmt.Errorf("coverage format not available: %s", testCoverageFormat), cobraext.TestCoverageFormatFlagName)
	}

	packageRoot, err := packages.FindPackageRoot()
	if err != nil {
		return fmt.Errorf("locating package root failed: %w", err)
	}

	manifest, err := packages.ReadPackageManifestFromPackageRoot(packageRoot)
	if err != nil {
		return fmt.Errorf("reading package manifest failed (path: %s): %w", packageRoot, err)
	}

	dataStreams, err := getDataStreamsFlag(cmd, packageRoot)
	if err != nil {
		return err
	}

	ctx, stop := signal.Enable(cmd.Context(), logger.Info)
	defer stop()

	globalTestConfig, err := testrunner.ReadGlobalTestConfig(packageRoot)
	if err != nil {
		return fmt.Errorf("failed to read global config: %w", err)
	}

	appConfig, err := install.Configuration()
	if err != nil {
		return fmt.Errorf("can't load configuration: %w", err)
	}

	repositoryRoot, err := files.FindRepositoryRoot()
	if err != nil {
		return fmt.Errorf("locating repository root failed: %w", err)
	}
	defer repositoryRoot.Close()

	// Composable integration packages are built by the static tests to resolve their
	// required input packages, which are downloaded from the package registry.
	baseURL := stack.PackageRegistryBaseURL(profile, appConfig)
	eprClient, err := registry.NewClient(baseURL, stack.RegistryClientOptions(baseURL, profile)...)
	if err != nil {
		return fmt.Errorf("failed to create package registry client: %w", err)
	}
	staticOverrides, err := globalTestConfig.Static.RequiresSourceOverrides(packageRoot)
	if err != nil {
		return fmt.Errorf("failed to resolve requires source overrides: %w", err)
	}
	requiredInputsResolver := requiredinputs.NewRequiredInputsResolver(
		eprClient,
		requiredinputs.WithSourceOverrides(staticOverrides),
	)

	logger.Info(version.Version())
	runner := static.NewStaticTestRunner(static.StaticTestRunnerOptions{
		PackageRoot:            packageRoot,
		DataStreams:            dataStreams,
		FailOnMissingTests:     failOnMissing,
		GlobalTestConfig:       globalTestConfig.Static,
		WithCoverage:           testCoverage,
		CoverageType:           testCoverageFormat,
		SchemaURLs:             appConfig.SchemaURLs(),
		RepositoryRoot:         repositoryRoot,
		RequiredInputsResolver: requiredInputsResolver,
	})

	results, err := testrunner.RunSuite(ctx, runner)
	if err != nil {
		return err
	}

	return processResults(results, testType, reportFormat, reportOutput, packageRoot, manifest.Name, manifest.Type, testCoverageFormat, testCoverage)
}

func getTestRunnerPipelineCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pipeline",
		Short: "Run pipeline tests",
		Long:  "Run pipeline tests for the package.",
		Args:  cobra.NoArgs,
		RunE:  testRunnerPipelineCommandAction,
	}

	cmd.Flags().BoolP(cobraext.FailOnMissingFlagName, "m", false, cobraext.FailOnMissingFlagDescription)
	cmd.Flags().BoolP(cobraext.GenerateTestResultFlagName, "g", false, cobraext.GenerateTestResultFlagDescription)
	cmd.Flags().StringSliceP(cobraext.DataStreamsFlagName, "d", nil, cobraext.DataStreamsFlagDescription)

	return cmd
}

func testRunnerPipelineCommandAction(cmd *cobra.Command, args []string) error {
	cmd.Printf("Run pipeline tests for the package\n")
	testType := testrunner.TestType("pipeline")

	profile, err := cobraext.GetProfileFlag(cmd)
	if err != nil {
		return err
	}

	failOnMissing, err := cmd.Flags().GetBool(cobraext.FailOnMissingFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.FailOnMissingFlagName)
	}

	generateTestResult, err := cmd.Flags().GetBool(cobraext.GenerateTestResultFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.GenerateTestResultFlagName)
	}

	reportFormat, err := cmd.Flags().GetString(cobraext.ReportFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportFormatFlagName)
	}

	reportOutput, err := cmd.Flags().GetString(cobraext.ReportOutputFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportOutputFlagName)
	}

	testCoverage, err := cmd.Flags().GetBool(cobraext.TestCoverageFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFlagName)
	}

	testCoverageFormat, err := cmd.Flags().GetString(cobraext.TestCoverageFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFormatFlagName)
	}

	if !slices.Contains(testrunner.CoverageFormatsList(), testCoverageFormat) {
		return cobraext.FlagParsingError(fmt.Errorf("coverage format not available: %s", testCoverageFormat), cobraext.TestCoverageFormatFlagName)
	}

	deferCleanup, err := cmd.Flags().GetDuration(cobraext.DeferCleanupFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.DeferCleanupFlagName)
	}

	repositoryRoot, err := files.FindRepositoryRoot()
	if err != nil {
		return fmt.Errorf("locating repository root failed: %w", err)
	}
	defer repositoryRoot.Close()

	packageRoot, err := packages.FindPackageRoot()
	if err != nil {
		return fmt.Errorf("locating package root failed: %w", err)
	}

	dataStreams, err := getDataStreamsFlag(cmd, packageRoot)
	if err != nil {
		return err
	}

	ctx, stop := signal.Enable(cmd.Context(), logger.Info)
	defer stop()

	esClient, err := stack.NewElasticsearchClientFromProfile(profile)
	if err != nil {
		return fmt.Errorf("can't create Elasticsearch client: %w", err)
	}
	err = esClient.CheckHealth(ctx)
	if err != nil {
		return err
	}

	manifest, err := packages.ReadPackageManifestFromPackageRoot(packageRoot)
	if err != nil {
		return fmt.Errorf("reading package manifest failed (path: %s): %w", packageRoot, err)
	}

	globalTestConfig, err := testrunner.ReadGlobalTestConfig(packageRoot)
	if err != nil {
		return fmt.Errorf("failed to read global config: %w", err)
	}

	esClientInfo, err := esClient.Info(ctx)
	if err != nil {
		return fmt.Errorf("fetching stack version failed: %w", err)
	}

	appConfig, err := install.Configuration()
	if err != nil {
		return fmt.Errorf("can't load configuration: %w", err)
	}

	logger.Info(version.Version())
	logger.Infof("elastic-stack: %s\n", esClientInfo.Version.Number)
	runner := pipeline.NewPipelineTestRunner(pipeline.PipelineTestRunnerOptions{
		Profile:            profile,
		PackageRoot:        packageRoot,
		API:                esClient.API,
		DataStreams:        dataStreams,
		FailOnMissingTests: failOnMissing,
		GenerateTestResult: generateTestResult,
		WithCoverage:       testCoverage,
		CoverageType:       testCoverageFormat,
		DeferCleanup:       deferCleanup,
		GlobalTestConfig:   globalTestConfig.Pipeline,
		RepositoryRoot:     repositoryRoot,
		SchemaURLs:         appConfig.SchemaURLs(),
	})

	results, err := testrunner.RunSuite(ctx, runner)
	if err != nil {
		return err
	}

	return processResults(results, testType, reportFormat, reportOutput, packageRoot, manifest.Name, manifest.Type, testCoverageFormat, testCoverage)
}

func getTestRunnerSystemCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "system",
		Short: "Run system tests",
		Long:  testSystemLongDescription,
		Args:  cobra.NoArgs,
		RunE:  testRunnerSystemCommandAction,
	}

	cmd.Flags().BoolP(cobraext.FailOnMissingFlagName, "m", false, cobraext.FailOnMissingFlagDescription)
	cmd.Flags().BoolP(cobraext.GenerateTestResultFlagName, "g", false, cobraext.GenerateTestResultFlagDescription)
	cmd.Flags().StringSliceP(cobraext.DataStreamsFlagName, "d", nil, cobraext.DataStreamsFlagDescription)
	cmd.Flags().String(cobraext.VariantFlagName, "", cobraext.VariantFlagDescription)

	cmd.Flags().String(cobraext.ConfigFileFlagName, "", cobraext.ConfigFileFlagDescription)
	cmd.Flags().Bool(cobraext.SetupFlagName, false, cobraext.SetupFlagDescription)
	cmd.Flags().Bool(cobraext.TearDownFlagName, false, cobraext.TearDownFlagDescription)
	cmd.Flags().Bool(cobraext.NoProvisionFlagName, false, cobraext.NoProvisionFlagDescription)
	cmd.Flags().String(cobraext.AgentVersionFlagName, "", cobraext.AgentVersionFlagDescription)
	cmd.Flags().Int(cobraext.SetupReattemptsFlagName, 0, cobraext.SetupReattemptsFlagDescription)

	cmd.MarkFlagsMutuallyExclusive(cobraext.SetupFlagName, cobraext.TearDownFlagName, cobraext.NoProvisionFlagName)
	cmd.MarkFlagsRequiredTogether(cobraext.ConfigFileFlagName, cobraext.SetupFlagName)

	// config file flag should not be used with tear-down or no-provision flags
	cmd.MarkFlagsMutuallyExclusive(cobraext.ConfigFileFlagName, cobraext.TearDownFlagName)
	cmd.MarkFlagsMutuallyExclusive(cobraext.ConfigFileFlagName, cobraext.NoProvisionFlagName)

	// variant flag should not be used with tear-down and no-provision flags
	// cannot be defined here using MarkFlagsMutuallyExclusive as in --config-file
	// this restriction has been managed later in the code when processing the flags
	cmd.MarkFlagsMutuallyExclusive(cobraext.DataStreamsFlagName, cobraext.SetupFlagName)
	cmd.MarkFlagsMutuallyExclusive(cobraext.DataStreamsFlagName, cobraext.TearDownFlagName)
	cmd.MarkFlagsMutuallyExclusive(cobraext.DataStreamsFlagName, cobraext.NoProvisionFlagName)

	return cmd
}

func testRunnerSystemCommandAction(cmd *cobra.Command, args []string) error {
	cmd.Printf("Run system tests for the package\n")

	profile, err := cobraext.GetProfileFlag(cmd)
	if err != nil {
		return err
	}

	failOnMissing, err := cmd.Flags().GetBool(cobraext.FailOnMissingFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.FailOnMissingFlagName)
	}

	generateTestResult, err := cmd.Flags().GetBool(cobraext.GenerateTestResultFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.GenerateTestResultFlagName)
	}

	reportFormat, err := cmd.Flags().GetString(cobraext.ReportFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportFormatFlagName)
	}

	reportOutput, err := cmd.Flags().GetString(cobraext.ReportOutputFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportOutputFlagName)
	}

	testCoverage, err := cmd.Flags().GetBool(cobraext.TestCoverageFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFlagName)
	}

	testCoverageFormat, err := cmd.Flags().GetString(cobraext.TestCoverageFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFormatFlagName)
	}

	if !slices.Contains(testrunner.CoverageFormatsList(), testCoverageFormat) {
		return cobraext.FlagParsingError(fmt.Errorf("coverage format not available: %s", testCoverageFormat), cobraext.TestCoverageFormatFlagName)
	}

	deferCleanup, err := cmd.Flags().GetDuration(cobraext.DeferCleanupFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.DeferCleanupFlagName)
	}

	setupReattempts, err := cmd.Flags().GetInt(cobraext.SetupReattemptsFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.SetupReattemptsFlagName)
	}
	if !cmd.Flags().Changed(cobraext.SetupReattemptsFlagName) {
		if v, ok := os.LookupEnv(systemTestSetupReattemptsEnvVar); ok {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("invalid value for %s environment variable: %w", systemTestSetupReattemptsEnvVar, err)
			}
			setupReattempts = n
		}
	}
	if setupReattempts < 0 || setupReattempts > maxSetupReattempts {
		return fmt.Errorf("--%s flag (or %s environment variable) must be between 0 and %d, got %d", cobraext.SetupReattemptsFlagName, systemTestSetupReattemptsEnvVar, maxSetupReattempts, setupReattempts)
	}

	variantFlag, err := cmd.Flags().GetString(cobraext.VariantFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.VariantFlagName)
	}

	packageRoot, err := packages.FindPackageRoot()
	if err != nil {
		return fmt.Errorf("locating package root failed: %w", err)
	}

	repositoryRoot, err := files.FindRepositoryRoot()
	if err != nil {
		return fmt.Errorf("locating repository root failed: %w", err)
	}
	defer repositoryRoot.Close()

	runSetup, err := cmd.Flags().GetBool(cobraext.SetupFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.SetupFlagName)
	}
	runTearDown, err := cmd.Flags().GetBool(cobraext.TearDownFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TearDownFlagName)
	}
	runTestsOnly, err := cmd.Flags().GetBool(cobraext.NoProvisionFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.NoProvisionFlagName)
	}

	configFileFlag, err := cmd.Flags().GetString(cobraext.ConfigFileFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ConfigFileFlagName)
	}
	if configFileFlag != "" {
		absPath, err := filepath.Abs(configFileFlag)
		if err != nil {
			return fmt.Errorf("cannot obtain the absolute path for config file path: %s", configFileFlag)
		}
		if _, err := os.Stat(absPath); err != nil {
			return fmt.Errorf("can't find config file %s: %w", configFileFlag, err)
		}
		configFileFlag = absPath
	}

	dataStreams, err := getDataStreamsFlag(cmd, packageRoot)
	if err != nil {
		return err
	}

	ctx, stop := signal.Enable(cmd.Context(), logger.Info)
	defer stop()

	kibanaClient, err := stack.NewKibanaClientFromProfile(profile)
	if err != nil {
		return fmt.Errorf("can't create Kibana client: %w", err)
	}

	agentVersion, err := cmd.Flags().GetString(cobraext.AgentVersionFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.AgentVersionFlagName)
	}

	esClient, err := stack.NewElasticsearchClientFromProfile(profile)
	if err != nil {
		return fmt.Errorf("can't create Elasticsearch client: %w", err)
	}
	err = esClient.CheckHealth(ctx)
	if err != nil {
		return err
	}

	if runTearDown || runTestsOnly {
		if variantFlag != "" {
			return fmt.Errorf("variant flag cannot be set with --tear-down or --no-provision")
		}
	}

	manifest, err := packages.ReadPackageManifestFromPackageRoot(packageRoot)
	if err != nil {
		return fmt.Errorf("reading package manifest failed (path: %s): %w", packageRoot, err)
	}

	globalTestConfig, err := testrunner.ReadGlobalTestConfig(packageRoot)
	if err != nil {
		return fmt.Errorf("failed to read global config: %w", err)
	}

	info, err := esClient.Info(ctx)
	if err != nil {
		return fmt.Errorf("fetching stack version failed: %w", err)
	}

	appConfig, err := install.Configuration()
	if err != nil {
		return fmt.Errorf("can't load configuration: %w", err)
	}

	baseURL := stack.PackageRegistryBaseURL(profile, appConfig)
	eprClient, err := registry.NewClient(baseURL, stack.RegistryClientOptions(baseURL, profile)...)
	if err != nil {
		return fmt.Errorf("failed to create package registry client: %w", err)
	}
	systemOverrides, err := globalTestConfig.System.RequiresSourceOverrides(packageRoot)
	if err != nil {
		return fmt.Errorf("failed to resolve requires source overrides: %w", err)
	}
	requiredInputsResolver := requiredinputs.NewRequiredInputsResolver(
		eprClient,
		requiredinputs.WithSourceOverrides(systemOverrides),
	)

	logger.Info(version.Version())
	logger.Infof("elastic-stack: %s", info.Version.Number)
	runner := system.NewSystemTestRunner(system.SystemTestRunnerOptions{
		Profile:                profile,
		PackageRoot:            packageRoot,
		KibanaClient:           kibanaClient,
		SchemaURLs:             appConfig.SchemaURLs(),
		API:                    esClient.API,
		ESClient:               esClient,
		ConfigFilePath:         configFileFlag,
		RunSetup:               runSetup,
		RunTearDown:            runTearDown,
		RunTestsOnly:           runTestsOnly,
		DataStreams:            dataStreams,
		ServiceVariant:         variantFlag,
		FailOnMissingTests:     failOnMissing,
		GenerateTestResult:     generateTestResult,
		DeferCleanup:           deferCleanup,
		SetupReattempts:        setupReattempts,
		GlobalTestConfig:       globalTestConfig.System,
		WithCoverage:           testCoverage,
		CoverageType:           testCoverageFormat,
		RepositoryRoot:         repositoryRoot,
		OverrideAgentVersion:   agentVersion,
		RequiredInputsResolver: requiredInputsResolver,
	})

	logger.Debugf("Running suite...")
	results, err := testrunner.RunSuite(ctx, runner)
	if err != nil {
		return err
	}

	err = processResults(results, runner.Type(), reportFormat, reportOutput, packageRoot, manifest.Name, manifest.Type, testCoverageFormat, testCoverage)
	if err != nil {
		return fmt.Errorf("failed to process results: %w", err)
	}
	return nil
}

func getTestRunnerScriptCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "script",
		Short: "Run script tests",
		Long:  "Run script tests for the package.",
		Args:  cobra.NoArgs,
		RunE:  testRunnerScriptCommandAction,
	}

	cmd.Flags().String(cobraext.ScriptsFlagName, "", cobraext.ScriptsFlagDescription)
	cmd.Flags().Bool(cobraext.ExternalStackFlagName, true, cobraext.ExternalStackFlagDescription)
	cmd.Flags().StringSliceP(cobraext.DataStreamsFlagName, "d", nil, cobraext.DataStreamsFlagDescription)
	cmd.Flags().String(cobraext.RunPatternFlagName, "", cobraext.RunPatternFlagDescription)
	cmd.Flags().BoolP(cobraext.UpdateScriptTestArchiveFlagName, "u", false, cobraext.UpdateScriptTestArchiveFlagDescription)
	cmd.Flags().BoolP(cobraext.WorkScriptTestFlagName, "w", false, cobraext.WorkScriptTestFlagDescription)
	cmd.Flags().Bool(cobraext.ContinueOnErrorFlagName, false, cobraext.ContinueOnErrorFlagDescription)
	cmd.Flags().Bool(cobraext.VerboseScriptFlagName, false, cobraext.VerboseScriptFlagDescription)

	cmd.MarkFlagsMutuallyExclusive(cobraext.ScriptsFlagName, cobraext.DataStreamsFlagName)

	return cmd
}

func testRunnerScriptCommandAction(cmd *cobra.Command, args []string) error {
	cmd.Println("Run script tests for the package")

	var (
		opts script.Options
		err  error
	)
	opts.Dir, err = cmd.Flags().GetString(cobraext.ScriptsFlagName)
	if err != nil {
		return err
	}
	opts.Streams, err = cmd.Flags().GetStringSlice(cobraext.DataStreamsFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.DataStreamsFlagName)
	}
	opts.ExternalStack, err = cmd.Flags().GetBool(cobraext.ExternalStackFlagName)
	if err != nil {
		return err
	}
	opts.RunPattern, err = cmd.Flags().GetString(cobraext.RunPatternFlagName)
	if err != nil {
		return err
	}
	opts.Verbose, err = cmd.Flags().GetBool(cobraext.VerboseScriptFlagName)
	if err != nil {
		return err
	}
	opts.UpdateScripts, err = cmd.Flags().GetBool(cobraext.UpdateScriptTestArchiveFlagName)
	if err != nil {
		return err
	}
	opts.ContinueOnError, err = cmd.Flags().GetBool(cobraext.ContinueOnErrorFlagName)
	if err != nil {
		return err
	}
	opts.TestWork, err = cmd.Flags().GetBool(cobraext.WorkScriptTestFlagName)
	if err != nil {
		return err
	}

	pkgRoot, err := packages.FindPackageRoot()
	if err != nil {
		if errors.Is(err, packages.ErrPackageRootNotFound) {
			return errors.New("package root not found")
		}
		return fmt.Errorf("locating package root failed: %w", err)
	}
	manifest, err := packages.ReadPackageManifestFromPackageRoot(pkgRoot)
	if err != nil {
		return fmt.Errorf("reading package manifest failed (path: %s): %w", pkgRoot, err)
	}

	reportFormat, err := cmd.Flags().GetString(cobraext.ReportFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportFormatFlagName)
	}
	reportOutput, err := cmd.Flags().GetString(cobraext.ReportOutputFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportOutputFlagName)
	}
	testCoverage, err := cmd.Flags().GetBool(cobraext.TestCoverageFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFlagName)
	}
	testCoverageFormat, err := cmd.Flags().GetString(cobraext.TestCoverageFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFormatFlagName)
	}

	opts.Package = manifest.Name

	profile, err := cobraext.GetProfileFlag(cmd)
	if err != nil {
		return err
	}
	opts.Profile = profile

	var results []testrunner.TestResult
	err = script.Run(&results, cmd.OutOrStderr(), opts)
	if err != nil {
		return err
	}
	return processResults(results, "script", reportFormat, reportOutput, pkgRoot, manifest.Name, manifest.Type, testCoverageFormat, testCoverage)
}

func getTestRunnerPolicyCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Run policy tests",
		Long:  "Run policy tests for the package.",
		Args:  cobra.NoArgs,
		RunE:  testRunnerPolicyCommandAction,
	}

	cmd.Flags().BoolP(cobraext.FailOnMissingFlagName, "m", false, cobraext.FailOnMissingFlagDescription)
	cmd.Flags().StringSliceP(cobraext.DataStreamsFlagName, "d", nil, cobraext.DataStreamsFlagDescription)
	cmd.Flags().BoolP(cobraext.GenerateTestResultFlagName, "g", false, cobraext.GenerateTestResultFlagDescription)
	return cmd
}

func testRunnerPolicyCommandAction(cmd *cobra.Command, args []string) error {
	cmd.Printf("Run policy tests for the package\n")
	testType := testrunner.TestType("policy")

	profile, err := cobraext.GetProfileFlag(cmd)
	if err != nil {
		return err
	}

	failOnMissing, err := cmd.Flags().GetBool(cobraext.FailOnMissingFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.FailOnMissingFlagName)
	}

	generateTestResult, err := cmd.Flags().GetBool(cobraext.GenerateTestResultFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.GenerateTestResultFlagName)
	}

	reportFormat, err := cmd.Flags().GetString(cobraext.ReportFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportFormatFlagName)
	}

	reportOutput, err := cmd.Flags().GetString(cobraext.ReportOutputFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.ReportOutputFlagName)
	}

	testCoverage, err := cmd.Flags().GetBool(cobraext.TestCoverageFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFlagName)
	}

	testCoverageFormat, err := cmd.Flags().GetString(cobraext.TestCoverageFormatFlagName)
	if err != nil {
		return cobraext.FlagParsingError(err, cobraext.TestCoverageFormatFlagName)
	}

	if !slices.Contains(testrunner.CoverageFormatsList(), testCoverageFormat) {
		return cobraext.FlagParsingError(fmt.Errorf("coverage format not available: %s", testCoverageFormat), cobraext.TestCoverageFormatFlagName)
	}

	packageRoot, err := packages.FindPackageRoot()
	if err != nil {
		return fmt.Errorf("locating package root failed: %w", err)
	}

	repositoryRoot, err := files.FindRepositoryRoot()
	if err != nil {
		return fmt.Errorf("locating repository root failed: %w", err)
	}
	defer repositoryRoot.Close()

	dataStreams, err := getDataStreamsFlag(cmd, packageRoot)
	if err != nil {
		return err
	}

	ctx, stop := signal.Enable(cmd.Context(), logger.Info)
	defer stop()

	kibanaClient, err := stack.NewKibanaClientFromProfile(profile)
	if err != nil {
		return fmt.Errorf("can't create Kibana client: %w", err)
	}

	manifest, err := packages.ReadPackageManifestFromPackageRoot(packageRoot)
	if err != nil {
		return fmt.Errorf("reading package manifest failed (path: %s): %w", packageRoot, err)
	}

	globalTestConfig, err := testrunner.ReadGlobalTestConfig(packageRoot)
	if err != nil {
		return fmt.Errorf("failed to read global config: %w", err)
	}

	stackVersion, err := kibanaClient.Version()
	if err != nil {
		return fmt.Errorf("fetching stack version failed: %w", err)
	}

	appConfig, err := install.Configuration()
	if err != nil {
		return fmt.Errorf("can't load configuration: %w", err)
	}

	baseURL := stack.PackageRegistryBaseURL(profile, appConfig)
	eprClient, err := registry.NewClient(baseURL, stack.RegistryClientOptions(baseURL, profile)...)
	if err != nil {
		return fmt.Errorf("failed to create package registry client: %w", err)
	}
	policyOverrides, err := globalTestConfig.Policy.RequiresSourceOverrides(packageRoot)
	if err != nil {
		return fmt.Errorf("failed to resolve requires source overrides: %w", err)
	}
	requiredInputsResolver := requiredinputs.NewRequiredInputsResolver(
		eprClient,
		requiredinputs.WithSourceOverrides(policyOverrides),
	)

	logger.Info(version.Version())
	logger.Infof("elastic-stack: %s", stackVersion.Version())
	runner := policy.NewPolicyTestRunner(policy.PolicyTestRunnerOptions{
		PackageRoot:            packageRoot,
		KibanaClient:           kibanaClient,
		DataStreams:            dataStreams,
		FailOnMissingTests:     failOnMissing,
		GenerateTestResult:     generateTestResult,
		GlobalTestConfig:       globalTestConfig.Policy,
		WithCoverage:           testCoverage,
		CoverageType:           testCoverageFormat,
		RepositoryRoot:         repositoryRoot,
		SchemaURLs:             appConfig.SchemaURLs(),
		RequiredInputsResolver: requiredInputsResolver,
	})

	results, err := testrunner.RunSuite(ctx, runner)
	if err != nil {
		return err
	}

	return processResults(results, testType, reportFormat, reportOutput, packageRoot, manifest.Name, manifest.Type, testCoverageFormat, testCoverage)
}

func processResults(results []testrunner.TestResult, testType testrunner.TestType, reportFormat, reportOutput, packageRoot, packageName, packageType, testCoverageFormat string, testCoverage bool) error {
	sort.Slice(results, func(i, j int) bool {
		if results[i].Package != results[j].Package {
			return results[i].Package < results[j].Package
		}
		if results[i].TestType != results[j].TestType {
			return results[i].TestType < results[j].TestType
		}
		if results[i].DataStream != results[j].DataStream {
			return results[i].DataStream < results[j].DataStream
		}
		return results[i].Name < results[j].Name
	})
	format := testrunner.TestReportFormat(reportFormat)
	report, err := testrunner.FormatReport(format, results)
	if err != nil {
		return fmt.Errorf("error formatting test report: %w", err)
	}

	if err := testrunner.WriteReport(packageName, testType, testrunner.TestReportOutput(reportOutput), report, format); err != nil {
		return fmt.Errorf("error writing test report: %w", err)
	}

	if testCoverage {
		err := testrunner.WriteCoverage(packageRoot, packageName, packageType, testType, results, testCoverageFormat)
		if err != nil {
			return fmt.Errorf("error writing test coverage: %w", err)
		}
	}

	// Collect failures and errors into a summary.
	var failures []string
	for _, r := range results {
		if r.ErrorMsg == "" && r.FailureMsg == "" {
			continue
		}
		var b strings.Builder
		b.WriteString("FAIL: ")
		if r.Package != "" {
			b.WriteString(r.Package)
		}
		if r.DataStream != "" {
			b.WriteByte('/')
			b.WriteString(r.DataStream)
		}
		if r.Name != "" {
			b.WriteByte('/')
			b.WriteString(r.Name)
		}
		if r.TestType != "" {
			b.WriteString(" (")
			b.WriteString(string(r.TestType))
			b.WriteByte(')')
		}
		if r.FailureMsg != "" {
			b.WriteString("\n    ")
			b.WriteString(r.FailureMsg)
		}
		if r.ErrorMsg != "" {
			b.WriteString("\n    error: ")
			b.WriteString(r.ErrorMsg)
		}
		failures = append(failures, b.String())
	}
	if len(failures) > 0 {
		return fmt.Errorf("%d test case(s) failed:\n\n%s", len(failures), strings.Join(failures, "\n\n"))
	}
	return nil
}

func validateDataStreamsFlag(packageRoot string, dataStreams []string) error {
	for _, dataStream := range dataStreams {
		path := filepath.Join(packageRoot, "data_stream", dataStream)
		fileInfo, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat directory failed (path: %s): %w", path, err)
		}

		if !fileInfo.IsDir() {
			return fmt.Errorf("data stream must be a directory (path: %s)", path)
		}
	}
	return nil
}

func getDataStreamsFlag(cmd *cobra.Command, packageRoot string) ([]string, error) {
	dataStreams, err := cmd.Flags().GetStringSlice(cobraext.DataStreamsFlagName)
	common.TrimStringSlice(dataStreams)
	if err != nil {
		return []string{}, cobraext.FlagParsingError(err, cobraext.DataStreamsFlagName)
	}

	err = validateDataStreamsFlag(packageRoot, dataStreams)
	if err != nil {
		return []string{}, cobraext.FlagParsingError(err, cobraext.DataStreamsFlagName)
	}
	return dataStreams, nil
}
