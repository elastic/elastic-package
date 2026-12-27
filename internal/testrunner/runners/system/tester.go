// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"gopkg.in/yaml.v3"

	"github.com/elastic/elastic-package/internal/agentdeployer"
	"github.com/elastic/elastic-package/internal/builder"
	"github.com/elastic/elastic-package/internal/common"
	"github.com/elastic/elastic-package/internal/configuration/locations"
	"github.com/elastic/elastic-package/internal/elasticsearch"
	"github.com/elastic/elastic-package/internal/elasticsearch/ingest"
	"github.com/elastic/elastic-package/internal/environment"
	"github.com/elastic/elastic-package/internal/fields"
	"github.com/elastic/elastic-package/internal/files"
	"github.com/elastic/elastic-package/internal/formatter"
	"github.com/elastic/elastic-package/internal/kibana"
	"github.com/elastic/elastic-package/internal/logger"
	"github.com/elastic/elastic-package/internal/multierror"
	"github.com/elastic/elastic-package/internal/packages"
	"github.com/elastic/elastic-package/internal/profile"
	"github.com/elastic/elastic-package/internal/resources"
	"github.com/elastic/elastic-package/internal/servicedeployer"
	"github.com/elastic/elastic-package/internal/stack"
	"github.com/elastic/elastic-package/internal/testrunner"
	"github.com/elastic/elastic-package/internal/wait"
)

const FieldsQuery = `{
  "fields": [
    "*"
  ],
  "runtime_mappings": {
    "my_ignored": {
      "type": "keyword",
      "script": {
        "source": "for (def v : params['_fields']._ignored.values) { emit(v); }"
      }
    }
  },
  "aggs": {
    "all_ignored": {
      "filter": {
        "exists": {
          "field": "_ignored"
        }
      },
      "aggs": {
        "ignored_fields": {
          "terms": {
            "size": 100,
            "field": "my_ignored"
          }
        },
        "ignored_docs": {
          "top_hits": {
            "size": 5
          }
        }
      }
    }
  }
}`

// doNotSkipDeferCleanup is the value for tearDownTest's skipDeferCleanup parameter
// when the caller wants to keep the defer-cleanup wait (e.g. setup/teardown-only paths).
const doNotSkipDeferCleanup = false

type FieldsQueryResult struct {
	Hits struct {
		Total struct {
			Value int
		}
		Hits []struct {
			Source common.MapStr `json:"_source"`
			Fields common.MapStr `json:"fields"`
		}
	}
	Aggregations struct {
		AllIgnored struct {
			DocCount      int `json:"doc_count"`
			IgnoredFields struct {
				Buckets []struct {
					Key string `json:"key"`
				} `json:"buckets"`
			} `json:"ignored_fields"`
			IgnoredDocs struct {
				Hits struct {
					Hits []common.MapStr `json:"hits"`
				} `json:"hits"`
			} `json:"ignored_docs"`
		} `json:"all_ignored"`
	} `json:"aggregations"`
	Error *struct {
		Type   string
		Reason string
	}
	Status int
}

const (
	DevDeployDir = "_dev/deploy"

	// TestType defining system tests
	TestType testrunner.TestType = "system"

	// Maximum number of events to query.
	elasticsearchQuerySize = 500

	// ServiceLogsAgentDir is folder path where log files produced by the service
	// are stored on the Agent container's filesystem.
	ServiceLogsAgentDir = "/tmp/service_logs"

	waitForDataDefaultTimeout                  = 10 * time.Minute
	waitForDynamicStreamsStableDefaultDuration = 60 * time.Second
	dataStreamDiscoveryPollInterval            = 1 * time.Second

	otelCollectorInputName = "otelcol"
	otelSuffixDataset      = "otel"
)

type logsRegexp struct {
	includes *regexp.Regexp
	excludes []*regexp.Regexp
}

type logsByContainer struct {
	containerName string
	patterns      []logsRegexp
}

var (
	errorPatterns = []logsByContainer{
		{
			containerName: "elastic-agent",
			patterns: []logsRegexp{
				{
					includes: regexp.MustCompile("^Cannot index event publisher.Event"),
					excludes: []*regexp.Regexp{
						// this regex is excluded to ensure that logs coming from the `system` package installed by default are not taken into account
						regexp.MustCompile(`action \[indices:data\/write\/bulk\[s\]\] is unauthorized for API key id \[.*\] of user \[.*\] on indices \[.*\], this action is granted by the index privileges \[.*\]`),
					},
				},
				{
					includes: regexp.MustCompile("->(FAILED|DEGRADED)"),

					excludes: []*regexp.Regexp{
						// this regex is excluded to avoid a regresion in 8.11 that can make a component to pass to a degraded state during some seconds after reassigning or removing a policy
						regexp.MustCompile(`Component state changed .* \(HEALTHY->DEGRADED\): Degraded: pid .* missed .* check-in`),
						// This is excluded because the awss3 input incorrectly complains about missing Records fields in s3:TestEvent messages.
						// See https://docs.aws.amazon.com/AmazonS3/latest/userguide/notification-content-structure.html#notification-content-structure-examples.
						regexp.MustCompile(`state changed .* \(HEALTHY->DEGRADED\): .* the message is an invalid S3 notification: missing Records field`),
					},
				},
				{
					// HTTPJSON template error.
					includes: regexp.MustCompile(`^error processing response: template: :\d+:\d+: executing "" at <`),
					excludes: []*regexp.Regexp{
						// Unfortunate: https://github.com/elastic/beats/issues/34544
						// See also https://github.com/elastic/beats/pull/39929.
						regexp.MustCompile(`: map has no entry for key`),
						regexp.MustCompile(`: can't evaluate field (?:[^ ]+) in type interface`),
					},
				},
			},
		},
	}
	enableIndependentAgentsEnv   = environment.WithElasticPackagePrefix("TEST_ENABLE_INDEPENDENT_AGENT")
	dumpScenarioDocsEnv          = environment.WithElasticPackagePrefix("TEST_DUMP_SCENARIO_DOCS")
	fieldValidationTestMethodEnv = environment.WithElasticPackagePrefix("FIELD_VALIDATION_TEST_METHOD")
	prefixServiceTestRunIDEnv    = environment.WithElasticPackagePrefix("PREFIX_SERVICE_TEST_RUN_ID")
	kibanaPolicyOverridesEnv     = environment.WithElasticPackagePrefix("KIBANA_POLICY_OVERRIDES")
)

type fieldValidationMethod int

const (
	// Required to allow setting `fields` as an option via environment variable
	fieldsMethod fieldValidationMethod = iota
	mappingsMethod
)

var validationMethods = map[string]fieldValidationMethod{
	"fields":   fieldsMethod,
	"mappings": mappingsMethod,
}

type tester struct {
	profile            *profile.Profile
	testFolder         testrunner.TestFolder
	packageRoot        string
	generateTestResult bool
	esAPI              *elasticsearch.API
	esClient           *elasticsearch.Client
	kibanaClient       *kibana.Client
	schemaURLs         fields.SchemaURLs

	runIndependentElasticAgent bool

	fieldValidationMethod fieldValidationMethod

	deferCleanup    time.Duration
	serviceVariant  string
	configFileName  string
	setupReattempts int

	runSetup     bool
	runTearDown  bool
	runTestsOnly bool

	pipelines []ingest.Pipeline

	dataStream           string
	stackVersion         kibana.VersionInfo
	overrideAgentVersion string
	locationManager      *locations.LocationManager
	resourcesManager     *resources.Manager
	pkgManifest          *packages.PackageManifest
	dataStreamManifest   *packages.DataStreamManifest
	withCoverage         bool
	coverageType         string

	serviceStateFilePath string

	globalTestConfig testrunner.GlobalRunnerTestConfig

	kibanaPolicyOverrides map[string]any

	logsdbColumnar *bool

	// Execution order of following handlers is defined in runner.TearDown() method.
	removeAgentHandler         func(context.Context) error
	deleteTestPolicyHandler    func(context.Context) error
	cleanTestScenarioHandler   func(context.Context) error
	resetAgentPolicyHandler    func(context.Context) error
	resetAgentLogLevelHandler  func(context.Context) error
	shutdownServiceHandler     func(context.Context) error
	shutdownAgentHandler       func(context.Context) error
	resetLogsDBColumnarHandler func(context.Context) error
}

type SystemTesterOptions struct {
	Profile            *profile.Profile
	TestFolder         testrunner.TestFolder
	PackageRoot        string
	GenerateTestResult bool
	API                *elasticsearch.API
	KibanaClient       *kibana.Client
	SchemaURLs         fields.SchemaURLs

	OverrideAgentVersion string

	// FIXME: Keeping Elasticsearch client to be able to do low-level requests for parameters not supported yet by the API.
	ESClient *elasticsearch.Client

	DeferCleanup     time.Duration
	ServiceVariant   string
	ConfigFileName   string
	GlobalTestConfig testrunner.GlobalRunnerTestConfig
	WithCoverage     bool
	CoverageType     string

	// SetupReattempts is the number of times a test is re-attempted, from
	// scratch, if it fails during the setup phase. Failures during data
	// validation are never re-attempted.
	SetupReattempts int

	RunSetup     bool
	RunTearDown  bool
	RunTestsOnly bool
}

func NewSystemTester(options SystemTesterOptions) (*tester, error) {
	r := tester{
		profile:                    options.Profile,
		testFolder:                 options.TestFolder,
		packageRoot:                options.PackageRoot,
		generateTestResult:         options.GenerateTestResult,
		esAPI:                      options.API,
		esClient:                   options.ESClient,
		kibanaClient:               options.KibanaClient,
		schemaURLs:                 options.SchemaURLs,
		deferCleanup:               options.DeferCleanup,
		serviceVariant:             options.ServiceVariant,
		configFileName:             options.ConfigFileName,
		setupReattempts:            max(0, options.SetupReattempts),
		runSetup:                   options.RunSetup,
		runTestsOnly:               options.RunTestsOnly,
		runTearDown:                options.RunTearDown,
		globalTestConfig:           options.GlobalTestConfig,
		withCoverage:               options.WithCoverage,
		coverageType:               options.CoverageType,
		runIndependentElasticAgent: true,
		overrideAgentVersion:       options.OverrideAgentVersion,
	}
	r.resourcesManager = resources.NewManager()
	r.resourcesManager.RegisterProvider(resources.DefaultKibanaProviderName, &resources.KibanaProvider{Client: r.kibanaClient})

	r.serviceStateFilePath = filepath.Join(stateFolderPath(r.profile.ProfilePath), serviceStateFileName)

	var err error

	r.locationManager, err = locations.NewLocationManager()
	if err != nil {
		return nil, fmt.Errorf("reading service logs directory failed: %w", err)
	}

	r.dataStream, _, err = packages.FindDataStreamRootForPath(r.testFolder.Path)
	if err != nil {
		return nil, fmt.Errorf("locating data stream root failed: %w", err)
	}

	if r.esAPI == nil {
		return nil, errors.New("missing Elasticsearch client")
	}
	if r.kibanaClient == nil {
		return nil, errors.New("missing Kibana client")
	}

	r.stackVersion, err = r.kibanaClient.Version()
	if err != nil {
		return nil, fmt.Errorf("cannot request Kibana version: %w", err)
	}

	r.pkgManifest, err = packages.ReadPackageManifestFromPackageRoot(r.packageRoot)
	if err != nil {
		return nil, fmt.Errorf("reading package manifest failed: %w", err)
	}

	if r.dataStream != "" {
		// Avoid reading data stream manifest if path is empty (e.g. input packages) to avoid
		// filling "r.dataStreamManifest" with values from package manifest since the resulting path will point to
		// the package manifest instead of the data stream manifest.
		r.dataStreamManifest, err = packages.ReadDataStreamManifest(filepath.Join(r.dataStream, packages.DataStreamManifestFile))
		if err != nil {
			return nil, fmt.Errorf("reading data stream manifest failed: %w", err)
		}
	}

	// If the environment variable is present, it always has preference over the root
	// privileges value (if any) defined in the manifest file
	v, ok := os.LookupEnv(enableIndependentAgentsEnv)
	if ok {
		r.runIndependentElasticAgent = strings.ToLower(v) == "true"
	}

	// default method to validate using mappings (along with fields)
	r.fieldValidationMethod = mappingsMethod
	v, ok = os.LookupEnv(fieldValidationTestMethodEnv)
	if ok {
		method, ok := validationMethods[v]
		if !ok {
			return nil, fmt.Errorf("invalid field method option: %s", v)
		}
		r.fieldValidationMethod = method
	}

	// kibana policy overrides
	v, ok = os.LookupEnv(kibanaPolicyOverridesEnv)
	if ok {
		data, err := os.ReadFile(v)
		if err != nil {
			return nil, fmt.Errorf("error reading file %q specified in %s: %w", v, kibanaPolicyOverridesEnv, err)
		}
		overrides := make(map[string]any)
		if err = yaml.Unmarshal(data, &overrides); err != nil {
			return nil, fmt.Errorf("error reading yaml from %s: %w", v, err)
		}
		r.kibanaPolicyOverrides = overrides
	}

	// The test configuration is loaded again with the service information when the test runs.
	// It's read here to know whether the test can run in parallel.
	config, err := newConfig(filepath.Join(r.testFolder.Path, r.configFileName), servicedeployer.ServiceInfo{}, r.serviceVariant)
	if err != nil {
		return nil, err
	}
	// Discovery precedes SetupRunner, which force-installs the package. Leave teardown
	// available even if the stack version has changed since setup.
	skipped := !r.runSetup && !r.runTestsOnly && testrunner.AnySkipConfig(config.Skip, r.globalTestConfig.Skip) != nil
	if config.LogsDBColumnar != nil && !r.runTearDown && !skipped && !r.kibanaClient.SupportsLogsDBColumnar() {
		return nil, fmt.Errorf("logsdb_columnar is set in the test configuration, but it requires Kibana 9.7.0 or later")
	}
	r.logsdbColumnar = config.LogsDBColumnar

	return &r, nil
}

// Ensures that runner implements testrunner.Tester interface
var _ testrunner.Tester = new(tester)

// Type returns the type of test that can be run by this test runner.
func (r *tester) Type() testrunner.TestType {
	return TestType
}

// String returns the human-friendly name of the test runner.
func (r *tester) String() string {
	return "system"
}

// Parallel indicates if this tester can run in parallel or not.
func (r tester) Parallel() bool {
	// Even explicit false can disable columnar mode for every policy using the
	// installation. Independent agents only isolate tests that inherit the choice.
	return r.runIndependentElasticAgent && r.globalTestConfig.Parallel && r.logsdbColumnar == nil
}

