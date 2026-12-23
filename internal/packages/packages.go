// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package packages

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	yamlv3 "gopkg.in/yaml.v3"

	"github.com/elastic/go-ucfg"
	"github.com/elastic/go-ucfg/yaml"

	"github.com/elastic/elastic-package/internal/logger"
)

const (
	// PackageManifestFile is the name of the package's main manifest file.
	PackageManifestFile = "manifest.yml"

	// DataStreamManifestFile is the name of the data stream's manifest file.
	DataStreamManifestFile = "manifest.yml"

	// OTelCollectorInputType is the type of the inputs that run the OpenTelemetry Collector.
	OTelCollectorInputType = "otelcol"

	// OTelIndexTemplateSuffix is the suffix of the name of the index templates installed for data
	// streams that use the otelcol input.
	OTelIndexTemplateSuffix = ".otel"

	defaultPipelineName = "default"

	dataStreamTypeLogs       = "logs"
	dataStreamTypeMetrics    = "metrics"
	dataStreamTypeSynthetics = "synthetics"
	dataStreamTypeTraces     = "traces"
)

// AllowedPackageTypes lists the valid package types accepted by the create wizard.
var AllowedPackageTypes = []string{"input", "integration", "content"}

// AllowedDataStreamTypes lists the data stream types accepted by the create wizard.
var AllowedDataStreamTypes = []string{"logs", "metrics"}

// AllowedLogsInputTypes maps valid input type identifiers to their human-readable
// labels. Both the TUI wizard and CLI validation derive their lists from this map.
var AllowedLogsInputTypes = map[string]string{
	"aws-cloudwatch":     "AWS Cloudwatch",
	"aws-s3":             "AWS S3",
	"azure-blob-storage": "Azure Blob Storage",
	"azure-eventhub":     "Azure Eventhub",
	"cel":                "Common Expression Language (CEL)",
	"entity-analytics":   "Entity Analytics",
	"etw":                "Event Tracing for Windows (ETW)",
	"filestream":         "Filestream",
	"gcp-pubsub":         "GCP PubSub",
	"gcs":                "Google Cloud Storage (GCS)",
	"http_endpoint":      "HTTP Endpoint",
	"journald":           "Journald",
	"netflow":            "Netflow",
	"redis":              "Redis",
	"tcp":                "TCP",
	"udp":                "UDP",
	"winlog":             "WinLogBeat",
}

// VarValue represents a variable value as defined in a package or data stream
// manifest file.
type VarValue struct {
	scalar interface{}
	list   []interface{}
}

// Compile-time assertion that VarValue implements go-ucfg's Unpacker interface,
// which is required for go-ucfg to deserialize manifest fields into VarValue.
var _ ucfg.Unpacker = (*VarValue)(nil)

// Unpack knows how to parse a variable value from a package or data stream
// manifest file into a VarValue. It implements go-ucfg's Unpacker interface
// and always returns nil.
func (vv *VarValue) Unpack(value interface{}) error {
	switch u := value.(type) {
	case []interface{}:
		vv.list = u
	default:
		vv.scalar = u
	}
	return nil
}

// MustUnpack sets the VarValue from value. It panics if Unpack returns an error,
// which cannot happen in the current implementation but would surface immediately
// if Unpack ever gains a real error path.
func (vv *VarValue) MustUnpack(value interface{}) {
	if err := vv.Unpack(value); err != nil {
		panic(fmt.Sprintf("unpacking VarValue: %v", err))
	}
}

// MarshalJSON knows how to serialize a VarValue into the appropriate
// JSON data type and value.
func (vv VarValue) MarshalJSON() ([]byte, error) {
	if vv.scalar != nil {
		return json.Marshal(vv.scalar)
	} else if vv.list != nil {
		return json.Marshal(vv.list)
	}
	return []byte("null"), nil
}

// Value returns the stored value.
func (vv VarValue) Value() any {
	if vv.scalar != nil {
		return vv.scalar
	}
	if vv.list != nil {
		return vv.list
	}
	return nil
}

// VarValueYamlString will return a YAML style string representation of vv,
// in the given YAML field, and with numSpaces indentation if it's a list.
//
// The caller's template injects the result inline, so only the first line
// inherits the template's base indentation. Continuation lines produced by
// the yaml encoder (e.g. block-scalar content) must be shifted by numSpaces
// so the relative indentation stays valid once the first line is prefixed.
func VarValueYamlString(vv VarValue, field string, numSpaces ...int) string {
	n := 4
	if len(numSpaces) == 1 {
		n = numSpaces[0]
	}

	var valueToMarshal interface{}
	if vv.scalar != nil {
		valueToMarshal = vv.scalar
	} else if vv.list != nil {
		valueToMarshal = vv.list
	} else {
		return ""
	}

	data := map[string]interface{}{
		field: valueToMarshal,
	}

	var b strings.Builder
	encoder := yamlv3.NewEncoder(&b)
	encoder.SetIndent(n)

	if err := encoder.Encode(&data); err != nil {
		return ""
	}

	raw := strings.TrimSpace(b.String())
	lines := strings.Split(raw, "\n")
	if len(lines) <= 1 {
		return raw
	}

	pad := strings.Repeat(" ", n)
	var out strings.Builder
	out.WriteString(lines[0])
	for _, line := range lines[1:] {
		out.WriteByte('\n')
		out.WriteString(pad)
		out.WriteString(line)
	}
	return out.String()
}

