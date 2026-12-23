<!--
WARNING: This is a generated file. Do NOT edit it manually. To regenerate this file, run `make update-readme`.
-->

# elastic-package

`elastic-package` is a command line tool, written in Go, used for developing Elastic packages. It can help you lint, format,
test and build your packages. Learn about each of these and other features in [_Commands_](#commands) below.

Currently, `elastic-package` only supports packages of type [Elastic Integrations](https://github.com/elastic/integrations).

Please review the [integrations contributing guide](https://github.com/elastic/integrations/blob/main/CONTRIBUTING.md) to learn how to build and develop packages, understand the release procedure and
explore the builder tools.

## Getting started

### Install with a script (recommended)

The quickest way to install or update `elastic-package` is with the install script. It automatically detects
your operating system and architecture, downloads the latest release, and installs the binary to `/usr/local/bin`
(override with the `INSTALL_DIR` environment variable):

```bash
curl -fsSL https://raw.githubusercontent.com/elastic/elastic-package/main/scripts/install.sh | bash
```

To install to a custom directory (no `sudo` required):

```bash
curl -fsSL https://raw.githubusercontent.com/elastic/elastic-package/main/scripts/install.sh | INSTALL_DIR=$HOME/.local/bin bash
```

The script supports macOS (darwin) and Linux on `amd64`, `arm64`, and `386` architectures.
On macOS it automatically removes the quarantine attribute so the binary can run without Gatekeeper warnings.

To install a specific version, pass `--version`:

```bash
curl -fsSL https://raw.githubusercontent.com/elastic/elastic-package/main/scripts/install.sh | bash -s -- --version 0.125.0
```

On **Windows**, use the PowerShell script instead:

```powershell
irm https://raw.githubusercontent.com/elastic/elastic-package/main/scripts/install.ps1 | iex
```

To install a specific version on Windows:

```powershell
& ([scriptblock]::Create((irm 'https://raw.githubusercontent.com/elastic/elastic-package/main/scripts/install.ps1'))) -Version 0.125.0
```

To install to a custom directory on Windows:

```powershell
$env:INSTALL_DIR = "$env:USERPROFILE\.local\bin"
irm https://raw.githubusercontent.com/elastic/elastic-package/main/scripts/install.ps1 | iex
```

The PowerShell script defaults to `%LOCALAPPDATA%\Programs\elastic-package` and adds that directory to
your user `PATH` automatically. It supports `amd64`, `arm64`, and `386` architectures, and requires
PowerShell 5.1 or later (included with Windows 10 and later).
Both scripts skip the download if the installed version is already up to date.

### Manual download

Download the latest release directly from the [Releases](https://github.com/elastic/elastic-package/releases/latest) page.

On macOS, use `xattr -r -d com.apple.quarantine elastic-package` after downloading to allow the binary to run.

### Install with Go

You may also use `go install`, but you will not be able to use the `elastic-package version` command or check for updates.

```bash
go install github.com/elastic/elastic-package@latest
```

_Please make sure that you've correctly [setup environment variables](https://golang.org/doc/gopath_code.html#GOPATH) -
`$GOPATH` and `$PATH`, and `elastic-package` is accessible from your `$PATH`._

Change directory to the package under development.

```bash
cd my-package
```

Run the `help` command and see available commands:

```bash
elastic-package help
```

Some sub-commands are Docker-based, check you also have Docker installed. In case you are using Podman Desktop, check [this guide](./docs/howto/use_podman.md) to make it compatible.

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md) for setup and the pull request flow, and [AGENTS.md](AGENTS.md) for the contribution rules.

Even though the project is "go-gettable", there is the [`Makefile`](./Makefile) present, which can be used to build,
install, format the source code among others. Some examples of the available targets are:

`make build` - build the tool source

`make clean` - delete elastic-package binary and build folder

`make format` - format the Go code

`make check` - one-liner, used by CI to verify if source code is ready to be pushed to the repository

`make install` - build the tool source and move binary to `$GOBIN`

`make gomod` - ensure go.mod and go.sum are up to date

`make update` - update README.md file

`make licenser` - add the Elastic license header in the source code

To start developing, download and build the latest main of `elastic-package` binary:

```bash
git clone https://github.com/elastic/elastic-package.git
cd elastic-package
make build
```

When developing on Windows, please use the `core.autocrlf=input` or `core.autocrlf=false` option to avoid issues with CRLF line endings:
```bash
git clone --config core.autocrlf=input https://github.com/elastic/elastic-package.git
cd elastic-package
make build
```

This option can be also configured on existing clones with the following commands. Be aware that these commands
will remove uncommitted changes.
```bash
git config core.autocrlf input
git rm --cached -r .
git reset --hard
```

### Testing with integrations repository

While working on a new branch, it is interesting to test these changes
with all the packages defined in the [integrations repository](https://github.com/elastic/integrations).
This allows to test a much wider scenarios than the test packages that are defined in this repository.

This test can be triggered automatically directly from your Pull Request by adding a comment `test integrations`. Example:
- Comment: https://github.com/elastic/elastic-package/pull/1335#issuecomment-1619721861
- Pull Request created in integrations repository: https://github.com/elastic/integrations/pull/6756

This comment triggers this [Buildkite pipeline](https://github.com/elastic/elastic-package/blob/6f084e21561105ac9773acab00c3439251f111a0/.buildkite/pipeline.test-with-integrations-repo.yml) ([Buildkite job](https://buildkite.com/elastic/elastic-package-test-with-integrations)).

This pipeline creates a new draft Pull Request in integration updating the required dependencies to test your own changes. As a new pull request is created, a CI
job will be triggered to test all the packages defined in this repository. A new comment with the link to this new Pull Request will be posted in your package-spec Pull Request.

**IMPORTANT**: Remember to close this PR in the integrations repository once you close the package-spec Pull Request.

Usually, this process would require the following manual steps:
1. Create your elastic-package pull request and push all your commits
2. Get the SHA of the latest changeset of your PR:
   ```bash
    $ git show -s --pretty=format:%H
   1131866bcff98c29e2c84bcc1c772fff4307aaca
   ```
3. Go to the integrations repository, and update go.mod and go.sum with that changeset:
   ```bash
   cd /path/to/integrations/repository
   go mod edit -replace github.com/elastic/elastic-package=github.com/<your_github_user>/elastic-package@1131866bcff98c29e2c84bcc1c772fff4307aaca
   go mod tidy
   ```
4. Push these changes into a branch and create a Pull Request
    - Creating this PR would automatically trigger a new build of the corresponding Buildkite pipeline.


### Testing with Elastic serverless

While working on a branch, it might be interesting to test your changes using
a project created in [Elastic serverless](https://docs.elastic.co/serverless), instead of spinning up a local
Elastic stack. To do so, you can add a new comment while developing in your Pull request
a comment like `test serverless`.

Adding that comment in your Pull Request will create a new build of this
[Buildkite pipeline](https://buildkite.com/elastic/elastic-package-test-serverless).
This pipeline creates a new Serverless project and run some tests with the packages defined
in the `test/packages/parallel` folder. Currently, there are some differences with respect to testing
with a local Elastic stack:
- System tests are not executed.
- Disabled comparison of results in pipeline tests to avoid errors related to GeoIP fields
- Pipeline tests cannot be executed with coverage flags.

At the same time, this pipeline is going to be triggered daily to test the latest contents
of the main branch with an Elastic serverless project.


## Commands

`elastic-package` currently offers the commands listed below.

Some commands have a _global context_, meaning that they can be executed from anywhere and they will have the
same result. Other commands have a _package context_; these must be executed from somewhere under a package's
root folder and they will operate on the contents of that package.

For more details on a specific command, run `elastic-package help <command>`.

### `elastic-package help`

_Context: global_

Use this command to get a listing of all commands available under `elastic-package` and a brief
description of what each command does.

### `elastic-package completion`

_Context: global_

Use this command to output shell completion information.

The command output shell completions information (for `bash`, `zsh`, `fish` and `powershell`). The output can be sourced in the shell to enable command completion.

Run `elastic-package completion` and follow the instruction for your shell.

### `elastic-package benchmark`

_Context: package_

Use this command to run benchmarks on a package. Currently, the following types of benchmarks are available:

#### Pipeline Benchmarks

These benchmarks allow you to benchmark any Ingest Node Pipelines defined by your packages.

For details on how to configure pipeline benchmarks for a package, review the [HOWTO guide](./docs/howto/pipeline_benchmarking.md).

#### Rally Benchmarks

These benchmarks allow you to benchmark an integration corpus with rally.

For details on how to configure rally benchmarks for a package, review the [HOWTO guide](./docs/howto/rally_benchmarking.md).

#### Stream Benchmarks

These benchmarks allow you to benchmark ingesting real time data.
You can stream data to a remote ES cluster setting the following environment variables:

```
ELASTIC_PACKAGE_ELASTICSEARCH_HOST=https://my-deployment.es.eu-central-1.aws.foundit.no
ELASTIC_PACKAGE_ELASTICSEARCH_USERNAME=elastic
ELASTIC_PACKAGE_ELASTICSEARCH_PASSWORD=changeme
ELASTIC_PACKAGE_KIBANA_HOST=https://my-deployment.kb.eu-central-1.aws.foundit.no:9243
```

#### System Benchmarks

These benchmarks allow you to benchmark an integration end to end.

For details on how to configure system benchmarks for a package, review the [HOWTO guide](./docs/howto/system_benchmarking.md).

### `elastic-package benchmark pipeline`

_Context: package_

Run pipeline benchmarks for the package.

### `elastic-package benchmark rally`

_Context: package_

Run rally benchmarks for the package (esrally needs to be installed in the path of the system).

### `elastic-package benchmark stream`

_Context: package_

Run stream benchmarks for the package.

### `elastic-package benchmark system`

_Context: package_

Run system benchmarks for the package.

### `elastic-package build`

_Context: package_

Use this command to build a package.

Built packages are stored in the "build/" folder located at the root folder of the local Git repository checkout that contains your package folder. The command will also render the README file in your package folder if there is a corresponding template file present in "_dev/build/docs/README.md". All "_dev" directories under your package will be omitted. For details on how to generate and syntax of this README, see the [HOWTO guide](./docs/howto/add_package_readme.md).

Built packages are served up by the Elastic Package Registry running locally (see "elastic-package stack"). If you want a local package to be served up by the local Elastic Package Registry, make sure to build that package first using "elastic-package build".

Built packages can also be published to the global package registry service.

When the package declares required input packages ("requires.input" in manifest.yml), the build downloads those input packages from the configured package registry (see "package_registry.base_url" in ~/.elastic-package/config.yml). The build then incorporates their policy and data stream templates, merges variable definitions into the integration manifest, bundles data stream field definitions, and resolves package: references on inputs and streams to the effective input types expected by Fleet. For details on using a local or custom registry during development, see the [HOWTO guide](./docs/howto/local_package_registry.md). The README of these packages is rendered with the bundled content. Use "elastic-package check" to verify that the committed README is up to date with it.

If a required input package declares a "data_stream.dataset" var, it is dropped from the bundled data stream vars: an integration fixes its dataset by data stream name, so this var must not be left user-configurable. If the integration needs to declare "data_stream.dataset" itself, it can: either promoted to the input level ("policy_templates[].inputs[].vars"), or directly on the data stream. Both are bundled normally, and if both are declared, Fleet's usual variable-scope precedence applies at policy-render time, with the data-stream-level value taking precedence over the input-level one.

When the package is in a package group directory (a directory with a "group.yml" file), the build sets the "group" field in the built manifest and copies "group.yml" and its icons into the built package. For details on package groups, see the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/package_groups.md).

For details on how to enable dependency management, see the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/dependency_management.md).

### `elastic-package changelog`

_Context: package_

Use this command to work with the changelog of the package.

You can use this command to modify the changelog following the expected format and good practices.
This can be useful when introducing changelog entries for changes done by automated processes.


### `elastic-package changelog add`

_Context: package_

Use this command to add an entry to the changelog file.

The entry added will include the given description, type and link. It is added on top of the
last entry in the current version

Alternatively, you can start a new version indicating the specific version, or if it should
be the next major, minor or patch version.

### `elastic-package check`

_Context: package_

Use this command to verify if the package is correct in terms of formatting, validation and building.

It will execute the lint and build commands all at once, in that order.

For packages that declare required input packages ("requires.input" in manifest.yml), the README is regenerated by the build with the content bundled from those packages, which lint can't verify. In this case the command fails, after building the package, if the regenerated README differs from the one that was committed. The committed README is restored if the command fails, so run the build command to regenerate it and commit the changes.

When the package is in a package group directory (a directory with a "group.yml" file), the command also validates the group. Run from the group directory, it validates only the group and builds nothing. For details on package groups, see the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/package_groups.md).

### `elastic-package clean`

_Context: package_

Use this command to clean resources used for building the package.

The command will remove built package files (in build/), files needed for managing the development stack (in ~/.elastic-package/stack/development) and stack service logs (in ~/.elastic-package/tmp/service_logs and ~/.elastic-package/profiles/<profile>/service_logs/).

### `elastic-package create`

_Context: global_

Use this command to create a new package or add more data streams.

The command can help bootstrap the first draft of a package using embedded package template. It can be used to extend the package with more data streams.

For details on how to create a new package, review the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/create_new_package.md).

### `elastic-package create data-stream`

_Context: global_

Use this command to create a new data stream.

The command can extend the package with a new data stream using embedded data stream template and wizard.

### `elastic-package create package`

_Context: global_

Use this command to create a new package.

The command can bootstrap the first draft of a package using embedded package template and wizard.

### `elastic-package dump`

_Context: global_

Use this command as an exploratory tool to dump resources from Elastic Stack (objects installed as part of package and agent policies).

### `elastic-package dump agent-policies`

_Context: global_

Use this command to dump agent policies created by Fleet as part of a package installation.

Use this command as an exploratory tool to dump agent policies as they are created by Fleet when installing a package. Dumped agent policies are stored in files as they are returned by APIs of the stack, without any processing.

If no flag is provided, by default this command dumps all agent policies created by Fleet.

If --package flag is provided, this command dumps all agent policies that the given package has been assigned to it.

### `elastic-package dump installed-objects`

_Context: global_

Use this command to dump objects installed by Fleet as part of a package.

Use this command as an exploratory tool to dump objects as they are installed by Fleet when installing a package. Dumped objects are stored in files as they are returned by APIs of the stack, without any processing.

### `elastic-package edit`

_Context: package_

Use this command to edit assets relevant for the package, e.g. Kibana dashboards.

### `elastic-package edit dashboards`

_Context: package_

Use this command to make dashboards editable.

Pass a comma-separated list of dashboard ids with -d or use the interactive prompt to make managed dashboards editable in Kibana.

### `elastic-package export`

_Context: package_

Use this command to export assets relevant for the package, e.g. Kibana dashboards or workflows.

### `elastic-package export dashboards`

_Context: package_

Use this command to export dashboards with referenced objects from the Kibana instance.

Use this command to download selected dashboards and other associated saved objects from Kibana. This command adjusts the downloaded saved objects according to package naming conventions (prefixes, unique IDs) and writes them locally into folders corresponding to saved object types (dashboard, visualization, map, etc.).

### `elastic-package export ingest-pipelines`

_Context: package_

Use this command to export ingest pipelines with referenced pipelines from the Elasticsearch instance.

Use this command to download selected ingest pipelines and its referenced processor pipelines from Elasticsearch. Select data stream or the package root directories to download the pipelines. Pipelines are downloaded as is and will need adjustment to meet your package needs.

### `elastic-package export workflows`

_Context: package_

Use this command to export workflows from the Kibana instance.

Use this command to download selected workflows from Kibana and store them as workflow assets of the package, in the kibana/workflow directory. Workflows are stored disabled, as required for package assets, in files named after the package and the workflow name.

### `elastic-package find [flags]`

_Context: package_

[Technical Preview]
This command gives you a list of all packages based on the given query.

The command will search for packages in the working directory up to the depth set by --depth (default 3) and return the list of packages that match the given criteria. When run from the root of a repository, the default depth also finds packages nested under a group directory (e.g. packages/<group>/<package>).

Use --change-directory to change the working directory and --depth to change the depth of the search.

### `elastic-package foreach [flags] -- <SUBCOMMAND>`

_Context: package_

[Technical Preview]
Execute a command for each package matching the given query flags.

This command combines query capabilities with command execution, allowing you to run any elastic-package subcommand across multiple packages in a single operation.

The command uses the same query flags as the 'find' command to select packages, then executes the specified subcommand for each matched package.

Allowed subcommands:
build, check, changelog, clean, format, install, lint, requires, test, uninstall, update

### `elastic-package format`

_Context: package_

Use this command to format the package files.

The formatter supports JSON and YAML format, and skips "ingest_pipeline" directories as it's hard to correctly format Handlebars template files. Formatted files are being overwritten.

### `elastic-package install`

_Context: package_

Use this command to install the package in Kibana.

The command uses Kibana API to install the package in Kibana. The package must be exposed via the Package Registry or built locally in zip format so they can be installed using --zip parameter. Zip packages can be installed directly in Kibana >= 8.7.0. More details in this [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/install_package.md).

### `elastic-package links`

_Context: global_

Use this command to manage linked files in the repository.

### `elastic-package links check`

_Context: global_

Use this command to check if linked files references inside the current directory are up to date.

### `elastic-package links list`

_Context: global_

Use this command to list all packages that have linked file references that include the current directory.

### `elastic-package links update`

_Context: global_

Use this command to update all linked files references inside the current directory.

### `elastic-package lint`

_Context: package_

Use this command to validate the contents of a package using the package specification (see: https://github.com/elastic/package-spec).

The command ensures that the package is aligned with the package spec and the README file is up-to-date with its template (if present).

For packages that declare required input packages ("requires.input" in manifest.yml), the sections of the README generated from those packages ({{ fields }} and {{ inputDocs }}) can't be verified without building the package, so lint only checks the rest of the README. Run "elastic-package check" to verify them: it builds the package and fails if the regenerated README differs from the committed one.

When the package is in a package group directory (a directory with a "group.yml" file), the command also validates the group. Run from the group directory, it validates only the group. For details on package groups, see the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/package_groups.md).

### `elastic-package modify`

_Context: package_

Use this command to apply modifications to a package.

These modifications can range from applying best practices, generating ingest pipeline tags, and more. Run this command without any arguments to see a list of modifiers.

Use --modifiers to specify which modifiers to run, separated by commas.


### `elastic-package profiles`

_Context: global_

Use this command to add, remove, and manage multiple config profiles.

Individual user profiles appear in ~/.elastic-package/stack, and contain all the config files needed by the "stack" subcommand.
Once a new profile is created, it can be specified with the -p flag, or the ELASTIC_PACKAGE_PROFILE environment variable.
User profiles can be configured with a "config.yml" file in the profile directory.

### `elastic-package profiles create`

_Context: global_

Create a new profile.

### `elastic-package profiles delete`

_Context: global_

Delete a profile.

### `elastic-package profiles list`

_Context: global_

List available profiles.

### `elastic-package profiles use`

_Context: global_

Sets the profile to use when no other is specified.

### `elastic-package report`

_Context: package_

Use this command to generate various reports relative to the packages. Currently, the following types of reports are available:

#### Benchmark report for Github

These report will be generated by comparing local benchmark results against ones from another benchmark run.
The report will show performance differences between both runs.

It is formatted as a Markdown Github comment to use as part of the CI results.


### `elastic-package report benchmark`

_Context: package_

Generate a benchmark report comparing local results against ones from another benchmark run.

### `elastic-package requires`

_Context: package_

Manage requires dependencies for integration packages (requires.input and requires.content in manifest.yml).

Use "requires update" to bump requires.input and requires.content versions from the package registry,
respecting the integration package Kibana version constraint.

### `elastic-package requires update`

_Context: package_

Update requires.input and requires.content pins to the latest registry versions compatible with this package's Kibana constraint.

By default manifest.yml is updated. Use --dry-run to report available bumps without writing the manifest.
Version pins must be exact semver versions (constraints such as ^0.3.0 are not accepted).

Use --format table (default) or json to control output. JSON includes package, codeowner, and proposals for CI automation; table prints a human-readable summary.
Use --prerelease to include pre-release versions when searching the registry; by default only stable versions are considered.

Use --changelog to add a changelog entry per bumped dependency and bump the package version in manifest.yml and changelog.yml.
The package version is bumped by the largest semver tier across all applied bumps (major over minor over patch).
Use --changelog-type to override the entry type for all generated entries (bugfix, enhancement or breaking-change); by default major bumps map to breaking-change and minor or patch bumps map to enhancement.
--changelog-type requires --changelog.

When a newer dependency exists but requires a higher Kibana version than this package allows, a warning is printed suggesting to bump conditions.kibana.version on the integration package.

### `elastic-package service`

_Context: package_

Use this command to boot up the service stack that can be observed with the package.

The command manages lifecycle of the service stack defined for the package ("_dev/deploy") for package development and testing purposes.

### `elastic-package service up`

_Context: package_

Boot up the service stack defined for the package ("_dev/deploy") until it is interrupted.

By default, the service used is the one named after the package in the docker-compose file, with the name in the manifest of the package (not with the name of its folder), the same as in system tests. Use the --service flag to use a service with a different name.

### `elastic-package stack`

_Context: global_

Use this command to spin up a Docker-based Elastic Stack consisting of Elasticsearch, Kibana, and the Package Registry. By default the latest released version of the stack is spun up but it is possible to specify a different version, including SNAPSHOT versions by appending --version <version>.

Use --agent-version to specify a different version for the Elastic Agent from the stack.

You can run your own custom images for Elasticsearch, Kibana or Elastic Agent, see [this document](./docs/howto/custom_images.md).

Be aware that a common issue while trying to boot up the stack is that your Docker environments settings are too low in terms of memory threshold.

The stack command can be customized through the elastic-package configuration file located at ~/.elastic-package/config.yml
(see [Elastic Package configuration](https://github.com/elastic/elastic-package/blob/main/README.md#elastic-package-configuration)).

You can use Podman Desktop instead of Docker, see [this document](./docs/howto/use_podman.md)

For details on how to connect the service with the Elastic stack, see the [service command](https://github.com/elastic/elastic-package/blob/main/README.md#elastic-package-service).

### `elastic-package stack down`

_Context: global_

Take down the stack.

### `elastic-package stack dump`

_Context: global_

Dump stack data for debug purposes.

### `elastic-package stack shellinit`

_Context: global_

Use this command to export to the current shell the configuration of the stack managed by elastic-package.

The output of this command is intended to be evaluated by the current shell. For example in bash: 'eval $(elastic-package stack shellinit)'.

Relevant environment variables are:

- ELASTIC_PACKAGE_ELASTICSEARCH_API_KEY
- ELASTIC_PACKAGE_ELASTICSEARCH_HOST
- ELASTIC_PACKAGE_ELASTICSEARCH_USERNAME
- ELASTIC_PACKAGE_ELASTICSEARCH_PASSWORD
- ELASTIC_PACKAGE_KIBANA_HOST
- ELASTIC_PACKAGE_CA_CERT

You can also provide these environment variables manually. In that case elastic-package commands will use these settings.


### `elastic-package stack status`

_Context: global_

Show status of the stack services.

### `elastic-package stack up`

_Context: global_

Use this command to boot up the stack locally.

By default the latest released version of the stack is spun up but it is possible to specify a different version, including SNAPSHOT versions by appending --version <version>.

Use --agent-version to specify a different version for the Elastic Agent from the stack.

You can run your own custom images for Elasticsearch, Kibana or Elastic Agent, see [this document](./docs/howto/custom_images.md).

Be aware that a common issue while trying to boot up the stack is that your Docker environments settings are too low in terms of memory threshold.

You can use Podman Desktop instead of Docker, see [this document](./docs/howto/use_podman.md)

To expose local packages in the Package Registry, build them first and boot up the stack from inside of the Git repository containing the package (e.g. elastic/integrations). They will be copied to the development stack (~/.elastic-package/stack/development) and used to build a custom Docker image of the Package Registry. Starting with Elastic stack version >= 8.7.0, it is not mandatory to be available local packages in the Package Registry to run the tests.

For details on how to connect the service with the Elastic stack, see the [service command](https://github.com/elastic/elastic-package/blob/main/README.md#elastic-package-service).

You can customize your stack using profile settings, see [Elastic Package profiles](https://github.com/elastic/elastic-package/blob/main/README.md#elastic-package-profiles-1) section. These settings can be also overridden with the --parameter flag. Settings configured this way are not persisted.

There are different providers supported, that can be selected with the --provider flag.
- compose: Starts a local stack using Docker Compose. This is the default.
- environment: Prepares an existing stack to be used to test packages. Missing components are started locally using Docker Compose. Environment variables are used to configure the access to the existing Elasticsearch and Kibana instances. You can learn more about this in [this document](./docs/howto/use_existing_stack.md).
- serverless: Uses Elastic Cloud to start a serverless project. Requires an Elastic Cloud API key. You can learn more about this in [this document](./docs/howto/use_serverless_stack.md).

### `elastic-package stack update`

_Context: global_

Update the stack to the most recent versions.

### `elastic-package status [package]`

_Context: package_

Use this command to display the current deployment status of a package.

If a package name is specified, then information about that package is
returned, otherwise this command checks if the current directory is a
package directory and reports its status.

The status command can be customized the URLS for package-registry and the Kibana repository
through the elastic-package configuration file located at ~/.elastic-package/config.yml
(see [Elastic Package configuration](https://github.com/elastic/elastic-package/blob/main/README.md#elastic-package-configuration)).

### `elastic-package test`

_Context: package_

Use this command to run tests on a package. Currently, the following types of tests are available:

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

For details on how to configure and run policy tests, review the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/policy_testing.md).

### `elastic-package test asset`

_Context: package_

Run asset loading tests for the package.

### `elastic-package test pipeline`

_Context: package_

Run pipeline tests for the package.

### `elastic-package test policy`

_Context: package_

Run policy tests for the package.

### `elastic-package test script`

_Context: package_

Run script tests for the package.

### `elastic-package test static`

_Context: package_

Run static files tests for the package.

### `elastic-package test system`

_Context: package_

Run system tests for the package.

The service used by the tests is the one defined in the docker-compose file with the same name as the package in its manifest (not the name of its folder). Use the "service" setting in the test configuration to use a service with a different name. For details, see the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/system_testing.md).

Note: previous versions used the name of the package folder. Packages whose folder and manifest names differ need to define the "service" setting in their tests, or to rename the service in the docker-compose file.

### `elastic-package uninstall`

_Context: package_

Use this command to uninstall the package in Kibana.

The command uses Kibana API to uninstall the package in Kibana. The package must be exposed via the Package Registry.

### `elastic-package update`

_Context: package_

Use this command to update package resources.

The command can help update existing resources in a package. Currently only documentation is supported.

### `elastic-package update documentation`

_Context: package_

Use this command to update package documentation using an AI agent or to get manual instructions for update.

The AI agent supports three modes:
1. Rewrite mode (default): Full documentation regeneration
   - Analyzes your package structure, data streams, and configuration, and generates a new documentation file based on the based on the template and the package context.
2. Modify mode: Targeted documentation changes
   - The LLM will perform a targeted change to the documentation, based on user-provided instructions.
   - Use --modify-prompt flag to provide instructions for non-interactive modifications
3. Evaluate mode: Documentation quality evaluation
   - Use --evaluate flag to run in evaluation mode
   - This mode is intended for quality assurance and testing of the documentation agent.
   - Computes quality metrics (structure, accuracy, completeness, quality scores)
   - To evaluate multiple packages, use the elastic-package for-each command to run evaluation once per package.

For packages with multiple documentation files, the user can specify which file to update in interactive mode, or use the --doc-file flag to specify the file to update in non-interactive mode.

Evaluation mode example:
  # Evaluate the current package (run from package directory)
  elastic-package update documentation --evaluate --evaluate-output-dir ./results

If no LLM provider is configured, this command will print instructions for updating the documentation manually.

Configuration options for LLM providers (environment variables or profile config):
- ELASTIC_PACKAGE_LLM_PROVIDER / llm.provider: Provider name (only Gemini provider currently supported).
- Gemini: GOOGLE_API_KEY / llm.gemini.api_key, GEMINI_MODEL / llm.gemini.model, GEMINI_THINKING_BUDGET / llm.gemini.thinking_budget.

### `elastic-package version`

_Context: global_

Use this command to print the version of elastic-package that you have installed. This is especially useful when reporting bugs.



## Elastic Package configuration

The main configuration is stored in a `config.yml` file located in the elastic-package data directory (`~/.elastic-package`).
This file contains settings that apply globally to all commands and profiles.

In this configuration file you can:
- override docker images used by the stacks created byelastic-package (more info at [custom_images docs](./docs/howto/custom_images.md)).
    - By default, there is no override and the default images of the given stack version are used.
- check the current profile in use (more info at [Elastic Package profiles](#elastic-package-profiles)).
    - This value is updated automatically by the `elastic-package profiles use` command.
- override the schema URLs to be used when building or validating packages.
    - URL to download the ECS schema definition for fields.
    - If not specified, the default value is `https://raw.githubusercontent.com/elastic/ecs`.
- override the Package Registry URL used in the `elastic-package status` command.
    - If not specified, the default value is `https://epr.elastic.co`.
- override the Kibana Repository URL used in the `elastic-package status` command.
    - If not specified, the default value is `https://raw.githubusercontent.com/elastic/kibana`.

Complete example of the `config.yml` file:
```yaml
stack:
    image_ref_overrides: {}
profile:
    current: default
schema_urls:
  ecs_base:  https://raw.githubusercontent.com/elastic/ecs

package_registry:
  base_url: https://epr.elastic.co
status:
  kibana_repository:
    base_url: https://raw.githubusercontent.com/elastic/kibana
```

## Elastic Package profiles

The `profiles` subcommand allows to work with different configurations. By default,
`elastic-package` uses the "default" profile. Other profiles can be created with the
`elastic-package profiles create` command. Once a profile is created, it will have its
own directory inside the elastic-package data directory. Once you have more profiles,
you can change the default with `elastic-package profiles use`.

You can find the profiles in your system with `elastic-package profiles list`.

You can delete profiles with `elastic-package profiles delete`.

Each profile can have a `config.yml` file that allows to persist configuration settings
that apply only to commands using this profile. You can find a `config.yml.example` that
you can copy to start.

The following settings are available per profile:

* `stack.apm_enabled` can be set to true to start an APM server and configure instrumentation
  in services managed by elastic-package. Traces for these services are available in the APM
  UI of the kibana instance managed by elastic-package. Supported only by the compose provider.
  Defaults to false.
* `stack.elastic_cloud.host` can be used to override the address when connecting with
  the Elastic Cloud APIs. It defaults to `https://cloud.elastic.co`.
* `stack.epr.proxy_to` indicates the local Package Registry to proxy requests to the configured
  endpoint. When not set, it uses `https://epr.elastic.co`.
* `stack.epr.base_url` indicates the Package Registry endpoint to use for requests. When not set,
  it uses `https://epr.elastic.co`.
* `stack.geoip_dir` defines a directory with GeoIP databases that can be used by
  Elasticsearch in stacks managed by elastic-package. It is recommended to use
  an absolute path, out of the `.elastic-package` directory.
* `stack.kibana_http2_enabled` can be used to control if HTTP/2 should be used in versions of
  kibana that support it. Defaults to true.
* `stack.logsdb_enabled` can be set to true to activate the feature flag in Elasticsearch that
  enables logs index mode in all data streams that support it. Defaults to false.
* `stack.logstash_enabled` can be set to true to start Logstash and configure it as the
  default output for tests using elastic-package. Supported only by the compose provider.
  Defaults to false.
* `stack.self_monitor_enabled` enables monitoring and the system package for the default
  policy assigned to the managed Elastic Agent. Defaults to false.
* `stack.serverless.type` selects the type of serverless project to start when using
  the serverless stack provider.
* `stack.serverless.region` can be used to select the region to use when starting
  serverless projects.
* `stack.elastic_subscription` allows to select the Elastic subscription type to be used in the stack.
  Currently, it is supported "basic" and "[trial](https://www.elastic.co/guide/en/elasticsearch/reference/current/start-trial.html)",
  which enables all subscription features for 30 days.  Defaults to "trial".
* `stack.fleet_auto_install_content_packages_enabled` can be set to true to enable auto-install of content
  packages in Fleet. Supported in Kibana 9.2 and later. Defaults to false.
* `stack.fleet_auto_install_task_interval` sets the interval for the Fleet auto-install content packages task.
  Supported in Kibana 9.2 and later. Defaults to "10m".
* `stack.fleet_workflow_assets_enabled` can be set to true to enable the Fleet `fleet.enableWorkflowAssets`
  feature flag, so Fleet installs workflow assets from packages. Supported in Kibana 9.7 and later. Defaults to false.
  The Kibana Workflows plugins are enabled by default and require an enterprise license, which the default
  "trial" subscription includes. Note: Fleet support is pending [elastic/kibana#299129](https://github.com/elastic/kibana/pull/299129);
  until it is merged and available in a 9.7.0-SNAPSHOT build, this setting has no effect.

### AI-powered Documentation Configuration

The `elastic-package update documentation` command can generate or update package documentation using an LLM. It supports full rewrites, targeted modifications, and quality evaluation.

For full details on configuration, LLM provider setup, and the optional service knowledge base, see [docs/howto/ai_documentation.md](docs/howto/ai_documentation.md).

## Useful environment variables

There are available some environment variables that could be used to change some of the
`elastic-package` settings:

- Related to `docker-compose` / `docker compose` commands:
    - `ELASTIC_PACKAGE_COMPOSE_DISABLE_VERBOSE_OUTPUT`: If set to `true`, it disables the progress output from `docker compose`/`docker-compose` commands.
        - For versions v2 `< 2.19.0`, it sets `--ansi never` flag.
        - For versions v2 `>= 2.19.0`, it sets `--progress plain` flag and `--quiet-pull` for `up` sub-command`.


- Related to global `elastic-package` settings:
    - `ELASTIC_PACKAGE_CHECK_UPDATE_DISABLED`: if set to `true`, `elastic-package` is not going to check
      for newer versions.
    - `ELASTIC_PACKAGE_PROFILE`: Name of the profile to be using.
    - `ELASTIC_PACKAGE_DATA_HOME`: Custom path to be used for `elastic-package` data directory. By default this is `~/.elastic-package`.

- Related to the build process:
    - `ELASTIC_PACKAGE_REPOSITORY_LICENSE`: Path to the default repository license. This path should be relative to the repository root.
    - `ELASTIC_PACKAGE_LINKS_FILE_PATH`: Path to the links table file (e.g. `links_table.yml`) with the link definitions to be used in the build process of a package.

- Related to signing packages:
    - `ELASTIC_PACKAGE_SIGNER_PRIVATE_KEYFILE`: Path to the private key file to sign packages.
    - `ELASTIC_PACKAGE_SIGNER_PASSPHRASE`: Passphrase to use the private key file.

- Related to verifying packages downloaded from the Elastic Package Registry (EPR):
    - `ELASTIC_PACKAGE_VERIFIER_DISABLE`: Set to `true` to skip signature verification. Default: `false`.
    - `ELASTIC_PACKAGE_VERIFIER_GPG_KEYRING`: Path to an armored OpenPGP keyring file used to verify signatures. When set, it replaces the embedded Elastic key.

- Related to tests:
    - `ELASTIC_PACKAGE_SERVERLESS_PIPELINE_TEST_DISABLE_COMPARE_RESULTS`: If set to `true`, the results from pipeline tests are not compared to avoid errors from GeoIP.
    - `ELASTIC_PACKAGE_SERVERLESS_KIBANA_SKIP_UPLOAD_PACKAGE_VALIDATION`: If set to `true`, the Kibana config `xpack.fleet.internal.skipUploadPackageValidation` is included
      when creating a Serverless project. This allows installing packages via API even if they are already present in EPR. Only available in QA environments.
    - `ELASTIC_PACKAGE_DISABLE_ELASTIC_AGENT_WOLFI`: If set to `true`, the Elastic Agent image used for running agents will be using the Ubuntu docker images
      (e.g. `docker.elastic.co/elastic-agent/elastic-agent-complete`). If set to `false`, the Elastic Agent image used for the running agents will be based on the wolfi
      images (e.g. `docker.elastic.co/elastic-agent/elastic-agent-wolfi`). Default: `false`.
    - `ELASTIC_PACKAGE_TEST_DUMP_SCENARIO_DOCS`. If the variable is set, elastic-package will dump to a file the documents generated
      by system tests before they are verified. This is useful to know exactly what fields are being verified when investigating
      issues on this step. Documents are dumped to a file in the system temporary directory. It is disabled by default.
    - `ELASTIC_PACKAGE_TEST_ENABLE_INDEPENDENT_AGENT`. If the variable is set to false, all system tests defined in the package will use
      the Elastic Agent started along with the stack. If set to true, a new Elastic Agent will be started and enrolled for each test defined in the
      package (and unenrolled at the end of each test). Default: `true`.
    - `ELASTIC_PACKAGE_FIELD_VALIDATION_TEST_METHOD`. This variable can take one of these values: `mappings` or `fields`. If this
      variable is set to `fields`, then validation of fields will be based on the contents of the documents ingested into Elasticsearch. If this is set to
      `mappings`, then validation of fields will be based on their mappings generated when the documents are ingested into Elasticsearch as well as
      the contents of the documents ingested into Elasticsearch.
      Default option: `mappings`.

- To configure the Elastic stack to be used by `elastic-package`:
    - `ELASTIC_PACKAGE_ELASTICSEARCH_HOST`: Host of the elasticsearch (e.g. https://127.0.0.1:9200)
    - `ELASTIC_PACKAGE_ELASTICSEARCH_API_KEY`: API key to connect to elasticsearch and kibana. When set it takes precedence over username and password.
    - `ELASTIC_PACKAGE_ELASTICSEARCH_USERNAME`: User name to connect to elasticsearch and kibana (e.g. elastic)
    - `ELASTIC_PACKAGE_ELASTICSEARCH_PASSWORD`: Password of that user.
    - `ELASTIC_PACKAGE_KIBANA_HOST`: Kibana URL (e.g. https://127.0.0.1:5601)
    - `ELASTIC_PACKAGE_ELASTICSEARCH_CA_CERT`: Path to the CA certificate to connect to the Elastic stack services.

- To configure an external metricstore while running benchmarks (more info at [system benchmarking docs](https://github.com/elastic/elastic-package/blob/main/docs/howto/system_benchmarking.md#setting-up-an-external-metricstore) or [rally benchmarking docs](https://github.com/elastic/elastic-package/blob/main/docs/howto/rally_benchmarking.md#setting-up-an-external-metricstore)):
    - `ELASTIC_PACKAGE_ESMETRICSTORE_HOST`: Host of the elasticsearch (e.g. https://127.0.0.1:9200)
    - `ELASTIC_PACKAGE_ESMETRICSTORE_API_KEY`: API key to connect to elasticsearch and kibana. When set it takes precedence over username and password.
    - `ELASTIC_PACKAGE_ESMETRICSTORE_USERNAME`: Username to connect to elasticsearch (e.g. elastic)
    - `ELASTIC_PACKAGE_ESMETRICSTORE_PASSWORD`: Password for the user.
    - `ELASTIC_PACKAGE_ESMETRICSTORE_CA_CERT`: Path to the CA certificate to connect to the Elastic stack services.

- To configure LLM providers for AI-powered documentation generation (`elastic-package update documentation`):
    - `ELASTIC_PACKAGE_LLM_PROVIDER` / **llm.provider**: Provider name. Gemini is the default provider.
    - Gemini: `GOOGLE_API_KEY` / **llm.gemini.api_key**, `GEMINI_MODEL` / **llm.gemini.model**, `GEMINI_THINKING_BUDGET` / **llm.gemini.thinking_budget**.
    - LLM tracing is configured via profile config only: **llm.tracing.enabled**, **llm.tracing.endpoint**, **llm.tracing.api_key**, **llm.tracing.headers**, **llm.tracing.project_name** (see `config.yml.example`). It is disabled by default.


## Release process

This project uses [GoReleaser](https://goreleaser.com/) to release a new version of the application (semver). Release publishing
is automatically managed by the Buildkite CI ([Pipeline](https://github.com/elastic/elastic-package/blob/main/.buildkite/pipeline.yml))
and it's triggered by Git tags. Release artifacts are available in the [Releases](https://github.com/elastic/elastic-package/releases) section.

### Steps to create a new release

1. Fetch latest main from upstream (remember to rebase the branch):

```bash
git fetch upstream
git rebase upstream/main
```

2. Create Git tag with release candidate:

```bash
git tag v0.15.0 # let's release v0.15.0!
```

3. Push new tag to the upstream.

```bash
git push upstream v0.15.0
```

The CI will run a new job for the just pushed tag and publish released artifacts. Please expect an automated follow-up PR
in the [Integrations](https://github.com/elastic/integrations) repository to bump up the version ([sample PR](https://github.com/elastic/integrations/pull/1516)).