// Run runs the system tests defined under the given folder
func (r *tester) Run(ctx context.Context) ([]testrunner.TestResult, error) {
	stackConfig, err := stack.LoadConfig(r.profile)
	if err != nil {
		return nil, err
	}

	if !r.runSetup && !r.runTearDown && !r.runTestsOnly {
		return r.run(ctx, stackConfig)
	}

	result := r.newResult("(init)")

	svcInfo, err := r.createServiceInfo()
	if err != nil {
		return result.WithError(err)
	}

	configFile := filepath.Join(r.testFolder.Path, r.configFileName)
	testConfig, err := newConfig(configFile, svcInfo, r.serviceVariant)
	if err != nil {
		return nil, fmt.Errorf("unable to load system test case file '%s': %w", configFile, err)
	}
	logger.Debugf("Using config: %q", testConfig.Name())

	resultName := ""
	switch {
	case r.runSetup:
		resultName = "setup"
	case r.runTearDown:
		resultName = "teardown"
	case r.runTestsOnly:
		resultName = "tests"
	}
	result = r.newResult(fmt.Sprintf("%s - %s", resultName, testConfig.Name()))

	scenario, err := r.prepareScenario(ctx, testConfig, stackConfig, svcInfo)
	if r.runSetup && err != nil {
		tdErr := r.tearDownTest(ctx, doNotSkipDeferCleanup)
		if tdErr != nil {
			logger.Errorf("failed to tear down runner: %s", tdErr.Error())
		}

		setupDirErr := r.removeServiceStateFile()
		if setupDirErr != nil {
			logger.Error(err.Error())
		}
		return result.WithError(err)
	}

	if r.runTestsOnly {
		if err != nil {
			return result.WithError(fmt.Errorf("failed to prepare scenario: %w", err))
		}
		results, err := r.validateTestScenario(ctx, result, scenario, testConfig)
		tdErr := r.tearDownTest(ctx, doNotSkipDeferCleanup)
		if tdErr != nil {
			logger.Errorf("failed to tear down runner: %s", tdErr.Error())
		}
		return results, err

	}

	if r.runTearDown {
		if err != nil {
			logger.Errorf("failed to prepare scenario: %s", err.Error())
			logger.Errorf("continue with the tear down process")
		}
		if err := r.tearDownTest(ctx, doNotSkipDeferCleanup); err != nil {
			return result.WithError(err)
		}

		err := r.removeServiceStateFile()
		if err != nil {
			return result.WithError(err)
		}
	}

	return result.WithSuccess()
}

type resourcesOptions struct {
	installedPackage bool
}

func (r *tester) createAgentOptions(policyName, deployerName string) agentdeployer.FactoryOptions {
	return agentdeployer.FactoryOptions{
		Profile:              r.profile,
		PackageRoot:          r.packageRoot,
		DataStreamRoot:       r.dataStream,
		DevDeployDir:         DevDeployDir,
		Type:                 agentdeployer.TypeTest,
		StackVersion:         r.stackVersion.Version(),
		OverrideAgentVersion: r.overrideAgentVersion,
		PackageName:          r.testFolder.Package,
		DataStream:           r.testFolder.DataStream,
		PolicyName:           policyName,
		DeployerName:         deployerName,
		RunTearDown:          r.runTearDown,
		RunTestsOnly:         r.runTestsOnly,
		RunSetup:             r.runSetup,
	}
}

func (r *tester) createServiceOptions(variantName, deployerName string) servicedeployer.FactoryOptions {
	return servicedeployer.FactoryOptions{
		Profile:                r.profile,
		PackageRoot:            r.packageRoot,
		DataStreamRoot:         r.dataStream,
		DevDeployDir:           DevDeployDir,
		Variant:                variantName,
		Type:                   servicedeployer.TypeTest,
		StackVersion:           r.stackVersion.Version(),
		OverrideAgentVersion:   r.overrideAgentVersion,
		RunTearDown:            r.runTearDown,
		RunTestsOnly:           r.runTestsOnly,
		RunSetup:               r.runSetup,
		DeployIndependentAgent: r.runIndependentElasticAgent,
		DeployerName:           deployerName,
	}
}

func (r *tester) createAgentInfo(policy *kibana.Policy, config *testConfig, runID string) (agentdeployer.AgentInfo, error) {
	var info agentdeployer.AgentInfo

	// By default the name is the name of the package in its manifest, but it is overwritten
	// by the different agent deployers when they set up the agent.
	info.Name = r.testFolder.Package
	info.Logs.Folder.Agent = ServiceLogsAgentDir
	info.Test.RunID = runID

	dirPath, err := agentdeployer.CreateServiceLogsDir(r.profile, r.testFolder.Package, r.testFolder.DataStream, runID)
	if err != nil {
		return agentdeployer.AgentInfo{}, fmt.Errorf("failed to create service logs dir: %w", err)
	}
	info.Logs.Folder.Local = dirPath

	info.Policy.Name = policy.Name
	info.Policy.ID = policy.ID

	// Copy all agent settings from the test configuration file
	info.Agent.AgentSettings = config.Agent.AgentSettings

	// If user is defined in the configuration file, it has preference
	// and it should not be overwritten by the value in the package or DataStream manifest
	if info.Agent.User == "" && r.agentRequiresRootPrivileges() {
		info.Agent.User = "root"
	}

	if info.Agent.User == "root" {
		// Ensure that CAP_CHOWN is present if the user for testing is root
		if !slices.Contains(info.Agent.LinuxCapabilities, "CAP_CHOWN") {
			info.Agent.LinuxCapabilities = append(info.Agent.LinuxCapabilities, "CAP_CHOWN")
		}
	}

	// This could be removed once package-spec adds this new field
	if !slices.Contains([]string{"", "default", "complete", "systemd"}, info.Agent.BaseImage) {
		return agentdeployer.AgentInfo{}, fmt.Errorf("invalid value for agent.base_image: %q", info.Agent.BaseImage)
	}

	return info, nil
}

func (r *tester) agentRequiresRootPrivileges() bool {
	if r.pkgManifest.Agent.Privileges.Root {
		return true
	}
	if r.dataStreamManifest != nil && r.dataStreamManifest.Agent.Privileges.Root {
		return true
	}
	return false
}

func (r *tester) createServiceInfo() (servicedeployer.ServiceInfo, error) {
	var svcInfo servicedeployer.ServiceInfo
	// The default name of the service is the name of the package in its manifest. It is the key of the
	// service in the docker-compose file, unless the "service" setting is defined in the test configuration.
	svcInfo.Name = r.testFolder.Package
	svcInfo.Logs.Folder.Local = r.locationManager.ServiceLogDir()
	svcInfo.Logs.Folder.Agent = ServiceLogsAgentDir

	prefix := ""
	if v, found := os.LookupEnv(prefixServiceTestRunIDEnv); found && v != "" {
		prefix = v
	}
	svcInfo.Test.RunID = common.CreateTestRunIDWithPrefix(prefix)

	if r.runTearDown || r.runTestsOnly {
		logger.Debug("Skip creating output directory")
	} else {
		outputDir, err := servicedeployer.CreateOutputDir(r.locationManager, svcInfo.Test.RunID)
		if err != nil {
			return servicedeployer.ServiceInfo{}, fmt.Errorf("could not create output dir for terraform deployer %w", err)
		}
		svcInfo.OutputDir = outputDir
	}

	svcInfo.Agent.Independent = false

	return svcInfo, nil
}

// TearDown method doesn't perform any global action as the "tear down" is executed per test case.
func (r *tester) TearDown(ctx context.Context) error {
	return nil
}

func (r *tester) tearDownTest(ctx context.Context, skipDeferCleanup bool) error {
	if !skipDeferCleanup && r.deferCleanup > 0 {
		logger.Debugf("waiting for %s before tearing down...", r.deferCleanup)
		select {
		case <-time.After(r.deferCleanup):
		case <-ctx.Done():
		}
	}

	// Avoid cancellations during cleanup.
	cleanupCtx := context.WithoutCancel(ctx)

	var merr multierror.Error

	// This handler should be run before shutting down Elastic Agents (agent deployer)
	// or services that could run agents like Custom Agents (service deployer)
	// or Kind deployer.
	if r.resetAgentPolicyHandler != nil {
		if err := r.resetAgentPolicyHandler(cleanupCtx); err != nil {
			merr = append(merr, err)
		}
		r.resetAgentPolicyHandler = nil
	}

	// Shutting down the service should be run one of the first actions
	// to ensure that resources created by terraform are deleted even if other
	// errors fail.
	if r.shutdownServiceHandler != nil {
		if err := r.shutdownServiceHandler(cleanupCtx); err != nil {
			merr = append(merr, err)
		}
		r.shutdownServiceHandler = nil
	}

	if r.resetAgentLogLevelHandler != nil {
		if err := r.resetAgentLogLevelHandler(cleanupCtx); err != nil {
			merr = append(merr, err)
		}
		r.resetAgentLogLevelHandler = nil
	}

	if r.removeAgentHandler != nil {
		if err := r.removeAgentHandler(cleanupCtx); err != nil {
			merr = append(merr, err)
		}
		r.removeAgentHandler = nil
	}

	if r.shutdownAgentHandler != nil {
		if err := r.shutdownAgentHandler(cleanupCtx); err != nil {
			merr = append(merr, err)
		}
		r.shutdownAgentHandler = nil
	}

	if r.deleteTestPolicyHandler != nil {
		if err := r.deleteTestPolicyHandler(cleanupCtx); err != nil {
			merr = append(merr, err)
		}
		r.deleteTestPolicyHandler = nil
	}

	if r.cleanTestScenarioHandler != nil {
		if err := r.cleanTestScenarioHandler(cleanupCtx); err != nil {
			merr = append(merr, err)
		}
		r.cleanTestScenarioHandler = nil
	}

	// Run after deleting the data streams of the test, so none of them is marked for rollover.
	if r.resetLogsDBColumnarHandler != nil {
		if err := r.resetLogsDBColumnarHandler(cleanupCtx); err != nil {
			merr = append(merr, err)
		}
		r.resetLogsDBColumnarHandler = nil
	}

	if len(merr) == 0 {
		return nil
	}
	return merr
}

func (r *tester) newResult(name string) *testrunner.ResultComposer {
	return testrunner.NewResultComposer(testrunner.TestResult{
		TestType:   TestType,
		Name:       name,
		Package:    r.testFolder.Package,
		DataStream: r.testFolder.DataStream,
	})
}

func (r *tester) run(ctx context.Context, stackConfig stack.Config) (results []testrunner.TestResult, err error) {
	result := r.newResult("(init)")

	// startTesting is the start of the last attempt of the test, so the agent
	// logs check below doesn't consider logs from previous failed attempts.
	var startTesting time.Time
	results, startTesting, err = r.runTestPerVariant(ctx, stackConfig, result, r.configFileName, r.serviceVariant)
	if err != nil {
		return results, err
	}

	// Every tester is in charge of just one test, so if there is no error,
	// then there should be just one result for tests. As an exception, there could
	// be two results if there is any issue checking Elastic Agent logs.
	if len(results) > 0 && results[0].Skipped != nil {
		logger.Debugf("Test skipped, avoid checking agent logs")
		return results, nil
	}

	tempDir, err := os.MkdirTemp("", "test-system-")
	if err != nil {
		return nil, fmt.Errorf("can't create temporal directory: %w", err)
	}
	defer os.RemoveAll(tempDir) //nolint:errcheck // best-effort cleanup of temp dir

	provider, err := stack.BuildProvider(stackConfig.Provider, r.profile)
	if err != nil {
		return nil, fmt.Errorf("failed to build stack provider: %w", err)
	}

	dumpOptions := stack.DumpOptions{
		Output:  tempDir,
		Profile: r.profile,
	}
	dump, err := provider.Dump(context.WithoutCancel(ctx), dumpOptions)
	if err != nil {
		return nil, fmt.Errorf("dump failed: %w", err)
	}

	logResults, err := r.checkAgentLogs(dump, startTesting, errorPatterns)
	if err != nil {
		return result.WithError(err)
	}
	results = append(results, logResults...)

	return results, nil
}

// errSetupFailed marks failures that happen while preparing the test scenario
// (policy creation, agent enrollment and assignment, service startup), before
// any data validation takes place. These failures are usually caused by
// transient issues in the environment, so tests failing this way can be
// re-attempted.
type errSetupFailed struct {
	err error
}

func (e errSetupFailed) Error() string {
	return fmt.Sprintf("test setup failed: %v", e.err)
}

func (e errSetupFailed) Unwrap() error {
	return e.err
}

// errServiceExited marks a test service that exited with a non-zero code
// while waiting for data. It unwraps to an ErrTestCaseFailed so it keeps
// being reported as a test case failure, as it has always been, but it is
// classified as a setup-phase environment failure for re-attempt purposes.
type errServiceExited struct {
	err testrunner.ErrTestCaseFailed
}

func (e errServiceExited) Error() string {
	return e.err.Error()
}

func (e errServiceExited) Unwrap() error {
	return e.err
}

// setupReattemptError classifies an error returned by prepareScenario. It
// returns errSetupFailed when the test can be re-attempted, and nil when the
// error is real test signal that must only be reported in the results.
//
// ErrTestCaseFailed from prepareScenario (e.g. waitForDocs timeout: no hits,
// assert.hit_count/min_count/fields_present not satisfied; or no data streams
// discovered) is never re-attempted. The only exception is the test service
// exiting unexpectedly (errServiceExited), which is an environment failure.
//
// validateTestScenario failures are never returned as Go errors, they are
// captured in result.FailureMsg via result.WithError, so there is no risk of
// re-attempting real validation failures here.
func setupReattemptError(err error) error {
	var svcExited errServiceExited
	if errors.As(err, &svcExited) {
		return errSetupFailed{err: err}
	}
	var tcf testrunner.ErrTestCaseFailed
	if errors.As(err, &tcf) {
		return nil
	}
	return errSetupFailed{err: err}
}