// Variable is an instance of configuration variable (named, typed).
type Variable struct {
	Name                  string    `config:"name" json:"name" yaml:"name"`
	Type                  string    `config:"type" json:"type" yaml:"type"`
	Title                 string    `config:"title" json:"title" yaml:"title"`
	Description           string    `config:"description" json:"description" yaml:"description"`
	Multi                 bool      `config:"multi" json:"multi" yaml:"multi"`
	Required              bool      `config:"required" json:"required" yaml:"required"`
	Secret                bool      `config:"secret" json:"secret" yaml:"secret"`
	ShowUser              bool      `config:"show_user" json:"show_user" yaml:"show_user"`
	HideInDeploymentModes []string  `config:"hide_in_deployment_modes" json:"hide_in_deployment_modes" yaml:"hide_in_deployment_modes"`
	UrlAllowedSchemes     []string  `config:"url_allowed_schemes" json:"url_allowed_schemes" yaml:"url_allowed_schemes"`
	MinDuration           string    `config:"min_duration" json:"min_duration" yaml:"min_duration"`
	MaxDuration           string    `config:"max_duration" json:"max_duration" yaml:"max_duration"`
	Default               *VarValue `config:"default" json:"default" yaml:"default"`
}

// Input is a single input configuration.
type Input struct {
	Name          string     `config:"name,omitempty" json:"name,omitempty" yaml:"name,omitempty"`
	Type          string     `config:"type" json:"type" yaml:"type"`
	Package       string     `config:"package,omitempty" json:"package,omitempty" yaml:"package,omitempty"`
	Vars          []Variable `config:"vars" json:"vars" yaml:"vars"`
	TemplatePath  string     `config:"template_path,omitempty" json:"template_path,omitempty" yaml:"template_path,omitempty"`
	TemplatePaths []string   `config:"template_paths,omitempty" json:"template_paths,omitempty" yaml:"template_paths,omitempty"`
}

// PackageDependency describes a dependency on another package.
type PackageDependency struct {
	Package string `config:"package" json:"package" yaml:"package"`
	Version string `config:"version" json:"version" yaml:"version"`
}

// Requires lists the packages that an integration package depends on.
type Requires struct {
	Input   []PackageDependency `config:"input,omitempty" json:"input,omitempty" yaml:"input,omitempty"`
	Content []PackageDependency `config:"content,omitempty" json:"content,omitempty" yaml:"content,omitempty"`
}

// Source contains metadata about the source code of the package.
type Source struct {
	License string `config:"license" json:"license" yaml:"license"`
}

// KibanaConditions defines conditions for Kibana (e.g. required version).
type KibanaConditions struct {
	Version string `config:"version" json:"version" yaml:"version"`
}

// ElasticConditions defines conditions related to Elastic subscriptions or partnerships.
type ElasticConditions struct {
	Subscription string `config:"subscription" json:"subscription" yaml:"subscription"`
}

// Conditions define requirements for different parts of the Elastic stack.
type Conditions struct {
	Kibana  KibanaConditions  `config:"kibana" json:"kibana" yaml:"kibana"`
	Elastic ElasticConditions `config:"elastic" json:"elastic" yaml:"elastic"`
}

// Discovery define indications for the data this package can be useful with.
type Discovery struct {
	Fields []DiscoveryField `config:"fields" json:"fields" yaml:"fields"`
}

// DiscoveryField defines a field used for discovery.
type DiscoveryField struct {
	Name string `config:"name" json:"name" yaml:"name"`
}

// DeploymentModeConfig describes a deployment mode (e.g. default, agentless) in a policy template.
type DeploymentModeConfig struct {
	Enabled bool `config:"enabled" json:"enabled" yaml:"enabled"`
}

// DeploymentModes defines which deployment modes are available for a policy template.
type DeploymentModes struct {
	Default   *DeploymentModeConfig `config:"default,omitempty" json:"default,omitempty" yaml:"default,omitempty"`
	Agentless *DeploymentModeConfig `config:"agentless,omitempty" json:"agentless,omitempty" yaml:"agentless,omitempty"`
}

// PolicyTemplate is a configuration of inputs responsible for collecting log or metric data.
type PolicyTemplate struct {
	Name        string   `config:"name" json:"name" yaml:"name"`                                                       // Name of policy template.
	DataStreams []string `config:"data_streams,omitempty" json:"data_streams,omitempty" yaml:"data_streams,omitempty"` // List of data streams compatible with the policy template.
	Inputs      []Input  `config:"inputs,omitempty" json:"inputs,omitempty" yaml:"inputs,omitempty"`

	// DeploymentModes indicates which deployment modes (e.g. agentless) are enabled for this policy template.
	DeploymentModes *DeploymentModes `config:"deployment_modes,omitempty" json:"deployment_modes,omitempty" yaml:"deployment_modes,omitempty"`

	// For purposes of "input packages"
	Input              string     `config:"input,omitempty" json:"input,omitempty" yaml:"input,omitempty"`
	Type               string     `config:"type,omitempty" json:"type,omitempty" yaml:"type,omitempty"`
	TemplatePath       string     `config:"template_path,omitempty" json:"template_path,omitempty" yaml:"template_path,omitempty"`
	TemplatePaths      []string   `config:"template_paths,omitempty" json:"template_paths,omitempty" yaml:"template_paths,omitempty"`
	Vars               []Variable `config:"vars,omitempty" json:"vars,omitempty" yaml:"vars,omitempty"`
	DynamicSignalTypes bool       `config:"dynamic_signal_types,omitempty" json:"dynamic_signal_types,omitempty" yaml:"dynamic_signal_types,omitempty"`
}