// runTestPerVariant runs the test for the given config file and variant,
// re-attempting it if it fails during setup. It also returns the time when the
// last attempt started, so callers only inspect logs produced by that attempt
// and not by previous, already torn down, failed attempts.
func (r *tester) runTestPerVariant(ctx context.Context, stackConfig stack.Config, result *testrunner.ResultComposer, cfgFile, variantName string) ([]testrunner.TestResult, time.Time, error) {
	var startTesting time.Time
	attempt := func() (partial []testrunner.TestResult, runErr, tdErr error) {
		startTesting = time.Now()

		svcInfo, err := r.createServiceInfo()
		if err != nil {
			partial, err := result.WithError(err)
			return partial, err, nil
		}

		configFile := filepath.Join(r.testFolder.Path, cfgFile)
		testConfig, err := newConfig(configFile, svcInfo, variantName)
		if err != nil {
			return nil, fmt.Errorf("unable to load system test case file '%s': %w", configFile, err), nil
		}
		logger.Debugf("Using config: %q", testConfig.Name())

		partial, err = r.runTest(ctx, testConfig, stackConfig, svcInfo)

		skipDeferCleanup := len(partial) > 0 && partial[0].Skipped != nil
		return partial, err, r.tearDownTest(ctx, skipDeferCleanup)
	}
	results, err := runWithSetupReattempts(ctx, r.setupReattempts, attempt)
	return results, startTesting, err
}

// runWithSetupReattempts runs a test attempt and, if it fails during the setup
// phase, tears it down and re-attempts it from scratch up to the given number
// of re-attempts. A test that eventually passes is annotated as flaky, so the
// instability remains visible even if it doesn't fail the run anymore.
func runWithSetupReattempts(ctx context.Context, reattempts int, attempt func() (partial []testrunner.TestResult, runErr, tdErr error)) ([]testrunner.TestResult, error) {
	maxAttempts := 1 + reattempts
	var setupFailures []string
	for attemptNum := 1; ; attemptNum++ {
		partial, err, tdErr := attempt()

		var finalSetupFailed bool
		var setupErr errSetupFailed
		if errors.As(err, &setupErr) {
			// Setup failures are already reported as part of the test results,
			// they are not returned as hard errors to the caller.
			err = nil

			// Re-attempt the test from scratch, but only if the failure didn't
			// come from a cancellation and the previous attempt could be torn
			// down, so the new attempt starts from a clean environment.
			if attemptNum < maxAttempts && ctx.Err() == nil && tdErr == nil {
				failure := fmt.Sprintf("attempt %d of %d failed during setup: %v", attemptNum, maxAttempts, setupErr.Unwrap())
				setupFailures = append(setupFailures, failure)
				logger.Warnf("re-attempting test (%s)", failure)
				continue
			}
			finalSetupFailed = true
		}
		if err != nil {
			return partial, err
		}
		if tdErr != nil {
			if finalSetupFailed {
				// Do not hide the setup failure behind the teardown error.
				return partial, fmt.Errorf("%w; additionally, failed to tear down runner: %w", setupErr, tdErr)
			}
			return partial, fmt.Errorf("failed to tear down runner: %w", tdErr)
		}

		// If the test finally passed after failing setup in previous attempts,
		// keep the flakiness visible in the results.
		if len(setupFailures) > 0 && len(partial) > 0 && testPassed(partial[0]) {
			partial[0].FlakyMsg = strings.Join(setupFailures, "; ")
		}
		return partial, nil
	}
}

func testPassed(result testrunner.TestResult) bool {
	return result.ErrorMsg == "" && result.FailureMsg == "" && result.Skipped == nil
}

func isSyntheticSourceModeEnabled(ctx context.Context, api *elasticsearch.API, dataStreamName string) (bool, error) {
	// We append a suffix so we don't use an existing resource, what may cause conflicts in old versions of
	// Elasticsearch, such as https://github.com/elastic/elasticsearch/issues/84256.
	resp, err := api.Indices.SimulateIndexTemplate(dataStreamName+"simulated",
		api.Indices.SimulateIndexTemplate.WithContext(ctx),
	)
	if err != nil {
		return false, fmt.Errorf("could not simulate index template for %s: %w", dataStreamName, err)
	}
	defer resp.Body.Close()

	if resp.IsError() {
		return false, fmt.Errorf("could not simulate index template for %s: %s", dataStreamName, resp.String())
	}

	var results struct {
		Template struct {
			Mappings struct {
				Source struct {
					Mode string `json:"mode"`
				} `json:"_source"`
			} `json:"mappings"`
			Settings struct {
				Index struct {
					Mode    string `json:"mode"`
					Mapping struct {
						Source struct {
							Mode string `json:"mode"`
						} `json:"source"`
					} `json:"mapping"`
				} `json:"index"`
			} `json:"settings"`
		} `json:"template"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		return false, fmt.Errorf("could not decode index template simulation response: %w", err)
	}

	// in 8.17.2 source mode definition is now under settings object
	if results.Template.Mappings.Source.Mode == "synthetic" || results.Template.Settings.Index.Mapping.Source.Mode == "synthetic" {
		return true, nil
	}

	// It seems that some index modes enable synthetic source mode even when it is not explicitly mentioned
	// in the mappings. So assume that when these index modes are used, the synthetic mode is also used.
	syntheticsIndexModes := []string{
		"logs", // Replaced in 8.15.0 with "logsdb", see https://github.com/elastic/elasticsearch/pull/111054
		"logsdb",
		"logsdb_columnar", // Validate search hits using fields, as for LogsDB.
		"time_series",
	}
	if slices.Contains(syntheticsIndexModes, results.Template.Settings.Index.Mode) {
		return true, nil
	}

	return false, nil
}

type hits struct {
	Source        []common.MapStr `json:"_source"`
	Fields        []common.MapStr `json:"fields"`
	IgnoredFields []string
	DegradedDocs  []common.MapStr
}

func (h hits) getDocs(syntheticsEnabled bool) []common.MapStr {
	if syntheticsEnabled {
		return h.Fields
	}
	return h.Source
}

func (h hits) size() int {
	return len(h.Source)
}

func (r *tester) getDocs(ctx context.Context, dataStream string) (*hits, error) {
	resp, err := r.esAPI.Search(
		r.esAPI.Search.WithContext(ctx),
		r.esAPI.Search.WithIndex(dataStream),
		r.esAPI.Search.WithSort("@timestamp:asc"),
		r.esAPI.Search.WithSize(elasticsearchQuerySize),
		r.esAPI.Search.WithSource("true"),
		r.esAPI.Search.WithBody(strings.NewReader(FieldsQuery)),
		r.esAPI.Search.WithIgnoreUnavailable(true),
	)
	if err != nil {
		return nil, fmt.Errorf("could not search data stream: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusServiceUnavailable && strings.Contains(resp.String(), "no_shard_available_action_exception") {
		// Index is being created, but no shards are available yet.
		// See https://github.com/elastic/elasticsearch/issues/65846
		return &hits{}, nil
	}
	if resp.IsError() {
		return nil, fmt.Errorf("failed to search docs for data stream %s: %s", dataStream, resp.String())
	}

	var results FieldsQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		return nil, fmt.Errorf("could not decode search results response: %w", err)
	}

	numHits := results.Hits.Total.Value
	if results.Error != nil {
		logger.Debugf("found %d hits in %s data stream: %s: %s Status=%d",
			numHits, dataStream, results.Error.Type, results.Error.Reason, results.Status)
	} else {
		logger.Debugf("found %d hits in %s data stream", numHits, dataStream)
	}

	var hits hits
	for _, hit := range results.Hits.Hits {
		hits.Source = append(hits.Source, hit.Source)
		hits.Fields = append(hits.Fields, hit.Fields)
	}
	for _, bucket := range results.Aggregations.AllIgnored.IgnoredFields.Buckets {
		hits.IgnoredFields = append(hits.IgnoredFields, bucket.Key)
	}
	hits.DegradedDocs = results.Aggregations.AllIgnored.IgnoredDocs.Hits.Hits

	return &hits, nil
}

type deprecationWarning struct {
	Level   string `json:"level"`
	Message string `json:"message"`
	URL     string `json:"url"`
	Details string `json:"details"`

	ResolveDuringRollingUpgrade bool `json:"resolve_during_rolling_upgrade"`

	index string
}

func (r *tester) getDeprecationWarnings(ctx context.Context, dataStream string) ([]deprecationWarning, error) {
	config, err := stack.LoadConfig(r.profile)
	if err != nil {
		return []deprecationWarning{}, fmt.Errorf("failed to load config from profile: %w", err)
	}
	if config.Provider == stack.ProviderServerless {
		logger.Tracef("Skip deprecation warnings validation in Serverless projects")
		// In serverless, there is no handler for this request. Ignore this validation.
		// Example of response: [400 Bad Request] {"error":"no handler found for uri [/metrics-elastic_package_registry.metrics-62481/_migration/deprecations] and method [GET]"}
		return []deprecationWarning{}, nil
	}
	resp, err := r.esAPI.Migration.Deprecations(
		r.esAPI.Migration.Deprecations.WithContext(ctx),
		r.esAPI.Migration.Deprecations.WithIndex(dataStream),
	)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusBadRequest {
		if config.Provider == stack.ProviderEnvironment {
			// Ignore errors in provider environment too, in this case it could also be a Serverless project.
			logger.Tracef("Ignored deprecation warnings bad request code error in provider environment, response: %s", resp.String())
			return []deprecationWarning{}, nil
		}
	}

	if resp.IsError() {
		return nil, fmt.Errorf("unexpected status code in response: %s", resp.String())
	}

	// Apart from index_settings, there are also cluster_settings, node_settings and ml_settings.
	// There is also a data_streams field in the response that is not documented and is empty.
	// Here we are interested only on warnings on index settings.
	var results struct {
		IndexSettings map[string][]deprecationWarning `json:"index_settings"`
	}
	err = json.NewDecoder(resp.Body).Decode(&results)
	if err != nil {
		return nil, fmt.Errorf("cannot decode response: %w", err)
	}

	var result []deprecationWarning
	for index, warnings := range results.IndexSettings {
		for _, warning := range warnings {
			warning.index = index
			result = append(result, warning)
		}
	}
	return result, nil
}

func (r *tester) checkDeprecationWarnings(stackVersion *semver.Version, warnings []deprecationWarning, configName string) []testrunner.TestResult {
	var results []testrunner.TestResult
	for _, warning := range warnings {
		if ignoredDeprecationWarning(stackVersion, warning) {
			continue
		}
		details := warning.Details
		if warning.index != "" {
			details = fmt.Sprintf("%s (index: %s)", details, warning.index)
		}
		tr := testrunner.TestResult{
			TestType:       TestType,
			Name:           "Deprecation warnings - " + configName,
			Package:        r.testFolder.Package,
			DataStream:     r.testFolder.DataStream,
			FailureMsg:     warning.Message,
			FailureDetails: details,
		}
		results = append(results, tr)
	}
	return results
}

func mustParseConstraint(c string) *semver.Constraints {
	constraint, err := semver.NewConstraint(c)
	if err != nil {
		panic(err)
	}
	return constraint
}

var ignoredWarnings = []struct {
	constraints *semver.Constraints
	pattern     *regexp.Regexp
}{
	{
		// This deprecation warning was introduced in 8.17.0 and fixed in Fleet in 8.17.2.
		// See https://github.com/elastic/kibana/pull/207133
		// Ignoring it because packages cannot do much about this on these versions.
		constraints: mustParseConstraint(`>=8.17.0,<8.17.2`),
		pattern:     regexp.MustCompile(`^Configuring source mode in mappings is deprecated and will be removed in future versions.`),
	},
}

func ignoredDeprecationWarning(stackVersion *semver.Version, warning deprecationWarning) bool {
	for _, rule := range ignoredWarnings {
		if rule.constraints != nil && !rule.constraints.Check(stackVersion) {
			continue
		}
		if rule.pattern.MatchString(warning.Message) {
			return true
		}
	}
	return false
}

// scenarioDataStream holds per-stream data for one data stream within a test scenario.
// A scenario always has at least one entry; dynamic_signal_types scenarios may have more.
type scenarioDataStream struct {
	dataStream          string
	indexTemplateName   string
	docs                []common.MapStr
	ignoredFields       []string
	degradedDocs        []common.MapStr
	syntheticEnabled    bool
	deprecationWarnings []deprecationWarning
}

type scenarioTest struct {
	policyTemplate    packages.PolicyTemplate
	kibanaPolicy      kibana.PackagePolicy
	dataStreamDataset string
	agent             agentdeployer.DeployedAgent
	startTestTime     time.Time
	// dataStreams holds one entry for standard scenarios and one-or-more for dynamic_signal_types.
	dataStreams []scenarioDataStream
}

func (r *tester) deleteDataStream(ctx context.Context, dataStream string) error {
	resp, err := r.esAPI.Indices.DeleteDataStream([]string{dataStream},
		r.esAPI.Indices.DeleteDataStream.WithContext(ctx),
		// APM connector rollup streams are hidden in ES; the default expand_wildcards=open
		// silently excludes them, so use "all" to ensure they are deleted too.
		r.esAPI.Indices.DeleteDataStream.WithExpandWildcards("all"),
	)
	if err != nil {
		return fmt.Errorf("delete request failed for data stream %s: %w", dataStream, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		// Data stream doesn't exist, there was nothing to do.
		return nil
	}
	if resp.IsError() {
		return fmt.Errorf("delete request failed for data stream %s: %s", dataStream, resp.String())
	}
	return nil
}

// setLogsDBColumnar reasserts the choice even when Fleet already reports the desired
// state so Fleet can reconcile a writer left behind by a previous failed toggle.
// When the choice differs from the prior installation setting, it registers a teardown
// handler and returns a pointer to the prior setting so --setup can persist it for --tear-down.
func (r *tester) setLogsDBColumnar(ctx context.Context, enabled bool) (*bool, error) {
	// Only setup owns the switch. Staged teardown restores the choice from service.json.
	if r.runTearDown || r.runTestsOnly {
		return nil, nil
	}
	pkgName := r.pkgManifest.Name
	pkg, err := r.kibanaClient.GetPackage(ctx, pkgName)
	if err != nil {
		return nil, fmt.Errorf("could not get package %s: %w", pkgName, err)
	}
	if pkg.InstallationInfo == nil {
		return nil, fmt.Errorf("missing installation info for %s", pkgName)
	}
	prior := pkg.InstallationInfo.LogsDBColumnarEnabled
	if prior && !enabled && !pkg.CanEnableLogsDBColumnar() {
		return nil, fmt.Errorf("cannot disable logsdb_columnar for %s: Fleet would reject restoring the saved opt-in, check the installed package readiness", pkgName)
	}
	var orig *bool
	if prior != enabled {
		// Register before calling Fleet: a failed response can still mean the server applied the change.
		r.registerLogsDBColumnarReset(pkgName, prior)
		orig = &prior
	}

	logger.Debugf("Setting logsdb_columnar index mode to %t for package %s...", enabled, pkgName)
	if err := r.kibanaClient.SetLogsDBColumnar(ctx, pkgName, enabled); err != nil {
		return nil, fmt.Errorf("configuring columnar mode before policy creation: %w", err)
	}
	return orig, nil
}

func (r *tester) registerLogsDBColumnarReset(pkgName string, restoreEnabled bool) {
	r.resetLogsDBColumnarHandler = func(ctx context.Context) error {
		logger.Debugf("Restoring logsdb_columnar index mode to %t for package %s...", restoreEnabled, pkgName)
		return r.kibanaClient.SetLogsDBColumnar(ctx, pkgName, restoreEnabled)
	}
}

// logsdbWriterPollInterval is the wait between data stream reads while a lazy rollover is pending.
var logsdbWriterPollInterval = time.Second

// logsdbWriterSettleTimeout bounds how long a pending lazy rollover is waited for.
var logsdbWriterSettleTimeout = 30 * time.Second

// A rollover keeps old generations readable; only the settled current writer must match.
func checkLogsDBColumnarIndexMode(ctx context.Context, api *elasticsearch.API, dataStream string, enabled bool) error {
	if dataStreamDataType(dataStream) != "logs" {
		return nil
	}

	// Fleet can leave a lazy rollover pending (for example after a reinstall); the next write
	// settles it. Keep reading while it is pending, and report the last state otherwise.
	ctx, cancel := context.WithTimeout(ctx, logsdbWriterSettleTimeout)
	defer cancel()
	for ctx.Err() == nil {
		err := readLogsDBWriter(ctx, api, dataStream, enabled)
		if ctx.Err() != nil {
			break
		}
		if !errors.Is(err, errLogsDBWriterPending) {
			return err
		}
		select {
		case <-time.After(logsdbWriterPollInterval):
		case <-ctx.Done():
		}
	}
	return fmt.Errorf("no settled write index for data stream %s: %w", dataStream, ctx.Err())
}

var errLogsDBWriterPending = errors.New("no settled write index")

func readLogsDBWriter(ctx context.Context, api *elasticsearch.API, dataStream string, enabled bool) error {
	resp, err := api.Indices.GetDataStream(
		api.Indices.GetDataStream.WithContext(ctx),
		api.Indices.GetDataStream.WithName(dataStream),
	)
	if err != nil {
		return fmt.Errorf("could not get data stream %s: %w", dataStream, err)
	}
	defer resp.Body.Close()
	if resp.IsError() {
		return fmt.Errorf("could not get data stream %s: %s", dataStream, resp.String())
	}

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("could not read data stream %s: %w", dataStream, err)
	}
	return validateLogsDBWriter(payload, dataStream, enabled)
}

func validateLogsDBWriter(payload []byte, dataStream string, enabled bool) error {
	var body struct {
		DataStreams []struct {
			Name    string `json:"name"`
			Pending bool   `json:"rollover_on_write"`
			Indices []struct {
				IndexName string `json:"index_name"`
				IndexMode string `json:"index_mode"`
			} `json:"indices"`
		} `json:"data_streams"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return fmt.Errorf("could not decode data stream %s: %w", dataStream, err)
	}
	if len(body.DataStreams) != 1 || body.DataStreams[0].Name != dataStream {
		return fmt.Errorf("expected exactly one matching data stream %s", dataStream)
	}
	ds := body.DataStreams[0]
	if ds.Pending || len(ds.Indices) == 0 {
		return fmt.Errorf("%w for data stream %s", errLogsDBWriterPending, dataStream)
	}
	writer := ds.Indices[len(ds.Indices)-1]
	if strings.TrimSpace(writer.IndexName) == "" {
		return fmt.Errorf("missing writer name for data stream %s", dataStream)
	}
	if (enabled && writer.IndexMode == "logsdb_columnar") || (!enabled && (writer.IndexMode == "logsdb" || writer.IndexMode == "standard")) {
		return nil
	}
	return testrunner.ErrTestCaseFailed{
		Reason:  fmt.Sprintf("expected logsdb_columnar=%t on the writer for data stream %s", enabled, dataStream),
		Details: fmt.Sprintf("%s (index mode %q)", writer.IndexName, writer.IndexMode),
	}
}