// Owner defines package owners, either a single person or a team.
type Owner struct {
	Github string `config:"github" json:"github" yaml:"github"`
	Type   string `config:"type" json:"type" yaml:"type"`
}

type Agent struct {
	Privileges struct {
		Root bool `config:"root" json:"root" yaml:"root"`
	} `config:"privileges" json:"privileges" yaml:"privileges"`
}

// PackageManifest represents the basic structure of a package's manifest
type PackageManifest struct {
	SpecVersion     string           `config:"format_version" json:"format_version" yaml:"format_version"`
	Name            string           `config:"name" json:"name" yaml:"name"`
	Title           string           `config:"title" json:"title" yaml:"title"`
	Type            string           `config:"type" json:"type" yaml:"type"`
	Version         string           `config:"version" json:"version" yaml:"version"`
	Source          Source           `config:"source" json:"source" yaml:"source"`
	Conditions      Conditions       `config:"conditions" json:"conditions" yaml:"conditions"`
	Discovery       Discovery        `config:"discovery" json:"discovery" yaml:"discovery"`
	PolicyTemplates []PolicyTemplate `config:"policy_templates" json:"policy_templates" yaml:"policy_templates"`
	Vars            []Variable       `config:"vars" json:"vars" yaml:"vars"`
	Owner           Owner            `config:"owner" json:"owner" yaml:"owner"`
	Description     string           `config:"description" json:"description" yaml:"description"`
	License         string           `config:"license" json:"license" yaml:"license"`
	Categories      []string         `config:"categories" json:"categories" yaml:"categories"`
	Agent           Agent            `config:"agent" json:"agent" yaml:"agent"`
	Elasticsearch   *Elasticsearch   `config:"elasticsearch" json:"elasticsearch" yaml:"elasticsearch"`
	Requires        *Requires        `config:"requires,omitempty" json:"requires,omitempty" yaml:"requires,omitempty"`
}

type PackageDirNameAndManifest struct {
	DirName  string
	Path     string
	Manifest *PackageManifest
}

type ManifestIndexTemplate struct {
	IngestPipeline *ManifestIngestPipeline `config:"ingest_pipeline" json:"ingest_pipeline" yaml:"ingest_pipeline"`
	Mappings       *ManifestMappings       `config:"mappings" json:"mappings" yaml:"mappings"`
}

type ManifestIngestPipeline struct {
	Name string `config:"name" json:"name" yaml:"name"`
}

type ManifestMappings struct {
	Subobjects bool `config:"subobjects" json:"subobjects" yaml:"subobjects"`
}

type Elasticsearch struct {
	IndexTemplate *ManifestIndexTemplate `config:"index_template" json:"index_template" yaml:"index_template"`
	SourceMode    string                 `config:"source_mode" json:"source_mode" yaml:"source_mode"`
	IndexMode     string                 `config:"index_mode" json:"index_mode" yaml:"index_mode"`
}

// DataStreamManifest represents the structure of a data stream's manifest
type DataStreamManifest struct {
	Name          string         `config:"name" json:"name" yaml:"name"`
	Title         string         `config:"title" json:"title" yaml:"title"`
	Type          string         `config:"type" json:"type" yaml:"type"`
	Dataset       string         `config:"dataset" json:"dataset" yaml:"dataset"`
	Hidden        bool           `config:"hidden" json:"hidden" yaml:"hidden"`
	Release       string         `config:"release" json:"release" yaml:"release"`
	UseOtelSuffix bool           `config:"use_otel_suffix" json:"use_otel_suffix" yaml:"use_otel_suffix"`
	Elasticsearch *Elasticsearch `config:"elasticsearch" json:"elasticsearch" yaml:"elasticsearch"`
	Streams       []Stream       `config:"streams" json:"streams" yaml:"streams"`
	Agent         Agent          `config:"agent" json:"agent" yaml:"agent"`
}

// Transform contains information about a transform included in a package.
type Transform struct {
	Name       string
	Path       string
	Definition TransformDefinition
}

// TransformDefinition is the definition of an Elasticsearch transform
type TransformDefinition struct {
	Source struct {
		Index []string `config:"index" yaml:"index"`
	} `config:"source" yaml:"source"`
	Dest struct {
		Pipeline string `config:"pipeline" yaml:"pipeline"`
	} `config:"dest" yaml:"dest"`
	Meta struct {
		FleetTransformVersion string `config:"fleet_transform_version" yaml:"fleet_transform_version"`
	} `config:"_meta" yaml:"_meta"`
}

// Stream contains information about an input stream.
type Stream struct {
	Input         string     `config:"input" json:"input" yaml:"input"`
	Package       string     `config:"package,omitempty" json:"package,omitempty" yaml:"package,omitempty"`
	Title         string     `config:"title" json:"title" yaml:"title"`
	Description   string     `config:"description" json:"description" yaml:"description"`
	TemplatePath  string     `config:"template_path,omitempty" json:"template_path,omitempty" yaml:"template_path,omitempty"`
	TemplatePaths []string   `config:"template_paths,omitempty" json:"template_paths,omitempty" yaml:"template_paths,omitempty"`
	Vars          []Variable `config:"vars" json:"vars" yaml:"vars"`
}