// discoveredDataStream contains the information retrieved from ES for a single
// data stream during dynamic_signal_types discovery.
type discoveredDataStream struct {
	name          string
	indexTemplate string
}

// dataStreamDataType returns the data type prefix of a data stream name —
// the segment before the first "-" (e.g. "logs" from "logs-sqlserverreceiver.otel-default").
func dataStreamDataType(name string) string {
	dataType, _, _ := strings.Cut(name, "-")
	return dataType
}

// searchDataStreams queries ES for all data streams matching the given wildcard patterns.
// Multiple patterns are joined with "," to use ES native multi-pattern syntax.
// The caller is responsible for constructing the patterns, e.g. "*-{dataset}-{namespace}".
func (r *tester) searchDataStreams(ctx context.Context, patterns []string) ([]discoveredDataStream, error) {
	pattern := strings.Join(patterns, ",")
	resp, err := r.esAPI.Indices.GetDataStream(
		r.esAPI.Indices.GetDataStream.WithContext(ctx),
		r.esAPI.Indices.GetDataStream.WithName(pattern),
		// APM connector rollup streams are hidden in ES; the default expand_wildcards=open
		// silently excludes them, so use "all" to find them too.
		r.esAPI.Indices.GetDataStream.WithExpandWildcards("all"),
	)
	if err != nil {
		return nil, fmt.Errorf("data stream discovery request failed (pattern: %s): %w", pattern, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.IsError() {
		return nil, fmt.Errorf("data stream discovery request failed (pattern: %s): %s", pattern, resp.String())
	}

	var body struct {
		DataStreams []struct {
			Name     string `json:"name"`
			Template string `json:"template"`
		} `json:"data_streams"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("failed to decode data stream discovery response: %w", err)
	}

	result := make([]discoveredDataStream, 0, len(body.DataStreams))
	for _, ds := range body.DataStreams {
		result = append(result, discoveredDataStream{
			name:          ds.Name,
			indexTemplate: ds.Template,
		})
	}
	return result, nil
}

// discoverDataStreams polls Elasticsearch for data streams matching patterns until there is at least
// one match and the stream count has stayed the same for waitForDynamicStreamsStable.
func (r *tester) discoverDataStreams(ctx context.Context, config *testConfig, patterns []string) ([]discoveredDataStream, error) {
	waitForDataTimeout := waitForDataDefaultTimeout
	if config.WaitForDataTimeout > 0 {
		waitForDataTimeout = config.WaitForDataTimeout
	}

	waitForStableDuration := waitForDynamicStreamsStableDefaultDuration
	if config.WaitForDynamicStreamsStable > 0 {
		waitForStableDuration = config.WaitForDynamicStreamsStable
	}
	period := dataStreamDiscoveryPollInterval
	initialPollCount := wait.PollBudget(waitForStableDuration, period)

	var currentStreams []discoveredDataStream
	pollCount := initialPollCount

	streamNames := func() []string {
		names := make([]string, len(currentStreams))
		for i, s := range currentStreams {
			names[i] = s.name
		}
		return names
	}

	patternDisplay := strings.Join(patterns, ",")

	logger.Debugf("Waiting for data streams matching %s (timeout: %s, or results are stable for: %s)...",
		patternDisplay, waitForDataTimeout, waitForStableDuration)

	passed, err := wait.UntilTrue(ctx, func(ctx context.Context) (bool, error) {
		streams, err := r.searchDataStreams(ctx, patterns)
		if err != nil {
			return false, err
		}
		if len(streams) == 0 {
			return false, nil
		}
		if len(streams) != len(currentStreams) {
			pollCount = initialPollCount
		} else {
			pollCount--
		}
		currentStreams = streams
		return pollCount == 0, nil
	}, period, waitForDataTimeout)

	if err != nil {
		return nil, err
	}
	if !passed && len(currentStreams) == 0 {
		return nil, testrunner.ErrTestCaseFailed{Reason: fmt.Sprintf("no data streams matching %s appeared within %s", patternDisplay, waitForDataTimeout)}
	}
	if passed {
		logger.Debugf("Discovery finished; found %d data stream(s) matching %s: %s", len(currentStreams), patternDisplay, strings.Join(streamNames(), ", "))
	}
	return currentStreams, nil
}

// verifyDataStream waits for documents to arrive in a single data stream, checks the service
// exit code, fetches deprecation warnings, and checks synthetic source mode. All results are
// written directly into the sds struct.
func (r *tester) verifyDataStream(ctx context.Context, config *testConfig, service servicedeployer.DeployedService, sds *scenarioDataStream) error {
	hits, waitErr := r.waitForDocs(ctx, config, sds.dataStream)

	// before checking "waitErr" error, it is necessary to check if the service has finished
	// with an error, to report it as a test case failed
	if service != nil && config.Service != "" && !config.IgnoreServiceError {
		exited, code, err := service.ExitCode(ctx, config.Service)
		if err != nil && !errors.Is(err, servicedeployer.ErrNotSupported) {
			return err
		}
		if exited && code > 0 {
			return errServiceExited{err: testrunner.ErrTestCaseFailed{Reason: fmt.Sprintf("the test service %s unexpectedly exited with code %d", config.Service, code)}}
		}
	}

	if waitErr != nil {
		return waitErr
	}

	warnings, err := r.getDeprecationWarnings(ctx, sds.dataStream)
	if err != nil {
		return fmt.Errorf("failed to get deprecation warnings for data stream %s: %w", sds.dataStream, err)
	}
	logger.Debugf("Found %d deprecation warnings for data stream %s", len(warnings), sds.dataStream)
	sds.deprecationWarnings = append(sds.deprecationWarnings, warnings...)

	logger.Debugf("Check whether or not synthetic source mode is enabled (data stream %s)...", sds.dataStream)
	syntheticEnabled, err := isSyntheticSourceModeEnabled(ctx, r.esAPI, sds.dataStream)
	if err != nil {
		return fmt.Errorf("failed to check if synthetic source mode is enabled for data stream %s: %w", sds.dataStream, err)
	}
	logger.Debugf("Data stream %s has synthetic source mode enabled: %t", sds.dataStream, syntheticEnabled)

	sds.syntheticEnabled = syntheticEnabled
	sds.docs = hits.getDocs(syntheticEnabled)
	sds.ignoredFields = hits.IgnoredFields
	sds.degradedDocs = hits.DegradedDocs
	return nil
}

func (r *tester) loadScenarioState() (ServiceState, error) {
	state, err := readServiceStateData(r.serviceStateFilePath)
	if err != nil {
		return ServiceState{}, fmt.Errorf("failed to read service setup data: %w", err)
	}
	if r.runTearDown && state.OrigLogsDBColumnar != nil {
		r.registerLogsDBColumnarReset(r.pkgManifest.Name, *state.OrigLogsDBColumnar)
	}
	return state, nil
}

func (r *tester) prepareScenario(ctx context.Context, config *testConfig, stackConfig stack.Config, svcInfo servicedeployer.ServiceInfo) (*scenarioTest, error) {
	serviceOptions := r.createServiceOptions(config.ServiceVariantName, config.Deployer)

	var err error
	var serviceStateData ServiceState
	if r.runSetup {
		err = r.createServiceStateDir()
		if err != nil {
			return nil, fmt.Errorf("failed to create setup services dir: %w", err)
		}
	}
	scenario := scenarioTest{}

	if r.runTearDown || r.runTestsOnly {
		serviceStateData, err = r.loadScenarioState()
		if err != nil {
			return nil, err
		}
	}

	serviceOptions.DeployIndependentAgent = r.runIndependentElasticAgent
	policyTemplateName := config.PolicyTemplate
	if policyTemplateName == "" {
		policyTemplateName, err = packages.FindPolicyTemplateForInput(r.pkgManifest, r.dataStreamManifest, config.Input)
		if err != nil {
			return nil, fmt.Errorf("failed to determine the associated policy_template: %w", err)
		}
	}

	policyTemplate, err := packages.SelectPolicyTemplateByName(r.pkgManifest.PolicyTemplates, policyTemplateName)
	if err != nil {
		return nil, fmt.Errorf("failed to find the selected policy_template: %w", err)
	}
	scenario.policyTemplate = policyTemplate
	// For integration packages with composable inputs the source manifest carries unresolved
	// "package:" references, so policyTemplate.Input is empty even when the effective input
	// type is "otelcol". Resolve it from the built tree so otelcol-specific behaviour
	// (e.g. the .otel dataset suffix) works correctly for composable integrations.
	if scenario.policyTemplate.Input == "" {
		if resolved := r.resolveEffectiveInputType(policyTemplateName, config.Input); resolved != "" {
			scenario.policyTemplate.Input = resolved
		}
	}

	policyToEnrollOrCurrent, policyToTest, err := r.createOrGetKibanaPolicies(ctx, serviceStateData, stackConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create kibana policies: %w", err)
	}

	agentDeployed, agentInfo, err := r.setupAgent(ctx, config, serviceStateData, policyToEnrollOrCurrent)
	if err != nil {
		return nil, err
	}

	scenario.agent = agentDeployed

	if agentDeployed != nil {
		// The Elastic Agent created in `r.setupAgent` needs to be retrieved just after starting it, to ensure
		// it can be removed and unenrolled if the service fails to start.
		// This function must also be called after setting the service (r.setupService), since there are other
		// deployers like custom agents or kubernetes deployer that create new Elastic Agents too that needs to
		// be retrieved too.
		_, err := r.checkEnrolledAgents(ctx, agentInfo, svcInfo)
		if err != nil {
			return nil, fmt.Errorf("can't check enrolled agents: %w", err)
		}
	}

	service, svcInfo, err := r.setupService(ctx, config, serviceOptions, svcInfo, agentInfo, agentDeployed, policyToEnrollOrCurrent, serviceStateData)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if serviceOptions.DeployerName == "" && (errors.Is(err, os.ErrNotExist) || service == nil) {
		// If the service deployer is not defined, it means that the test does not require a service deployer.
		// Just valid when the deployer setting is not defined in the test config.
		logger.Debugf("No service deployer defined for this test")
	}

	// Reload test config with ctx variable substitution.
	config, err = newConfig(config.Path, svcInfo, serviceOptions.Variant)
	if err != nil {
		return nil, fmt.Errorf("unable to reload system test case configuration: %w", err)
	}

	// store the time just before adding the Test Policy, this time will be used to check
	// the agent logs from that time onwards to avoid possible previous errors present in logs
	scenario.startTestTime = time.Now()

	logger.Debug("adding package data stream to test policy...")
	dsName := ""
	if r.dataStreamManifest != nil {
		dsName = r.dataStreamManifest.Name
	}
	policy, dsType, dsDataset, err := buildPackagePolicy(policyToTest, policyTemplate.Name, dsName, config.Input, config.Vars, config.DataStream.Vars, policyToTest.Namespace, r.packageRoot)
	if err != nil {
		return nil, fmt.Errorf("could not create package data stream: %w", err)
	}
	// Before adding the package policy, so the data streams of the test are created in this mode.
	// With --no-provision it was already done by --setup.
	if (config.LogsDBColumnar == nil) != (r.logsdbColumnar == nil) || (config.LogsDBColumnar != nil && *config.LogsDBColumnar != *r.logsdbColumnar) {
		return nil, fmt.Errorf("logsdb_columnar must be a static test setting")
	}
	var origLogsDBColumnar *bool
	if config.LogsDBColumnar != nil {
		origLogsDBColumnar, err = r.setLogsDBColumnar(ctx, *config.LogsDBColumnar)
		if err != nil {
			return nil, err
		}
	}
	if r.runTearDown {
		logger.Debug("Skip adding data stream config to policy")
	} else {
		if _, err := r.kibanaClient.CreatePackagePolicy(ctx, policy, config.PolicyAPIFormat); err != nil {
			return nil, fmt.Errorf("could not add data stream config to policy: %w", err)
		}
	}

	scenario.kibanaPolicy = policy
	scenario.dataStreamDataset = dsDataset

	r.cleanTestScenarioHandler = func(ctx context.Context) error {
		logger.Debugf("Deleting data streams for test %s in namespace %s", r.configFileName, policy.Namespace)
		pattern := fmt.Sprintf("*-*-%s", policy.Namespace)
		if err := r.deleteDataStream(ctx, pattern); err != nil {
			return fmt.Errorf("failed to delete data streams for test %s in namespace %s: %w", r.configFileName, policy.Namespace, err)
		}
		return nil
	}

	// While there could be created Elastic Agents within `setupService()` (custom agents and k8s agents),
	// this "checkEnrolledAgents" call must be duplicated here after creating the service too. This will
	// ensure to get the right Enrolled Elastic Agent too.
	agent, err := r.checkEnrolledAgents(ctx, agentInfo, svcInfo)
	if err != nil {
		return nil, fmt.Errorf("can't check enrolled agents: %w", err)
	}

	// FIXME: running per stages does not work when multiple agents are created
	origAgent, origPolicy, err := r.setupAgentHandlers(ctx, agent, scenario, serviceStateData)
	if err != nil {
		return nil, err
	}

	if err := r.finalizeScenario(ctx, &scenario, finalizeScenarioOpts{
		config:                  config,
		service:                 service,
		agent:                   agent,
		policyToTest:            policyToTest,
		policyToEnrollOrCurrent: policyToEnrollOrCurrent,
		dsType:                  dsType,
		dsDataset:               dsDataset,
		policy:                  policy,
		origPolicy:              origPolicy,
		origAgent:               origAgent,
		agentInfo:               agentInfo,
		svcInfo:                 svcInfo,
		origLogsDBColumnar:      origLogsDBColumnar,
	}); err != nil {
		return nil, err
	}

	return &scenario, nil
}

// setupAgentHandlers resolves the original policy and log level for the agent,
// registers the reset handlers, and returns the stored agent pointer and original policy.
func (r *tester) setupAgentHandlers(ctx context.Context, agent *kibana.Agent, scenario scenarioTest, serviceStateData ServiceState) (*kibana.Agent, kibana.Policy, error) {
	var origPolicy kibana.Policy
	if r.runTearDown {
		origPolicy = serviceStateData.OrigPolicy
		logger.Debugf("Got orig policy from file: %q - %q", origPolicy.Name, origPolicy.ID)
	} else {
		// Store previous agent policy assigned to the agent
		origPolicy = kibana.Policy{
			ID:       agent.PolicyID,
			Revision: agent.PolicyRevision,
		}
	}

	r.resetAgentPolicyHandler = func(ctx context.Context) error {
		if r.runSetup {
			// it should be kept the same policy just when system tests are
			// triggered with the flags for running setup stage (--setup)
			return nil
		}

		// RunTestOnly step (--no-provision) should also reassign back the previous (original) policy
		// even with independent Elastic Agents, since this step creates a new test policy each execution.
		// Moreover, ensure there is no agent service deployer (deprecated) being used.
		if scenario.agent != nil && r.runIndependentElasticAgent && !r.runTestsOnly {
			return nil
		}

		logger.Debug("reassigning original policy back to agent...")
		if err := r.kibanaClient.AssignPolicyToAgent(ctx, *agent, origPolicy); err != nil {
			return fmt.Errorf("error reassigning original policy to agent: %w", err)
		}
		return nil
	}

	origLogLevel := ""
	if r.runTearDown {
		logger.Debug("Skip assigning log level debug to agent")
		origLogLevel = serviceStateData.Agent.LocalMetadata.Elastic.Agent.LogLevel
	} else {
		logger.Debug("Set Debug log level to agent")
		origLogLevel = agent.LocalMetadata.Elastic.Agent.LogLevel
		if err := r.kibanaClient.SetAgentLogLevel(ctx, agent.ID, "debug"); err != nil {
			return nil, kibana.Policy{}, fmt.Errorf("error setting log level debug for agent %s: %w", agent.ID, err)
		}
	}
	r.resetAgentLogLevelHandler = func(ctx context.Context) error {
		if r.runTestsOnly || r.runSetup {
			return nil
		}

		// No need to reset agent log level when running independent Elastic Agents
		// since the Elastic Agent is going to be removed/uninstalled.
		// Moreover, ensure there is no agent service deployer (deprecated) being used.
		if scenario.agent != nil && r.runIndependentElasticAgent {
			return nil
		}

		logger.Debugf("reassigning original log level %q back to agent...", origLogLevel)

		if err := r.kibanaClient.SetAgentLogLevel(ctx, agent.ID, origLogLevel); err != nil {
			return fmt.Errorf("error reassigning original log level to agent: %w", err)
		}
		return nil
	}

	return agent, origPolicy, nil
}

type finalizeScenarioOpts struct {
	config                  *testConfig
	service                 servicedeployer.DeployedService
	agent                   *kibana.Agent
	policyToTest            *kibana.Policy
	policyToEnrollOrCurrent *kibana.Policy
	dsType                  string
	dsDataset               string
	policy                  kibana.PackagePolicy
	origPolicy              kibana.Policy
	origAgent               *kibana.Agent
	agentInfo               agentdeployer.AgentInfo
	svcInfo                 servicedeployer.ServiceInfo
	origLogsDBColumnar      *bool
}

// finalizeScenario assigns the policy to the agent, signals the service if needed,
// discovers and verifies data streams, and persists setup state when running in setup mode.
// When r.runTearDown is true only the agent-assignment skip and service signal are evaluated,
// then it returns early without modifying the scenario's data streams.
func (r *tester) finalizeScenario(ctx context.Context, scenario *scenarioTest, opts finalizeScenarioOpts) error {
	if r.runTearDown {
		logger.Debug("Skip assigning package data stream to agent")
	} else {
		policyWithDataStream, err := r.kibanaClient.GetPolicy(ctx, opts.policyToTest.ID)
		if err != nil {
			return fmt.Errorf("could not read the policy with data stream: %w", err)
		}

		logger.Debug("assigning package data stream to agent...")
		if err := r.kibanaClient.AssignPolicyToAgent(ctx, *opts.agent, *policyWithDataStream); err != nil {
			return fmt.Errorf("could not assign policy to agent: %w", err)
		}
	}

	// Signal to the service that the agent is ready (policy is assigned).
	if opts.service != nil && opts.config.ServiceNotifySignal != "" {
		if err := opts.service.Signal(ctx, opts.config.ServiceNotifySignal); err != nil {
			return fmt.Errorf("failed to notify test service: %w", err)
		}
	}

	if r.runTearDown {
		return nil
	}

	var err error
	scenario.dataStreams, err = r.buildDataStreamScenarios(ctx, opts.dsType, opts.dsDataset, opts.policy.Namespace, scenario.policyTemplate, opts.config)
	if err != nil {
		return err
	}

	dataStreamNames := make([]string, len(scenario.dataStreams))
	for i, sds := range scenario.dataStreams {
		dataStreamNames[i] = sds.dataStream
	}
	logger.Debugf("Testing %d data stream(s): %s", len(scenario.dataStreams), strings.Join(dataStreamNames, ", "))

	for i := range scenario.dataStreams {
		if err := r.verifyDataStream(ctx, opts.config, opts.service, &scenario.dataStreams[i]); err != nil {
			return err
		}
	}

	if r.runSetup {
		if err := writeScenarioState(opts, r.serviceStateFilePath); err != nil {
			return err
		}
	}

	return nil
}

// buildDataStreamScenarios determines the set of data streams to test for a given scenario.
// When policyTemplate.DynamicSignalTypes is true or is an otelcol input with type "traces", data streams are discovered dynamically
// via ES polling. If SignalTypes is empty, a full wildcard pattern is used; otherwise one
// pattern per signal type is built and all are sent to ES in a single request.
// When DynamicSignalTypes is false, a single stream is built from dsType, dsDataset, and namespace.
func (r *tester) buildDataStreamScenarios(ctx context.Context, dsType, dsDataset, namespace string, policyTemplate packages.PolicyTemplate, config *testConfig) ([]scenarioDataStream, error) {
	canHaveMultipleDataStreams := policyTemplate.DynamicSignalTypes || (policyTemplate.Input == otelCollectorInputName && policyTemplate.Type == "traces")

	if canHaveMultipleDataStreams {
		var patterns []string
		if len(config.SignalTypes) == 0 {
			patterns = []string{fmt.Sprintf("*-*-%s", namespace)}
		} else {
			for _, st := range config.SignalTypes {
				patterns = append(patterns, fmt.Sprintf("%s-*-%s", st, namespace))
			}
		}
		discovered, err := r.discoverDataStreams(ctx, config, patterns)
		if err != nil {
			return nil, err
		}
		discovered = filterOtelAPMRollupDataStreams(discovered)
		if len(discovered) == 0 {
			return nil, testrunner.ErrTestCaseFailed{Reason: fmt.Sprintf("no data streams matching %s remained after filtering", strings.Join(patterns, ","))}
		}
		scenarios := make([]scenarioDataStream, len(discovered))
		for i, dsd := range discovered {
			scenarios[i] = scenarioDataStream{
				dataStream:        dsd.name,
				indexTemplateName: dsd.indexTemplate,
			}
		}
		return scenarios, nil
	}
	return []scenarioDataStream{{
		dataStream:        BuildDataStreamName(dsType, dsDataset, namespace, policyTemplate),
		indexTemplateName: buildIndexTemplateName(dsType, dsDataset),
	}}, nil
}

// buildIndexTemplateName builds the expected index template name that is installed in Elasticsearch
func buildIndexTemplateName(dsType, dsDataset string) string {
	return fmt.Sprintf("%s-%s", dsType, dsDataset)
}

// apmRollupDataStreamPattern matches data streams generated by the APM connector as
// time-rollup aggregations (e.g. metrics-service_destination.1m.otel-<namespace>).
// These are not produced directly by the OTel receiver and should not be validated
// as part of the package's system tests.
// Other signal types (logs-*, traces-*) may need adding here if future APM connector
// versions generate rollup streams of those types.
var apmRollupDataStreamPattern = regexp.MustCompile(`^metrics-.*\.(1m|10m|60m)\.otel-`)

// filterOtelAPMRollupDataStreams removes APM connector-generated rollup data streams
// from the discovered list. It logs an info message for each filtered stream.
func filterOtelAPMRollupDataStreams(streams []discoveredDataStream) []discoveredDataStream {
	return slices.DeleteFunc(streams, func(s discoveredDataStream) bool {
		if apmRollupDataStreamPattern.MatchString(s.name) {
			logger.Infof("Skipping APM connector-generated data stream %q", s.name)
			return true
		}
		return false
	})
}

// appendOtelcolAgentDatasetSuffix returns baseDataset + ".otel". Elastic Agent appends this
// routing suffix to the Fleet data_stream.dataset value for input packages that use the
// otelcol input; Fleet and elastic-package policy builders do not add it. System tests model
// the agent here when building Elasticsearch data stream names and expected document datasets.
// Configure data_stream.dataset as the base name only (without ".otel"); if the policy value
// already ends in ".otel", Elasticsearch will see a double suffix (...otel.otel).
func appendOtelcolAgentDatasetSuffix(baseDataset string) string {
	return baseDataset + "." + otelSuffixDataset
}

// BuildDataStreamName builds the expected data stream name that is installed in Elasticsearch
// when the package data stream is added to the policy. For otelcol inputs (regardless of
// package type), the name includes the ".otel" suffix that Elastic Agent adds (see appendOtelcolAgentDatasetSuffix).
func BuildDataStreamName(dsType, dsDataset, namespace string, policyTemplate packages.PolicyTemplate) string {
	dataset := dsDataset
	if policyTemplate.Input == otelCollectorInputName {
		dataset = appendOtelcolAgentDatasetSuffix(dataset)
	}
	return fmt.Sprintf("%s-%s-%s", dsType, dataset, namespace)
}

// createOrGetKibanaPolicies creates the Kibana policies required for testing.
// It creates two policies, one for enrolling the agent (policyToEnroll) and another one
// for testing purposes (policyToTest) where the package data stream is added.
// In case the tester is running with --teardown or --no-provision flags, then the policies
// are read from the service state file created in the setup stage.
func (r *tester) createOrGetKibanaPolicies(ctx context.Context, serviceStateData ServiceState, stackConfig stack.Config) (*kibana.Policy, *kibana.Policy, error) {
	// Configure package (single data stream) via Fleet APIs.
	testTime := time.Now().Format("20060102T15:04:05Z")
	var policyToTest, policyCurrent, policyToEnroll *kibana.Policy
	var err error

	if r.runTearDown || r.runTestsOnly {
		policyCurrent = &serviceStateData.CurrentPolicy
		policyToEnroll = &serviceStateData.EnrollPolicy
		logger.Debugf("Got current policy from file: %q - %q", policyCurrent.Name, policyCurrent.ID)
	} else {
		// Created a specific Agent Policy to enrolling purposes
		// There are some issues when the stack is running for some time,
		// agents cannot enroll with the default policy
		// This enroll policy must be created even if independent Elastic Agents are not used. Agents created
		// in Kubernetes or Custom Agents require this enroll policy too (service deployer).
		logger.Debug("creating enroll policy...")
		policyEnroll := kibana.Policy{
			Name:        fmt.Sprintf("ep-test-system-enroll-%s-%s-%s-%s-%s", r.testFolder.Package, r.testFolder.DataStream, r.serviceVariant, r.configFileName, testTime),
			Description: fmt.Sprintf("test policy created by elastic-package to enroll agent for data stream %s/%s", r.testFolder.Package, r.testFolder.DataStream),
			Namespace:   common.CreateTestRunID(),
		}

		policyToEnroll, err = r.kibanaClient.CreatePolicy(ctx, policyEnroll)
		if err != nil {
			return nil, nil, fmt.Errorf("could not create test policy: %w", err)
		}
	}

	r.deleteTestPolicyHandler = func(ctx context.Context) error {
		// ensure that policyToEnroll policy gets deleted if the execution receives a signal
		// before creating the test policy
		// This handler is going to be redefined after creating the test policy
		if r.runTestsOnly {
			return nil
		}
		if err := r.kibanaClient.DeletePolicy(ctx, policyToEnroll.ID); err != nil {
			return fmt.Errorf("error cleaning up test policy: %w", err)
		}
		return nil
	}

	if r.runTearDown {
		// required to assign the policy stored in the service state file
		// so data stream related to this Agent Policy can be obtained (and deleted)
		// in the cleanTestScenarioHandler handler
		policyToTest = policyCurrent
	} else {
		// Create a specific Agent Policy just for testing this test.
		// This allows us to ensure that the Agent Policy used for testing is
		// assigned to the agent with all the required changes (e.g. Package DataStream)
		logger.Debug("creating test policy...")
		policy := kibana.Policy{
			Name:        fmt.Sprintf("ep-test-system-%s-%s-%s-%s-%s", r.testFolder.Package, r.testFolder.DataStream, r.serviceVariant, r.configFileName, testTime),
			Description: fmt.Sprintf("test policy created by elastic-package test system for data stream %s/%s", r.testFolder.Package, r.testFolder.DataStream),
			Namespace:   common.CreateTestRunID(),
			Overrides:   r.kibanaPolicyOverrides,
		}
		// Assign the data_output_id to the agent policy to configure the output to logstash. The value is inferred from stack/_static/kibana.yml.tmpl
		// TODO: Migrate from stack.logstash_enabled to the stack config.
		if r.profile.Config("stack.logstash_enabled", "false") == "true" {
			policy.DataOutputID = "fleet-logstash-output"
		}
		if stackConfig.OutputID != "" {
			policy.DataOutputID = stackConfig.OutputID
		}
		policyToTest, err = r.kibanaClient.CreatePolicy(ctx, policy)
		if err != nil {
			return nil, nil, fmt.Errorf("could not create test policy: %w", err)
		}
	}

	r.deleteTestPolicyHandler = func(ctx context.Context) error {
		logger.Debug("deleting test policies...")
		if err := r.kibanaClient.DeletePolicy(ctx, policyToTest.ID); err != nil {
			return fmt.Errorf("error cleaning up test policy: %w", err)
		}
		if r.runTestsOnly {
			return nil
		}
		if err := r.kibanaClient.DeletePolicy(ctx, policyToEnroll.ID); err != nil {
			return fmt.Errorf("error cleaning up test policy: %w", err)
		}
		return nil
	}

	if r.runTearDown || r.runTestsOnly {
		// required to return "policyCurrent" policy in order to be able select the right agent in `checkEnrolledAgents` when
		// using independent agents or custom/kubernetes agents since policy data is set into `agentInfo` variable`
		return policyCurrent, policyToTest, nil
	}

	// policyToEnroll is used in both independent agents and agents created by servicedeployer (custom or kubernetes agents)
	return policyToEnroll, policyToTest, nil
}

func (r *tester) setupService(ctx context.Context, config *testConfig, serviceOptions servicedeployer.FactoryOptions, svcInfo servicedeployer.ServiceInfo, agentInfo agentdeployer.AgentInfo, agentDeployed agentdeployer.DeployedAgent, policy *kibana.Policy, state ServiceState) (servicedeployer.DeployedService, servicedeployer.ServiceInfo, error) {
	logger.Info("Setting up service...")
	if r.runTearDown || r.runTestsOnly {
		svcInfo.Test.RunID = state.ServiceRunID
		svcInfo.OutputDir = state.ServiceOutputDir
	}

	// By default using agent running in the Elastic stack
	svcInfo.AgentNetworkName = stack.Network(r.profile)
	if agentDeployed != nil {
		svcInfo.AgentNetworkName = agentInfo.NetworkName
	}

	// Set the right folder for logs except for custom agents that are still deployed using "servicedeployer"
	if r.runIndependentElasticAgent && agentDeployed != nil {
		svcInfo.Logs.Folder.Local = agentInfo.Logs.Folder.Local
	}

	// In case of custom or kubernetes agents (servicedeployer) it is needed also the Agent Policy created
	// for each test execution
	serviceOptions.PolicyName = policy.Name

	if config.Service != "" {
		svcInfo.Name = config.Service
	}

	serviceDeployer, err := servicedeployer.Factory(serviceOptions)
	if err != nil {
		return nil, svcInfo, fmt.Errorf("could not create service runner: %w", err)
	}
	if serviceDeployer == nil {
		return nil, svcInfo, nil
	}

	service, err := serviceDeployer.SetUp(ctx, svcInfo)
	if err != nil {
		return nil, svcInfo, fmt.Errorf("could not setup service: %w", err)
	}

	r.shutdownServiceHandler = func(ctx context.Context) error {
		if r.runTestsOnly {
			return nil
		}
		if service == nil {
			return nil
		}
		logger.Info("Tearing down service...")
		if err := service.TearDown(ctx); err != nil {
			return fmt.Errorf("error tearing down service: %w", err)
		}

		return nil
	}

	return service, service.Info(), nil
}

func (r *tester) setupAgent(ctx context.Context, config *testConfig, state ServiceState, policy *kibana.Policy) (agentdeployer.DeployedAgent, agentdeployer.AgentInfo, error) {
	if !r.runIndependentElasticAgent {
		return nil, agentdeployer.AgentInfo{}, nil
	}
	agentRunID := common.CreateTestRunID()
	if r.runTearDown || r.runTestsOnly {
		agentRunID = state.AgentRunID
	}
	logger.Info("Setting up independent Elastic Agent...")
	agentInfo, err := r.createAgentInfo(policy, config, agentRunID)
	if err != nil {
		return nil, agentdeployer.AgentInfo{}, err
	}

	agentOptions := r.createAgentOptions(agentInfo.Policy.Name, config.Deployer)
	agentDeployer, err := agentdeployer.Factory(agentOptions)
	if err != nil {
		return nil, agentInfo, fmt.Errorf("could not create agent runner: %w", err)
	}
	if agentDeployer == nil {
		logger.Debug("Not found agent deployer. Agent will be created along with the service.")
		return nil, agentInfo, nil
	}

	agentDeployed, err := agentDeployer.SetUp(ctx, agentInfo)
	if err != nil {
		return nil, agentInfo, fmt.Errorf("could not setup agent: %w", err)
	}
	r.shutdownAgentHandler = func(ctx context.Context) error {
		if r.runTestsOnly {
			return nil
		}
		if agentDeployer == nil {
			return nil
		}
		logger.Info("Tearing down agent...")
		if err := agentDeployed.TearDown(ctx); err != nil {
			return fmt.Errorf("error tearing down agent: %w", err)
		}

		return nil
	}
	return agentDeployed, agentDeployed.Info(), nil
}

func (r *tester) removeServiceStateFile() error {
	err := os.Remove(r.serviceStateFilePath)
	if err != nil {
		return fmt.Errorf("failed to remove file %q: %w", r.serviceStateFilePath, err)
	}
	return nil
}

func (r *tester) createServiceStateDir() error {
	dirPath := filepath.Dir(r.serviceStateFilePath)
	err := os.MkdirAll(dirPath, 0755)
	if err != nil {
		return fmt.Errorf("mkdir failed (path: %s): %w", dirPath, err)
	}
	return nil
}

func (r *tester) waitForDocs(ctx context.Context, config *testConfig, dataStream string) (*hits, error) {
	// Use custom timeout if the service can't collect data immediately.
	waitForDataTimeout := waitForDataDefaultTimeout
	if config.WaitForDataTimeout > 0 {
		waitForDataTimeout = config.WaitForDataTimeout
	}

	if config.Assert.HitCount > elasticsearchQuerySize {
		return nil, fmt.Errorf("invalid value for assert.hit_count (%d): it must be lower of the maximum query size (%d)", config.Assert.HitCount, elasticsearchQuerySize)
	}

	if config.Assert.MinCount > elasticsearchQuerySize {
		return nil, fmt.Errorf("invalid value for assert.min_count (%d): it must be lower of the maximum query size (%d)", config.Assert.MinCount, elasticsearchQuerySize)
	}

	// (TODO in future) Optionally exercise service to generate load.
	logger.Debugf("checking for expected data in data stream (%s)...", waitForDataTimeout)
	var hits *hits
	oldHits := 0
	foundFields := map[string]any{}
	var missingFields []string
	passed, waitErr := wait.UntilTrue(ctx, func(ctx context.Context) (bool, error) {
		var err error
		hits, err = r.getDocs(ctx, dataStream)
		if err != nil {
			return false, err
		}

		defer func() {
			oldHits = hits.size()
		}()

		assertHitCount := func() bool {
			if config.Assert.HitCount == 0 {
				// not enabled
				return true
			}
			if hits.size() < config.Assert.HitCount {
				return false
			}

			ret := hits.size() == oldHits
			if !ret {
				time.Sleep(4 * time.Second)
			}

			return ret
		}()

		assertFieldsPresent := func() bool {
			if len(config.Assert.FieldsPresent) == 0 {
				// not enabled
				return true
			}
			if hits.size() == 0 {
				// At least there should be one document ingested
				return false
			}
			missingFields = missingFields[:0]
			for _, f := range config.Assert.FieldsPresent {
				if _, found := foundFields[f]; found {
					continue
				}
				found := false
				for _, d := range hits.Fields {
					if _, err := d.GetValue(f); err == nil {
						found = true
						break
					}
				}
				if found {
					logger.Debugf("Found field %q in hits", f)
					foundFields[f] = struct{}{}
				} else {
					missingFields = append(missingFields, f)
				}
			}
			return len(missingFields) == 0
		}()

		assertMinCount := func() bool {
			if config.Assert.MinCount > 0 {
				return hits.size() >= config.Assert.MinCount
			}
			// By default at least one document
			return hits.size() > 0
		}()

		return assertFieldsPresent && assertMinCount && assertHitCount, nil
	}, 1*time.Second, waitForDataTimeout)

	if waitErr != nil {
		return nil, waitErr
	}

	if len(missingFields) > 0 {
		logger.Warnf("Fields not found in hits: %v", missingFields)
	}

	if !passed {
		return nil, testrunner.ErrTestCaseFailed{Reason: fmt.Sprintf("could not find the expected hits in %s data stream", dataStream)}
	}

	return hits, nil
}

func (r *tester) validateTestScenario(ctx context.Context, result *testrunner.ResultComposer, scenario *scenarioTest, config *testConfig) ([]testrunner.TestResult, error) {
	logger.Info("Validating test case...")
	expectedDatasets, err := r.expectedDatasets(scenario)
	if err != nil {
		return nil, err
	}

	if r.isTestUsingOTelCollectorInput(scenario.policyTemplate.Input) {
		logger.Warn("Validation for packages using OpenTelemetry Collector input is experimental")
	}

	repositoryRoot, err := files.FindRepositoryRootFrom(r.packageRoot)
	if err != nil {
		return result.WithErrorf("cannot find repository root from %s: %w", r.packageRoot, err)
	}
	defer repositoryRoot.Close()
	fieldsDir := filepath.Join(r.packageRoot, "fields")
	if r.dataStream != "" {
		fieldsDir = filepath.Join(r.dataStream, "fields")
	}

	stackVersion, err := semver.NewVersion(r.stackVersion.Number)
	if err != nil {
		return result.WithErrorf("failed to parse stack version: %w", err)
	}

	specVersion, err := semver.NewVersion(r.pkgManifest.SpecVersion)
	if err != nil {
		return result.WithErrorf("failed to parse format version %q: %w", r.pkgManifest.SpecVersion, err)
	}

	for _, sds := range scenario.dataStreams {
		logger.Debugf("Validating data stream %s (index template %s)", sds.dataStream, sds.indexTemplateName)
		if config.LogsDBColumnar != nil && !r.dataStreamManifest.HasFixedIndexMode() {
			if err := checkLogsDBColumnarIndexMode(ctx, r.esAPI, sds.dataStream, *config.LogsDBColumnar); err != nil {
				return result.WithError(err)
			}
		}

		fieldsValidator, err := fields.CreateValidator(repositoryRoot, r.packageRoot, fieldsDir,
			fields.WithSchemaURLs(r.schemaURLs),
			fields.WithSpecVersion(r.pkgManifest.SpecVersion),
			fields.WithNumericKeywordFields(config.NumericKeywordFields),
			fields.WithStringNumberFields(config.StringNumberFields),
			fields.WithExpectedDatasets(expectedDatasets),
			fields.WithEnabledImportAllECSSChema(true),
			fields.WithDisableNormalization(sds.syntheticEnabled),
			// When using the OTel collector input, just a subset of validations are performed (e.g. check expected datasets)
			fields.WithOTelValidation(r.isTestUsingOTelCollectorInput(scenario.policyTemplate.Input)),
		)
		if err != nil {
			return result.WithErrorf("creating fields validator for data stream failed (path: %s): %w", fieldsDir, err)
		}

		if errs := validateFields(sds.docs, fieldsValidator); len(errs) > 0 {
			return result.WithError(testrunner.ErrTestCaseFailed{
				Reason:  fmt.Sprintf("one or more errors found in documents stored in %s data stream", sds.dataStream),
				Details: errs.Error(),
			})
		}

		if !r.isTestUsingOTelCollectorInput(scenario.policyTemplate.Input) && r.fieldValidationMethod == mappingsMethod {
			logger.Debug("Performing validation based on mappings")
			exceptionFields := listExceptionFields(sds.docs, fieldsValidator)

			mappingsValidator, err := fields.CreateValidatorForMappings(r.esClient,
				fields.WithMappingValidatorFallbackSchema(fieldsValidator.Schema),
				fields.WithMappingValidatorIndexTemplate(sds.indexTemplateName),
				fields.WithMappingValidatorDataStream(sds.dataStream),
				fields.WithMappingValidatorExceptionFields(exceptionFields),
			)
			if err != nil {
				return result.WithErrorf("creating mappings validator for data stream failed (data stream: %s): %w", sds.dataStream, err)
			}

			if errs := validateMappings(ctx, mappingsValidator); len(errs) > 0 {
				return result.WithError(testrunner.ErrTestCaseFailed{
					Reason:  fmt.Sprintf("one or more errors found in mappings in %s index template", sds.indexTemplateName),
					Details: errs.Error(),
				})
			}
		}

		if err := validateIgnoredFields(stackVersion, sds, config); err != nil {
			return result.WithError(err)
		}

		docs := sds.docs
		if sds.syntheticEnabled {
			docs, err = fieldsValidator.SanitizeSyntheticSourceDocs(sds.docs)
			if err != nil {
				results, _ := result.WithErrorf("failed to sanitize synthetic source docs: %w", err)
				return results, nil
			}
		}

		// Write sample events file from first doc, if requested
		if err := r.generateTestResultFile(docs, *specVersion, sds, len(scenario.dataStreams) > 1); err != nil {
			return result.WithError(err)
		}

		// Check Hit Count within docs, if 0 then it has not been specified
		if assertionPass, message := assertHitCount(config.Assert.HitCount, docs); !assertionPass {
			result.FailureMsg = message
		}

		// Check transforms if present
		if err := r.checkTransforms(ctx, config, r.pkgManifest, sds.dataStream, scenario.policyTemplate.Input, sds.syntheticEnabled); err != nil {
			results, _ := result.WithError(err)
			return results, nil
		}
	}

	if scenario.agent != nil {
		logResults, err := r.checkNewAgentLogs(ctx, scenario.agent, scenario.startTestTime, errorPatterns, config.Name())
		if err != nil {
			return result.WithError(err)
		}
		if len(logResults) > 0 {
			return logResults, nil
		}
	}

	var allDeprecationWarnings []deprecationWarning
	for _, sds := range scenario.dataStreams {
		allDeprecationWarnings = append(allDeprecationWarnings, sds.deprecationWarnings...)
	}
	if results := r.checkDeprecationWarnings(stackVersion, allDeprecationWarnings, config.Name()); len(results) > 0 {
		return results, nil
	}

	if r.withCoverage {
		coverage, err := r.generateCoverageReport(result.CoveragePackageName())
		if err != nil {
			return result.WithErrorf("coverage report generation failed: %w", err)
		}
		result = result.WithCoverage(coverage)
	}

	return result.WithSuccess()
}

func (r *tester) expectedDatasets(scenario *scenarioTest) ([]string, error) {
	// when reroute processors are used, expectedDatasets should be set depends on the processor config
	var expectedDatasets []string
	for _, pipeline := range r.pipelines {
		var esIngestPipeline map[string]any
		err := yaml.Unmarshal(pipeline.Content, &esIngestPipeline)
		if err != nil {
			return nil, fmt.Errorf("unmarshalling ingest pipeline content failed: %w", err)
		}
		processors, _ := esIngestPipeline["processors"].([]any)
		for _, p := range processors {
			processor, ok := p.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("unexpected processor %+v", p)
			}
			if reroute, ok := processor["reroute"]; ok {
				if rerouteP, ok := reroute.(ingest.RerouteProcessor); ok {
					expectedDatasets = append(expectedDatasets, rerouteP.Dataset...)
				}
			}
		}
	}

	if len(expectedDatasets) == 0 {
		// get dataset directly from package policy added when preparing the scenario
		expectedDataset := scenario.dataStreamDataset
		if scenario.policyTemplate.Input == otelCollectorInputName {
			expectedDataset = appendOtelcolAgentDatasetSuffix(expectedDataset)
		}
		expectedDatasets = []string{expectedDataset}
	}

	return expectedDatasets, nil
}

func (r *tester) runTest(ctx context.Context, config *testConfig, stackConfig stack.Config, svcInfo servicedeployer.ServiceInfo) ([]testrunner.TestResult, error) {
	result := r.newResult(config.Name())

	if skip := testrunner.AnySkipConfig(config.Skip, r.globalTestConfig.Skip); skip != nil {
		logger.Warnf("skipping %s %s test for %s/%s: %s (details: %s)",
			config.Name(), TestType, r.testFolder.Package, r.testFolder.DataStream,
			skip.Reason, skip.Link)
		return result.WithSkip(skip)
	}

	if r.testFolder.DataStream != "" {
		logger.Infof("Running test for data_stream %q with configuration '%s'", r.testFolder.DataStream, config.Name())
	} else {
		logger.Infof("Running test with configuration '%s'", config.Name())
	}

	scenario, err := r.prepareScenario(ctx, config, stackConfig, svcInfo)
	if err != nil {
		// Known issue: do not include this as part of the xUnit results
		// Example: https://buildkite.com/elastic/integrations/builds/22313#01950431-67a5-4544-a720-6047f5de481b/706-2459
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) && pathErr.Op == "fork/exec" && pathErr.Path == "/usr/bin/docker" {
			return result.WithError(err)
		}
		// Report all other errors as failure or error entries in the xUnit
		// file, exactly as before, and let the caller know whether the test
		// can be re-attempted.
		results, _ := result.WithError(err)
		return results, setupReattemptError(err)
	}

	if dump, ok := os.LookupEnv(dumpScenarioDocsEnv); ok && dump != "" {
		err := dumpScenarioDocs(scenario.dataStreams)
		if err != nil {
			return nil, fmt.Errorf("failed to dump scenario docs: %w", err)
		}
	}

	return r.validateTestScenario(ctx, result, scenario, config)
}