// HasSource checks if a given index or data stream name maches the transform sources
func (t *Transform) HasSource(name string) (bool, error) {
	for _, indexPattern := range t.Definition.Source.Index {
		// Split the pattern by commas in case the source indexes are provided with a
		// comma-separated index strings
		patterns := strings.Split(indexPattern, ",")
		for _, pattern := range patterns {
			// Using filepath.Match to match index patterns because the syntax
			// is basically the same.
			found, err := filepath.Match(pattern, name)
			if err != nil {
				return false, fmt.Errorf("maching pattern %q with %q: %w", pattern, name, err)
			}
			if found {
				return true, nil
			}
		}
	}
	return false, nil
}

// MustFindPackageRoot finds and returns the path to the root folder of a package.
// It fails with an error if the package root can't be found.
func MustFindPackageRoot() (string, error) {
	root, err := FindPackageRoot()
	if err != nil {
		return "", fmt.Errorf("locating package root failed: %w", err)
	}
	return root, nil
}

// FindPackageRoot finds and returns the path to the root folder of a package from the working directory.
func FindPackageRoot() (string, error) {
	workDir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("locating working directory failed: %w", err)
	}
	return FindPackageRootFrom(workDir)
}

var (
	ErrPackageRootNotFound = errors.New("package root not found")
)

// FindPackageRootFrom finds and returns the path to the root folder of a package from a given directory.
//
// - fromDir should be an absolute path to a directory.
func FindPackageRootFrom(fromDir string) (string, error) {
	// VolumeName() will return something like "C:" in Windows, and "" in other OSs
	// rootDir will be something like "C:\" in Windows, and "/" everywhere else.
	rootDir := filepath.VolumeName(fromDir) + string(filepath.Separator)

	dir := fromDir
	for dir != "." {
		path := filepath.Join(dir, PackageManifestFile)
		fileInfo, err := os.Stat(path)
		if err == nil && !fileInfo.IsDir() {
			ok, err := isPackageManifest(path)
			if err != nil {
				return "", fmt.Errorf("verifying manifest file failed (path: %s): %w", path, err)
			}
			if ok {
				return dir, nil
			}
		}

		if dir == rootDir {
			break
		}
		dir = filepath.Dir(dir)
	}
	return "", ErrPackageRootNotFound
}

// FindDataStreamRootForPath finds and returns the path to the root folder of a data stream.
func FindDataStreamRootForPath(workDir string) (string, bool, error) {
	dir := workDir
	for dir != "." {
		path := filepath.Join(dir, DataStreamManifestFile)
		fileInfo, err := os.Stat(path)
		if err == nil && !fileInfo.IsDir() {
			ok, err := isDataStreamManifest(path)
			if err != nil {
				return "", false, fmt.Errorf("verifying manifest file failed (path: %s): %w", path, err)
			}
			if ok {
				return dir, true, nil
			}
		}

		if dir == "/" {
			break
		}
		dir = filepath.Dir(dir)
	}
	return "", false, nil
}

// ReadPackageManifestFromPackageRoot reads and parses the package manifest file for the given package.
func ReadPackageManifestFromPackageRoot(packageRoot string) (*PackageManifest, error) {
	return ReadPackageManifest(filepath.Join(packageRoot, PackageManifestFile))
}

// ReadPackageName returns the name declared in the manifest of the package at the given root.
func ReadPackageName(packageRoot string) (string, error) {
	manifest, err := ReadPackageManifestFromPackageRoot(packageRoot)
	if err != nil {
		return "", fmt.Errorf("reading package manifest failed (path: %s): %w", packageRoot, err)
	}
	return manifest.Name, nil
}

// ReadPackageManifestFromZipPackage reads and parses the package manifest file for the given zip package.
func ReadPackageManifestFromZipPackage(zipPackage string) (*PackageManifest, error) {
	tempDir, err := os.MkdirTemp("", "elastic-package-")
	if err != nil {
		return nil, fmt.Errorf("can't prepare a temporary directory: %w", err)
	}
	defer os.RemoveAll(tempDir) //nolint:errcheck // best-effort cleanup of temp dir

	contents, err := extractPackageManifestZipPackage(zipPackage, PackageManifestFile)
	if err != nil {
		return nil, fmt.Errorf("extracting manifest from zip file failed (path: %s): %w", zipPackage, err)
	}

	return ReadPackageManifestBytes(contents)
}

func extractPackageManifestZipPackage(zipPath, sourcePath string) ([]byte, error) {
	zipReader, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zipReader.Close()

	// elastic-package build command creates a zip that contains all the package files
	// under a folder named "package-version". Example elastic_package_registry-0.0.6/manifest.yml
	matched, err := fs.Glob(zipReader, fmt.Sprintf("*/%s", sourcePath))
	if err != nil {
		return nil, err
	}

	if len(matched) == 0 {
		return nil, fmt.Errorf("not found package %s in %s", sourcePath, zipPath)
	}

	contents, err := fs.ReadFile(zipReader, matched[0])
	if err != nil {
		return nil, fmt.Errorf("can't read manifest from zip %s: %w", zipPath, err)
	}

	return contents, nil
}

// ReadPackageManifest reads and parses the given package manifest file.
func ReadPackageManifest(path string) (*PackageManifest, error) {
	cfg, err := yaml.NewConfigWithFile(path, ucfg.PathSep("."))
	if err != nil {
		return nil, fmt.Errorf("reading file failed (path: %s): %w", path, err)
	}

	var m PackageManifest
	err = cfg.Unpack(&m)
	if err != nil {
		return nil, fmt.Errorf("unpacking package manifest failed (path: %s): %w", path, err)
	}
	return &m, nil
}