func (r *tester) isTestUsingOTelCollectorInput(policyTemplateInput string) bool {
	return policyTemplateInput == otelCollectorInputName
}

// resolveEffectiveInputType returns the resolved input type for the current data stream by
// reading the built package tree, where composable "package:" references are materialised
// into concrete input types. It is used to populate scenario.policyTemplate.Input for
// integration packages whose source manifest carries unresolved references.
func (r *tester) resolveEffectiveInputType(policyTemplateName, configInput string) string {
	builtRoot, builtPkg, err := builder.ReadBuiltPackageManifest(r.packageRoot)
	if err != nil {
		logger.Debugf("failed to read built manifest for input type resolution: %v", err)
		return ""
	}
	builtPT, err := packages.SelectPolicyTemplateByName(builtPkg.PolicyTemplates, policyTemplateName)
	if err != nil {
		logger.Debugf("failed to find policy template %q in built manifest: %v", policyTemplateName, err)
		return ""
	}
	// For non-composable integration packages the Input field is set directly.
	if builtPT.Input != "" {
		return builtPT.Input
	}
	// For composable integration packages, resolve which input the current data stream uses.
	inputName := configInput
	if inputName == "" && r.testFolder.DataStream != "" {
		builtDS, err := packages.ReadDataStreamManifestFromPackageRoot(builtRoot, r.testFolder.DataStream)
		if err == nil && len(builtDS.Streams) > 0 {
			inputName = builtDS.Streams[0].Input
		}
	}
	if inputName == "" {
		return ""
	}
	input := builtPT.FindInput(inputName)
	if input == nil {
		return ""
	}
	return input.Type
}

func dumpScenarioDocs(dataStreams []scenarioDataStream) error {
	allDocs := make(map[string][]common.MapStr, len(dataStreams))
	for _, sds := range dataStreams {
		allDocs[sds.dataStream] = sds.docs
	}

	timestamp := time.Now().Format("20060102150405")
	path := filepath.Join(os.TempDir(), fmt.Sprintf("elastic-package-test-docs-dump-%s.json", timestamp))
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("failed to create dump file: %w", err)
	}
	defer f.Close()

	logger.Infof("Dumping scenario documents to %s", path)

	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(allDocs); err != nil {
		return fmt.Errorf("failed to encode docs: %w", err)
	}
	return nil
}

func (r *tester) checkEnrolledAgents(ctx context.Context, agentInfo agentdeployer.AgentInfo, svcInfo servicedeployer.ServiceInfo) (*kibana.Agent, error) {
	var agents []kibana.Agent

	enrolled, err := wait.UntilTrue(ctx, func(ctx context.Context) (bool, error) {
		allAgents, err := r.kibanaClient.ListAgents(ctx)
		if err != nil {
			return false, fmt.Errorf("could not list agents: %w", err)
		}

		if r.runIndependentElasticAgent {
			agents = filterIndependentAgents(allAgents, agentInfo)
		} else {
			agents = filterAgents(allAgents, svcInfo)
		}
		logger.Debugf("found %d enrolled agent(s)", len(agents))
		if len(agents) == 0 {
			return false, nil // selected agents are unavailable yet
		}
		return true, nil
	}, 1*time.Second, 5*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("agent enrollment failed: %w", err)
	}
	if !enrolled {
		return nil, errors.New("no agent enrolled in time")
	}

	agent := agents[0]
	logger.Debugf("Selected enrolled agent %q", agent.ID)

	r.removeAgentHandler = func(ctx context.Context) error {
		if r.runTestsOnly {
			return nil
		}
		// When not using independent agents, service deployers like kubernetes or custom agents create new Elastic Agent
		if !r.runIndependentElasticAgent && !svcInfo.Agent.Independent {
			return nil
		}
		logger.Debug("removing agent...")
		err := r.kibanaClient.RemoveAgent(ctx, agent)
		if err != nil {
			return fmt.Errorf("failed to remove agent %q: %w", agent.ID, err)
		}
		return nil
	}

	return &agent, nil
}