// ReadAllPackageManifestsFromRepo reads all the package manifests in the given directory.
// It recursively searches for package directories up to the specified depth.
// Once a package is found, its subdirectories are not visited.
// - depth: maximum depth of a package directory relative to searchRoot (1 = current dir + immediate sub dirs)
// - excludeDirs: comma-separated list of directory names to exclude (always excludes .git, build)
func ReadAllPackageManifestsFromRepo(searchRoot string, depth int, excludeDirs string) ([]PackageDirNameAndManifest, error) {
	// Parse exclude directories
	excludeMap := map[string]bool{
		".git":  true, // Always exclude .git
		"build": true, // Always exclude build
	}

	if excludeDirs != "" {
		for dir := range strings.SplitSeq(excludeDirs, ",") {
			excludeMap[strings.TrimSpace(dir)] = true
		}
	}

	var packages []PackageDirNameAndManifest
	searchRootDepth := strings.Count(searchRoot, string(filepath.Separator))

	err := filepath.WalkDir(searchRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Calculate current depth relative to search root
		currentDepth := strings.Count(path, string(filepath.Separator)) - searchRootDepth

		// Only directories are relevant: package roots are detected by looking
		// for a package manifest inside each visited directory.
		if !d.IsDir() {
			return nil
		}

		// Skip excluded directories (but not the search root)
		if excludeMap[d.Name()] && searchRoot != path {
			return filepath.SkipDir
		}

		// Skip if we've exceeded the depth limit (but allow processing the current level)
		if currentDepth > depth {
			return filepath.SkipDir
		}

		manifestPath := filepath.Join(path, PackageManifestFile)
		if _, err := os.Stat(manifestPath); err != nil {
			// Directories whose manifest cannot be checked (e.g. permission denied) are
			// skipped like unreadable manifests, instead of aborting the whole search.
			if !errors.Is(err, fs.ErrNotExist) {
				logger.Debugf("failed to check package manifest (path: %s): %v", manifestPath, err)
			}
			return nil
		}

		// Validate it's a package manifest
		ok, err := isPackageManifest(manifestPath)
		if err != nil {
			logger.Debugf("failed to validate package manifest (path: %s): %v", manifestPath, err)
			return nil
		}
		if !ok {
			return nil
		}

		manifest, err := ReadPackageManifest(manifestPath)
		if err != nil {
			return fmt.Errorf("failed to read package manifest (path: %s): %w", manifestPath, err)
		}

		packages = append(packages, PackageDirNameAndManifest{
			DirName:  d.Name(),
			Manifest: manifest,
			Path:     path,
		})

		// Packages cannot contain other packages, so there is no need to
		// look further inside this directory.
		return filepath.SkipDir
	})

	if err != nil {
		return nil, fmt.Errorf("failed walking directory tree: %w", err)
	}

	return packages, nil
}