// buildPackagePolicy builds a PackagePolicy for the given package configuration, returning
// the policy along with the data stream type and dataset for building index/data stream names.
// It always reads manifests from the built package tree so that it actually tests the deliverable
// form of the package, that may have been modified during build.
// Pass dataStreamName as "" for input-type packages.
func buildPackagePolicy(
	kibanaPolicy *kibana.Policy,
	policyTemplateName string,
	dataStreamName string,
	cfgName string,
	cfgVars, cfgDSVars common.MapStr,
	suffix string,
	packageRoot string,
) (policy kibana.PackagePolicy, dsType string, dsDataset string, err error) {
	if packageRoot == "" {
		return kibana.PackagePolicy{}, "", "", fmt.Errorf("package root is required")
	}

	builtRoot, builtPkg, err := builder.ReadBuiltPackageManifest(packageRoot)
	if err != nil {
		return kibana.PackagePolicy{}, "", "", fmt.Errorf("reading built package manifest: %w", err)
	}

	var builtDS *packages.DataStreamManifest
	var allDatastreams []packages.DataStreamManifest
	if builtPkg.Type == "integration" {
		if dataStreamName == "" {
			return kibana.PackagePolicy{}, "", "", fmt.Errorf("data stream name is required for integration packages")
		}
		allDatastreams, err = packages.ReadAllDataStreamManifests(builtRoot)
		if err != nil {
			return kibana.PackagePolicy{}, "", "", fmt.Errorf("reading built data stream manifests at %s: %w", builtRoot, err)
		}
		i := slices.IndexFunc(allDatastreams, func(ds packages.DataStreamManifest) bool {
			return ds.Name == dataStreamName
		})
		if i < 0 {
			return kibana.PackagePolicy{}, "", "", fmt.Errorf("data stream %q not found in built package at %s", dataStreamName, builtRoot)
		}
		builtDS = &allDatastreams[i]
	}

	return kibana.BuildPackagePolicy(kibanaPolicy, policyTemplateName, dataStreamName, cfgName, cfgVars, cfgDSVars, suffix, *builtPkg, builtDS, allDatastreams)
}

func (r *tester) checkTransforms(ctx context.Context, config *testConfig, pkgManifest *packages.PackageManifest, dataStream, policyTemplateInput string, syntheticEnabled bool) error {
	if config.SkipTransformValidation {
		return nil
	}

	transforms, err := packages.ReadTransformsFromPackageRoot(r.packageRoot)
	if err != nil {
		return fmt.Errorf("loading transforms for package failed (root: %s): %w", r.packageRoot, err)
	}
	for _, transform := range transforms {
		hasSource, err := transform.HasSource(dataStream)
		if err != nil {
			return fmt.Errorf("failed to check if transform %q has %s as source: %w", transform.Name, dataStream, err)
		}
		if !hasSource {
			logger.Debugf("transform %q does not match %q as source (sources: %s)", transform.Name, dataStream, transform.Definition.Source.Index)
			continue
		}

		logger.Debugf("checking transform %q", transform.Name)

		// IDs format is: "<type>-<package>.<transform>-<namespace>-<version>"
		// For instance: "logs-ti_anomali.latest_ioc-default-0.1.0"
		transformPattern := fmt.Sprintf("%s-%s.%s-*-%s",
			// It cannot be used "ds.Inputs[0].Streams[0].DataStream.Type" since Fleet
			// always create the transform with the prefix "logs-"
			// https://github.com/elastic/kibana/blob/eed02b930ad332ad7261a0a4dff521e36021fb31/x-pack/platform/plugins/shared/fleet/server/services/epm/elasticsearch/transform/install.ts#L855
			"logs",
			pkgManifest.Name,
			transform.Name,
			transform.Definition.Meta.FleetTransformVersion,
		)
		transformId, err := r.getTransformId(ctx, transformPattern)
		if err != nil {
			return fmt.Errorf("failed to determine transform ID: %w", err)
		}

		// Using the preview instead of checking the actual index because
		// transforms with retention policies may be deleting the documents based
		// on old fixtures as soon as they are indexed.
		transformDocs, err := r.previewTransform(ctx, transformId)
		if err != nil {
			return fmt.Errorf("failed to preview transform %q: %w", transformId, err)
		}
		if len(transformDocs) == 0 {
			return fmt.Errorf("no documents found in preview for transform %q", transformId)
		}

		repositoryRoot, err := files.FindRepositoryRootFrom(r.packageRoot)
		if err != nil {
			return fmt.Errorf("cannot find repository root from %s: %w", r.packageRoot, err)
		}
		defer repositoryRoot.Close()
		transformRoot := filepath.Dir(transform.Path)
		fieldsDir := filepath.Join(transformRoot, "fields")
		fieldsValidator, err := fields.CreateValidator(repositoryRoot, r.packageRoot, fieldsDir,
			fields.WithSpecVersion(pkgManifest.SpecVersion),
			fields.WithNumericKeywordFields(config.NumericKeywordFields),
			fields.WithEnabledImportAllECSSChema(true),
			fields.WithDisableNormalization(syntheticEnabled),
			// When using the OTel collector input, just a subset of validations are performed (e.g. check expected datasets)
			fields.WithOTelValidation(r.isTestUsingOTelCollectorInput(policyTemplateInput)),
		)
		if err != nil {
			return fmt.Errorf("creating fields validator for data stream failed (path: %s): %w", transformRoot, err)
		}
		if errs := validateFields(transformDocs, fieldsValidator); len(errs) > 0 {
			return testrunner.ErrTestCaseFailed{
				Reason:  fmt.Sprintf("errors found in documents of preview for transform %s for data stream %s", transformId, dataStream),
				Details: errs.Error(),
			}
		}
	}

	return nil
}