// ReadTransformDefinitionFile reads and parses the transform definition (elasticsearch/transform/<name>/transform.yml)
// file for the given transform. It also applies templating to the file, allowing to set the final ingest pipeline name
// by adding the package version defined in the package manifest.
// It fails if the referenced destination pipeline doesn't exist.
func ReadTransformDefinitionFile(transformPath, packageRoot string) ([]byte, TransformDefinition, error) {
	manifest, err := ReadPackageManifestFromPackageRoot(packageRoot)
	if err != nil {
		return nil, TransformDefinition{}, fmt.Errorf("could not read package manifest: %w", err)
	}

	if manifest.Version == "" {
		return nil, TransformDefinition{}, fmt.Errorf("package version is not defined in the package manifest")
	}

	t, err := template.New(filepath.Base(transformPath)).Funcs(template.FuncMap{
		"ingestPipelineName": func(pipelineName string) (string, error) {
			if pipelineName == "" {
				return "", fmt.Errorf("ingest pipeline name is empty")
			}
			return fmt.Sprintf("%s-%s", manifest.Version, pipelineName), nil
		},
	}).ParseFiles(transformPath)
	if err != nil {
		return nil, TransformDefinition{}, fmt.Errorf("parsing transform template failed (path: %s): %w", transformPath, err)
	}

	var rendered bytes.Buffer
	err = t.Execute(&rendered, nil)
	if err != nil {
		return nil, TransformDefinition{}, fmt.Errorf("executing template failed: %w", err)
	}
	cfg, err := yaml.NewConfig(rendered.Bytes(), ucfg.PathSep("."))
	if err != nil {
		return nil, TransformDefinition{}, fmt.Errorf("reading file failed (path: %s): %w", transformPath, err)
	}

	var definition TransformDefinition
	err = cfg.Unpack(&definition)
	if err != nil {
		return nil, TransformDefinition{}, fmt.Errorf("failed to parse transform file \"%s\": %w", transformPath, err)
	}

	if definition.Dest.Pipeline == "" {
		return rendered.Bytes(), definition, nil
	}

	// Is it using the Ingest pipeline defined in the package (elasticsearch/ingest_pipeline/<version>-<pipeline>.yml)?
	// <version>-<pipeline>.yml
	// example: 0.1.0-pipeline_extract_metadata

	pipelineFileName := fmt.Sprintf("%s.yml", strings.TrimPrefix(definition.Dest.Pipeline, manifest.Version+"-"))
	_, err = os.Stat(filepath.Join(packageRoot, "elasticsearch", "ingest_pipeline", pipelineFileName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, TransformDefinition{}, fmt.Errorf("checking for destination ingest pipeline file %s: %w", pipelineFileName, err)
	}
	if err == nil {
		return rendered.Bytes(), definition, nil
	}

	// Is it using the Ingest pipeline from any data stream (data_stream/*/elasticsearch/pipeline/*.yml)?
	// <data_stream>-<version>-<data_stream_pipeline>.yml
	// example: metrics-aws_billing.cur-0.1.0-pipeline_extract_metadata
	dataStreamRoots, err := filepath.Glob(filepath.Join(packageRoot, "data_stream", "*"))
	if err != nil {
		return nil, TransformDefinition{}, fmt.Errorf("error finding data streams: %w", err)
	}

	for _, dataStreamRoot := range dataStreamRoots {
		matched, err := filepath.Glob(filepath.Join(dataStreamRoot, "elasticsearch", "ingest_pipeline", "*.yml"))
		if err != nil {
			return nil, TransformDefinition{}, fmt.Errorf("error finding ingest pipelines in data stream %s: %w", dataStreamRoot, err)
		}
		dataStreamName := filepath.Base(dataStreamRoot)
		for _, pipelinePath := range matched {
			dataStreamPipelineName := strings.TrimSuffix(filepath.Base(pipelinePath), filepath.Ext(pipelinePath))
			expectedSuffix := fmt.Sprintf("-%s.%s-%s-%s.yml", manifest.Name, dataStreamName, manifest.Version, dataStreamPipelineName)
			if strings.HasSuffix(pipelineFileName, expectedSuffix) {
				return rendered.Bytes(), definition, nil
			}
		}
	}
	pipelinePaths, err := filepath.Glob(filepath.Join(packageRoot, "data_stream", "*", "elasticsearch", "ingest_pipeline", "*.yml"))
	if err != nil {
		return nil, TransformDefinition{}, fmt.Errorf("error finding ingest pipelines in data streams: %w", err)
	}
	for _, pipelinePath := range pipelinePaths {
		dataStreamPipelineName := strings.TrimSuffix(filepath.Base(pipelinePath), filepath.Ext(pipelinePath))
		if strings.HasSuffix(pipelineFileName, fmt.Sprintf("-%s-%s.yml", manifest.Version, dataStreamPipelineName)) {
			return rendered.Bytes(), definition, nil
		}
	}

	return nil, TransformDefinition{}, fmt.Errorf("destination ingest pipeline file %s not found: incorrect version used in pipeline or unknown pipeline", pipelineFileName)
}

// ReadTransformsFromPackageRoot looks for transforms in the given package root.
func ReadTransformsFromPackageRoot(packageRoot string) ([]Transform, error) {
	files, err := filepath.Glob(filepath.Join(packageRoot, "elasticsearch", "transform", "*", "transform.yml"))
	if err != nil {
		return nil, fmt.Errorf("failed matching files with transform definitions: %w", err)
	}

	var transforms []Transform
	for _, file := range files {
		_, definition, err := ReadTransformDefinitionFile(file, packageRoot)
		if err != nil {
			return nil, fmt.Errorf("failed reading transform definition file %q: %w", file, err)
		}

		transforms = append(transforms, Transform{
			Name:       filepath.Base(filepath.Dir(file)),
			Path:       file,
			Definition: definition,
		})
	}

	return transforms, nil
}

func ReadPackageManifestBytes(contents []byte) (*PackageManifest, error) {
	cfg, err := yaml.NewConfig(contents, ucfg.PathSep("."))
	if err != nil {
		return nil, fmt.Errorf("reading manifest file failed: %w", err)
	}

	var m PackageManifest
	err = cfg.Unpack(&m)
	if err != nil {
		return nil, fmt.Errorf("unpacking package manifest failed: %w", err)
	}
	return &m, nil
}

func ReadDataStreamManifestBytes(contents []byte) (*DataStreamManifest, error) {
	cfg, err := yaml.NewConfig(contents, ucfg.PathSep("."))
	if err != nil {
		return nil, fmt.Errorf("reading manifest file failed: %w", err)
	}

	var m DataStreamManifest
	err = cfg.Unpack(&m)
	if err != nil {
		return nil, fmt.Errorf("unpacking data stream manifest failed: %w", err)
	}
	return &m, nil
}

// ReadDataStreamManifest reads and parses the given data stream manifest file.
func ReadDataStreamManifest(path string) (*DataStreamManifest, error) {
	cfg, err := yaml.NewConfigWithFile(path, ucfg.PathSep("."))
	if err != nil {
		return nil, fmt.Errorf("reading file failed (path: %s): %w", path, err)
	}

	var m DataStreamManifest
	err = cfg.Unpack(&m)
	if err != nil {
		return nil, fmt.Errorf("unpacking data stream manifest failed (path: %s): %w", path, err)
	}

	m.Name = filepath.Base(filepath.Dir(path))
	return &m, nil
}

// ReadDataStreamManifestFromPackageRoot reads and parses the manifest of the given
// data stream from the given package root.
func ReadDataStreamManifestFromPackageRoot(packageRoot string, name string) (*DataStreamManifest, error) {
	return ReadDataStreamManifest(filepath.Join(packageRoot, "data_stream", name, DataStreamManifestFile))
}

// ReadAllDataStreamManifests reads the manifests for all data streams in a package.
func ReadAllDataStreamManifests(packageRoot string) ([]DataStreamManifest, error) {
	dirs, err := os.ReadDir(filepath.Join(packageRoot, "data_stream"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not list data streams: %w", err)
	}
	var manifests []DataStreamManifest
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		m, err := ReadDataStreamManifestFromPackageRoot(packageRoot, dir.Name())
		if err != nil {
			return nil, fmt.Errorf("could not read data stream manifest for %q: %w", dir.Name(), err)
		}
		manifests = append(manifests, *m)
	}
	return manifests, nil
}

// FilterDatastreamsForPolicyTemplate returns the subset of the provided data
// streams that belong to the given policy template. When the policy template
// declares an explicit DataStreams list, only data streams whose names appear
// in that list are returned; otherwise all provided data streams are returned.
func FilterDatastreamsForPolicyTemplate(datastreams []DataStreamManifest, pt PolicyTemplate) []DataStreamManifest {
	if len(pt.DataStreams) == 0 {
		return datastreams
	}
	result := make([]DataStreamManifest, 0, len(pt.DataStreams))
	for _, ds := range datastreams {
		if slices.Contains(pt.DataStreams, ds.Name) {
			result = append(result, ds)
		}
	}
	return result
}

// GetPipelineNameOrDefault returns the name of the data stream's pipeline, if one is explicitly defined in the
// data stream manifest. If not, the default pipeline name is returned.
func (dsm *DataStreamManifest) GetPipelineNameOrDefault() string {
	if dsm.Elasticsearch != nil && dsm.Elasticsearch.IndexTemplate != nil && dsm.Elasticsearch.IndexTemplate.IngestPipeline != nil && dsm.Elasticsearch.IndexTemplate.IngestPipeline.Name != "" {
		return dsm.Elasticsearch.IndexTemplate.IngestPipeline.Name
	}
	return defaultPipelineName
}

// IndexTemplateName returns the name of the Elasticsearch index template that would be installed
// for this data stream.
// The template name starts with dot "." if the datastream is hidden which is consistent with kibana implementation
// https://github.com/elastic/kibana/blob/3955d0dc819fec03f68cd1d931f64da8472e34b2/x-pack/plugins/fleet/server/services/epm/elasticsearch/index.ts#L14
//
// When usesOTel is true, the data stream uses the otelcol input, and Kibana names its index template
// with the ".otel" suffix so it doesn't collide with the template of an ECS data stream with the same
// dataset. Kibana doesn't add the dot prefix to the name of hidden OTel data streams.
// Use DataStreamManifest.UsesOTelCollectorInput to know if a data stream uses the otelcol input.
func (dsm *DataStreamManifest) IndexTemplateName(pkgName string, usesOTel bool) string {
	if usesOTel {
		return fmt.Sprintf("%s-%s%s", dsm.Type, dsm.datasetOrDefault(pkgName), OTelIndexTemplateSuffix)
	}
	return fmt.Sprintf("%s%s-%s", dsm.indexTemplateNamePrefix(), dsm.Type, dsm.datasetOrDefault(pkgName))
}

// datasetOrDefault returns the dataset of the data stream, or {pkgName}.{name} if it is not set.
func (dsm *DataStreamManifest) datasetOrDefault(pkgName string) string {
	if dsm.Dataset == "" {
		return fmt.Sprintf("%s.%s", pkgName, dsm.Name)
	}
	return dsm.Dataset
}

// UsesOTelCollectorInput returns true if the data stream uses the otelcol input type or sets
// use_otel_suffix, which is only allowed on data streams without inputs. For input packages the
// singular PolicyTemplate.Input field is checked directly.
// Composable integration packages only have their input types resolved in the built package, so
// the manifests of a built package are expected for them.
func (dsm *DataStreamManifest) UsesOTelCollectorInput(pkgManifest *PackageManifest) bool {
	// Input packages expose the input type directly in the singular Input field.
	if slices.ContainsFunc(pkgManifest.PolicyTemplates, func(t PolicyTemplate) bool {
		return t.Input == OTelCollectorInputType
	}) {
		return true
	}
	if dsm.UseOtelSuffix {
		return true
	}
	if len(dsm.Streams) == 0 {
		return false
	}

	inputName := dsm.Streams[0].Input
	for _, pt := range pkgManifest.PolicyTemplates {
		if input := pt.FindInput(inputName); input != nil {
			return input.Type == OTelCollectorInputType
		}
	}
	return false
}

// DataStreamsUsingOTelCollectorInput returns the names of the data streams of the package in
// packageRoot that use the otelcol input. The package root of a built package is expected so that
// the input types of composable integration packages are resolved.
func DataStreamsUsingOTelCollectorInput(packageRoot string) (map[string]bool, error) {
	pkgManifest, err := ReadPackageManifestFromPackageRoot(packageRoot)
	if err != nil {
		return nil, fmt.Errorf("reading package manifest failed: %w", err)
	}

	dsManifestPaths, err := filepath.Glob(filepath.Join(packageRoot, "data_stream", "*", DataStreamManifestFile))
	if err != nil {
		return nil, fmt.Errorf("could not read data stream manifest file paths: %w", err)
	}

	otelDataStreams := make(map[string]bool)
	for _, dsManifestPath := range dsManifestPaths {
		dsManifest, err := ReadDataStreamManifest(dsManifestPath)
		if err != nil {
			return nil, fmt.Errorf("reading data stream manifest failed: %w", err)
		}
		if dsManifest.UsesOTelCollectorInput(pkgManifest) {
			otelDataStreams[dsManifest.Name] = true
		}
	}
	return otelDataStreams, nil
}

func (dsm *DataStreamManifest) indexTemplateNamePrefix() string {
	if dsm.Hidden {
		return "."
	}
	return ""
}

// FindInput returns the first input matching effectiveName, checked against the
// input's Name qualifier first (when set) and then its Type. Use this when the
// effectiveName may be a name qualifier (set on inputs that share a type) rather
// than a bare type string.
func (pt *PolicyTemplate) FindInput(effectiveName string) *Input {
	for i := range pt.Inputs {
		input := &pt.Inputs[i]
		if (input.Name != "" && input.Name == effectiveName) || input.Type == effectiveName {
			return input
		}
	}
	return nil
}

// IsComposableIntegration reports whether the package is an integration that requires
// input packages. The input types of its policy templates and data streams are only
// resolved from the required input packages when the package is built.
func (m *PackageManifest) IsComposableIntegration() bool {
	return m.Type == "integration" && m.Requires != nil && len(m.Requires.Input) > 0
}

func isPackageManifest(path string) (bool, error) {
	m, err := ReadPackageManifest(path)
	if err != nil {
		return false, fmt.Errorf("reading package manifest failed (path: %s): %w", path, err)
	}
	return slices.Contains(AllowedPackageTypes, m.Type) && m.Version != "", nil
}

func isDataStreamManifest(path string) (bool, error) {
	m, err := ReadDataStreamManifest(path)
	if err != nil {
		return false, fmt.Errorf("reading package manifest failed (path: %s): %w", path, err)
	}
	return m.Title != "" &&
			(m.Type == dataStreamTypeLogs || m.Type == dataStreamTypeMetrics || m.Type == dataStreamTypeSynthetics || m.Type == dataStreamTypeTraces),
		nil
}

// GetDataStreamIndex returns the index of the stream in ds whose input name
// matches inputName. If inputName is empty, returns 0 (first stream). If no
// stream matches, logs a debug message and falls back to index 0.
func GetDataStreamIndex(inputName string, ds DataStreamManifest) int {
	if inputName == "" {
		return 0
	}
	for i, s := range ds.Streams {
		if s.Input == inputName {
			return i
		}
	}
	logger.Debugf("no stream found with input %q in data stream %q, using first stream", inputName, ds.Name)
	return 0
}

// FindPolicyTemplateForInput returns the name of the policy template that
// applies to the given data stream and input type. Pass nil for ds when
// working with input packages. An error is returned when no template matches
// or when multiple templates match and the result would be ambiguous.
func FindPolicyTemplateForInput(pkg *PackageManifest, ds *DataStreamManifest, inputName string) (string, error) {
	if ds != nil {
		return findPolicyTemplateForDataStream(*pkg, *ds, inputName)
	}
	return findPolicyTemplateForInputPackage(*pkg, inputName)
}

func findPolicyTemplateForDataStream(pkg PackageManifest, ds DataStreamManifest, inputName string) (string, error) {
	if inputName == "" {
		if len(ds.Streams) == 0 {
			return "", errors.New("no streams declared in data stream manifest")
		}
		inputName = ds.Streams[0].Input
	}

	var matchedPolicyTemplates []string
	for _, policyTemplate := range pkg.PolicyTemplates {
		// Does this policy_template include an input for this identifier (name or type)?
		if policyTemplate.FindInput(inputName) == nil {
			continue
		}

		// Does the policy_template apply to this data stream (when data streams are specified)?
		if len(policyTemplate.DataStreams) > 0 && !slices.Contains(policyTemplate.DataStreams, ds.Name) {
			continue
		}

		matchedPolicyTemplates = append(matchedPolicyTemplates, policyTemplate.Name)
	}

	switch len(matchedPolicyTemplates) {
	case 1:
		return matchedPolicyTemplates[0], nil
	case 0:
		return "", fmt.Errorf("no policy template was found for data stream %q "+
			"with input type %q: verify that you have included the data stream "+
			"and input in the package's policy_template list", ds.Name, inputName)
	default:
		return "", fmt.Errorf("ambiguous result: multiple policy templates ([%s]) "+
			"were found that apply to data stream %q with input type %q: please "+
			"specify the 'policy_template' in the system test config",
			strings.Join(matchedPolicyTemplates, ", "), ds.Name, inputName)
	}
}

func findPolicyTemplateForInputPackage(pkg PackageManifest, inputName string) (string, error) {
	if inputName == "" {
		if len(pkg.PolicyTemplates) == 0 {
			return "", errors.New("no policy templates specified for input package")
		}
		inputName = pkg.PolicyTemplates[0].Input
	}

	var matched []string
	for _, policyTemplate := range pkg.PolicyTemplates {
		if policyTemplate.Input != inputName {
			continue
		}
		matched = append(matched, policyTemplate.Name)
	}

	switch len(matched) {
	case 1:
		return matched[0], nil
	case 0:
		return "", fmt.Errorf("no policy template was found "+
			"with input type %q: verify that you have included the data stream "+
			"and input in the package's policy_template list", inputName)
	default:
		return "", fmt.Errorf("ambiguous result: multiple policy templates ([%s]) "+
			"with input type %q: please "+
			"specify the 'policy_template' in the system test config",
			strings.Join(matched, ", "), inputName)
	}
}

// SelectPolicyTemplateByName returns the policy template with the given name.
func SelectPolicyTemplateByName(policies []PolicyTemplate, name string) (PolicyTemplate, error) {
	for _, pt := range policies {
		if pt.Name == name {
			return pt, nil
		}
	}
	return PolicyTemplate{}, fmt.Errorf("policy template %q not found", name)
}