func (r *tester) getTransformId(ctx context.Context, transformPattern string) (string, error) {
	resp, err := r.esAPI.TransformGetTransform(
		r.esAPI.TransformGetTransform.WithContext(ctx),
		r.esAPI.TransformGetTransform.WithTransformID(transformPattern),
	)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.IsError() {
		return "", fmt.Errorf("failed to get transforms: %s", resp.String())
	}

	var transforms struct {
		Transforms []struct {
			ID string `json:"id"`
		} `json:"transforms"`
	}

	err = json.NewDecoder(resp.Body).Decode(&transforms)
	switch {
	case err != nil:
		return "", fmt.Errorf("failed to decode response: %w", err)
	case len(transforms.Transforms) == 0:
		return "", fmt.Errorf("no transform found with pattern %q", transformPattern)
	case len(transforms.Transforms) > 1:
		return "", fmt.Errorf("multiple transforms (%d) found with pattern %q", len(transforms.Transforms), transformPattern)
	}
	id := transforms.Transforms[0].ID
	if id == "" {
		return "", fmt.Errorf("empty ID found with pattern %q", transformPattern)
	}
	return id, nil
}

func (r *tester) previewTransform(ctx context.Context, transformId string) ([]common.MapStr, error) {
	resp, err := r.esAPI.TransformPreviewTransform(
		r.esAPI.TransformPreviewTransform.WithContext(ctx),
		r.esAPI.TransformPreviewTransform.WithTransformID(transformId),
	)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.IsError() {
		return nil, fmt.Errorf("failed to preview transform %q: %s", transformId, resp.String())
	}

	var preview struct {
		Documents []common.MapStr `json:"preview"`
	}
	err = json.NewDecoder(resp.Body).Decode(&preview)
	if err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return preview.Documents, nil
}

func filterAgents(allAgents []kibana.Agent, svcInfo servicedeployer.ServiceInfo) []kibana.Agent {
	if svcInfo.Agent.Host.NamePrefix != "" {
		logger.Debugf("filter agents using criteria: NamePrefix=%s", svcInfo.Agent.Host.NamePrefix)
	}

	var filtered []kibana.Agent
	for _, agent := range allAgents {
		if agent.PolicyRevision == 0 {
			continue // For some reason Kibana doesn't always return a valid policy revision (eventually it will be present and valid)
		}

		if svcInfo.Agent.Host.NamePrefix != "" && !strings.HasPrefix(agent.LocalMetadata.Host.Name, svcInfo.Agent.Host.NamePrefix) {
			continue
		}
		filtered = append(filtered, agent)
	}
	return filtered
}

func filterIndependentAgents(allAgents []kibana.Agent, agentInfo agentdeployer.AgentInfo) []kibana.Agent {
	// filtered list of agents must contain all agents started by the stack
	// they could be assigned the default policy (elastic-agent-managed-ep) or the test policy (ep-test-system-*)
	var filtered []kibana.Agent
	for _, agent := range allAgents {
		if agent.PolicyRevision == 0 {
			continue // For some reason Kibana doesn't always return a valid policy revision (eventually it will be present and valid)
		}

		if agent.Status != "online" {
			continue
		}

		if agent.PolicyID != agentInfo.Policy.ID {
			continue
		}

		filtered = append(filtered, agent)
	}
	return filtered
}

func writeSampleEvent(path string, doc common.MapStr, specVersion semver.Version, filename string) error {
	jsonFormatter := formatter.JSONFormatterBuilder(specVersion)
	body, err := jsonFormatter.Encode(doc)
	if err != nil {
		return fmt.Errorf("marshalling sample event failed: %w", err)
	}

	err = os.WriteFile(filepath.Join(path, filename), append(body, '\n'), 0644)
	if err != nil {
		return fmt.Errorf("writing sample event failed: %w", err)
	}

	return nil
}

func validateFields(docs []common.MapStr, fieldsValidator *fields.Validator) multierror.Error {
	var multiErr multierror.Error
	for _, doc := range docs {
		if errorMessage := pipelineErrorMessage(doc); errorMessage != "" {
			multiErr = append(multiErr, errors.New(errorMessage))
			continue
		}

		errs := fieldsValidator.ValidateDocumentMap(doc)
		if errs != nil {
			multiErr = append(multiErr, errs...)
			continue
		}
	}
	if len(multiErr) > 0 {
		return multiErr.Unique()
	}
	return nil
}

// stringFromDocValue converts a document field value to a single string.
// It handles synthetic source ([]any or []string) and plain string values.
func stringsFromDocValue(value any) []string {
	switch v := value.(type) {
	case []any:
		var values []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				values = append(values, s)
			}
		}
		return values
	case []string:
		return v
	case string:
		return []string{v}
	default:
		return nil
	}
}

// pipelineErrorMessage checks if the event has a pipeline_error and returns the error message if it does
// If the event does not have a pipeline_error, it returns the empty string
func pipelineErrorMessage(doc common.MapStr) string {
	message, err := doc.GetValue("event.kind")
	if err != nil {
		// Skip any error (unexpected type for event.kind, key not found, etc.)
		return ""
	}
	eventKind := stringsFromDocValue(message)
	if !slices.Contains(eventKind, "pipeline_error") {
		// Unexpected type for event.kind field, skip validation
		// or it is not related to a pipeline error
		return ""
	}

	errorMessage := []string{}
	if errorMessageData, err := doc.GetValue("error.message"); err == nil {
		errorMessage = stringsFromDocValue(errorMessageData)
	}
	if len(errorMessage) == 0 {
		return "found pipeline_error in document: no error message"
	}

	return fmt.Sprintf("found pipeline_error in document with error message: %q", strings.Join(errorMessage, " "))
}

func listExceptionFields(docs []common.MapStr, fieldsValidator *fields.Validator) []string {
	var allFields []string
	visited := make(map[string]any)
	for _, doc := range docs {
		fields := fieldsValidator.ListExceptionFields(doc)
		for _, f := range fields {
			if _, ok := visited[f]; ok {
				continue
			}
			visited[f] = struct{}{}
			allFields = append(allFields, f)
		}
	}

	logger.Tracef("Fields to be skipped validation: %s", strings.Join(allFields, ","))
	return allFields
}

func validateIgnoredFields(stackVersion *semver.Version, ds scenarioDataStream, config *testConfig) error {
	skipIgnoredFields := append([]string(nil), config.SkipIgnoredFields...)
	if stackVersion.LessThan(semver.MustParse("8.14.0")) {
		// Pre 8.14 Elasticsearch commonly has event.original not mapped correctly, exclude from check: https://github.com/elastic/elasticsearch/pull/106714
		skipIgnoredFields = append(skipIgnoredFields, "event.original")
	}

	ignoredFields := make([]string, 0, len(ds.ignoredFields))

	for _, field := range ds.ignoredFields {
		if !slices.Contains(skipIgnoredFields, field) {
			ignoredFields = append(ignoredFields, field)
		}
	}

	if len(ignoredFields) > 0 {
		issues := make([]struct {
			ID            any `json:"_id"`
			Timestamp     any `json:"@timestamp,omitempty"`
			IgnoredFields any `json:"ignored_field_values"`
		}, len(ds.degradedDocs))
		for i, d := range ds.degradedDocs {
			issues[i].ID = d["_id"]
			if source, ok := d["_source"].(map[string]any); ok {
				if ts, ok := source["@timestamp"]; ok {
					issues[i].Timestamp = ts
				}
			}
			issues[i].IgnoredFields = d["ignored_field_values"]
		}
		degradedDocsJSON, err := json.MarshalIndent(issues, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal degraded docs to JSON: %w", err)
		}

		return testrunner.ErrTestCaseFailed{
			Reason:  "found ignored fields in data stream",
			Details: fmt.Sprintf("found ignored fields in data stream %s: %v. Affected documents: %s", ds.dataStream, ignoredFields, degradedDocsJSON),
		}
	}

	return nil
}

func validateMappings(ctx context.Context, mappingsValidator *fields.MappingValidator) multierror.Error {
	multiErr := mappingsValidator.ValidateIndexMappings(ctx)
	if len(multiErr) > 0 {
		return multiErr.Unique()
	}
	return nil
}

func assertHitCount(expected int, docs []common.MapStr) (pass bool, message string) {
	if expected != 0 {
		observed := len(docs)
		logger.Debugf("assert hit count expected %d, observed %d", expected, observed)
		if observed != expected {
			return false, fmt.Sprintf("observed hit count %d did not match expected hit count %d", observed, expected)
		}
	}
	return true, ""
}

func (r *tester) generateTestResultFile(docs []common.MapStr, specVersion semver.Version, sds scenarioDataStream, qualifyByType bool) error {
	if !r.generateTestResult {
		return nil
	}

	rootPath := r.packageRoot
	if ds := r.testFolder.DataStream; ds != "" {
		rootPath = filepath.Join(rootPath, "data_stream", ds)
	}

	filename := "sample_event.json"
	if qualifyByType {
		// For dynamic_signal_types packages, qualify the filename by signal type
		// (e.g. "logs-sqlserverreceiver.otel-default" → "sample_event_logs.json").
		filename = fmt.Sprintf("sample_event_%s.json", dataStreamDataType(sds.dataStream))
	}

	if err := writeSampleEvent(rootPath, docs[0], specVersion, filename); err != nil {
		return fmt.Errorf("failed to write sample event file: %w", err)
	}

	return nil
}

func (r *tester) checkNewAgentLogs(ctx context.Context, agent agentdeployer.DeployedAgent, startTesting time.Time, errorPatterns []logsByContainer, configName string) (results []testrunner.TestResult, err error) {
	if agent == nil {
		return nil, nil
	}

	f, err := os.CreateTemp("", "elastic-agent.logs")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp file for logs: %w", err)
	}
	defer os.Remove(f.Name()) //nolint:errcheck // best-effort cleanup of temp file

	for _, patternsContainer := range errorPatterns {
		if patternsContainer.containerName != "elastic-agent" {
			continue
		}

		startTime := time.Now()

		outputBytes, err := agent.Logs(ctx, startTesting)
		if err != nil {
			return nil, fmt.Errorf("check log messages failed: %w", err)
		}
		_, err = f.Write(outputBytes)
		if err != nil {
			return nil, fmt.Errorf("write log messages failed: %w", err)
		}

		err = r.anyErrorMessages(f.Name(), startTesting, patternsContainer.patterns)
		var testErrLogs testrunner.ErrTestCaseFailed
		if errors.As(err, &testErrLogs) {
			tr := testrunner.TestResult{
				TestType:   TestType,
				Name:       fmt.Sprintf("(%s logs - %s)", patternsContainer.containerName, configName),
				Package:    r.testFolder.Package,
				DataStream: r.testFolder.DataStream,
			}
			tr.FailureMsg = testErrLogs.Error()
			tr.FailureDetails = testErrLogs.Details
			tr.TimeElapsed = time.Since(startTime)
			results = append(results, tr)
			// Just check elastic-agent
			break
		}

		if err != nil {
			return nil, fmt.Errorf("check log messages failed: %w", err)
		}
		// Just check elastic-agent
		break
	}
	return results, nil
}

func (r *tester) checkAgentLogs(dump []stack.DumpResult, startTesting time.Time, errorPatterns []logsByContainer) (results []testrunner.TestResult, err error) {
	for _, patternsContainer := range errorPatterns {
		startTime := time.Now()

		serviceDumpIndex := slices.IndexFunc(dump, func(d stack.DumpResult) bool {
			return d.ServiceName == patternsContainer.containerName
		})
		if serviceDumpIndex < 0 {
			return nil, fmt.Errorf("could not find logs dump for service %s", patternsContainer.containerName)
		}
		serviceLogsFile := dump[serviceDumpIndex].LogsFile

		err = r.anyErrorMessages(serviceLogsFile, startTesting, patternsContainer.patterns)
		var testErrSvcLogs testrunner.ErrTestCaseFailed
		if errors.As(err, &testErrSvcLogs) {
			tr := testrunner.TestResult{
				TestType:   TestType,
				Name:       fmt.Sprintf("(%s logs)", patternsContainer.containerName),
				Package:    r.testFolder.Package,
				DataStream: r.testFolder.DataStream,
			}
			tr.FailureMsg = testErrSvcLogs.Error()
			tr.FailureDetails = testErrSvcLogs.Details
			tr.TimeElapsed = time.Since(startTime)
			results = append(results, tr)
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("check log messages failed: %w", err)
		}
	}
	return results, nil
}

func (r *tester) anyErrorMessages(logsFilePath string, startTime time.Time, errorPatterns []logsRegexp) error {
	var multiErr multierror.Error
	processLog := func(log stack.LogLine) error {
		for _, pattern := range errorPatterns {
			if !pattern.includes.MatchString(log.Message) {
				continue
			}
			isExcluded := false
			for _, excludes := range pattern.excludes {
				if excludes.MatchString(log.Message) {
					isExcluded = true
					break
				}
			}
			if isExcluded {
				continue
			}

			multiErr = append(multiErr, fmt.Errorf("found error %q", log.Message))
		}
		return nil
	}
	err := stack.ParseLogs(stack.ParseLogsOptions{
		LogsFilePath: logsFilePath,
		StartTime:    startTime,
	}, processLog)
	if err != nil {
		return err
	}

	if len(multiErr) > 0 {
		return testrunner.ErrTestCaseFailed{
			Reason:  fmt.Sprintf("one or more errors found while examining %s", filepath.Base(logsFilePath)),
			Details: multiErr.Error(),
		}
	}
	return nil
}

func (r *tester) generateCoverageReport(pkgName string) (testrunner.CoverageReport, error) {
	dsPattern := "*"
	if r.dataStreamManifest != nil && r.dataStreamManifest.Name != "" {
		dsPattern = r.dataStreamManifest.Name
	}

	// This list of patterns includes patterns for all types of packages. It should not be a problem if some path doesn't exist.
	patterns := []string{
		filepath.Join(r.packageRoot, "manifest.yml"),
		filepath.Join(r.packageRoot, "fields", "*.yml"),
		filepath.Join(r.packageRoot, "data_stream", dsPattern, "manifest.yml"),
		filepath.Join(r.packageRoot, "data_stream", dsPattern, "fields", "*.yml"),
	}

	return testrunner.GenerateBaseFileCoverageReportGlob(pkgName, patterns, r.coverageType, true)
}
