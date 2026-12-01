# HOWTO: Writing script tests for a package

Script testing is an advanced topic that assumes knowledge of [pipeline](./pipeline_testing.md)
and [system](./system_testing.md) testing.

Testing packages with script testing is only intended for testing cases that
cannot be adequately covered by the pipeline and system testing tools such as
testing failure paths and package upgrades. It can also be used for debugging
integrations stack issues.

## Introduction

The script testing system is built on the Go testscript package with extensions
provided to allow scripting of stack and integration operations such as
bringing up a stack, installing packages and running agents. For example, using
these commands it is possible to express a system test as described in the
system testing [Conceptual Process](./system_testing.md#conceptual-process) section.


## Expressing tests

Tests are written as [txtar format](https://pkg.go.dev/golang.org/x/tools/txtar#hdr-Txtar_format)
files in a data stream's \_dev/test/scripts directory. The logic for the test is
written in the txtar file's initial comment section and any additional resource
files are included in the txtar file's files sections.

The standard commands and behaviors for testscript scripts are documented in
the [testscript package documentation](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript).


## Extension commands

The test script command provides additional commands to aid in interacting with
a stack, starting agents and services and validating results.

- `sleep <duration>`: sleep for a duration (Go `time.Duration` parse syntax)
- `date [<ENV_VAR_NAME>]`: print the current time in RFC3339, optionally setting a variable with the value
- `GET [-json] <url>`: perform an HTTP GET request, emitting the response body to stdout and optionally formatting indented JSON
- `POST [-json] [-content <content-type>] <body-path> <url>`: perform an HTTP POST request, emitting the response body to stdout and optionally formatting indented JSON
- `match_file <pattern_file_path> <data_path>`: perform a grep pattern match between a pattern file and a data file

- stack commands:
  - `stack_up [-profile <profile>] [-provider <provider>] [-timeout <duration>] <stack-version>`: bring up a version of the Elastic stack
  - `use_stack [-profile <profile>] [-timeout <duration>]`: use a running Elastic stack
  - `stack_down [-profile <profile>] [-provider <provider>] [-timeout <duration>]`: take down a started Elastic stack
  - `dump_logs [-profile <profile>] [-provider <provider>] [-timeout <duration>] [-since <RFC3339 time>] [<dirpath>]`: dump the logs from the stack into a directory, collecting internal logs into an ordered complete set with the base name elastic-agent-all.ndjson
  - `get_policy [-profile <profile>] [-timeout <duration>] <policy_name>`: print the details for a policy

- agent commands:
  - `install_agent [-profile <profile>] [-timeout <duration>] [-container_name <container_name_label>] [-network_name <network_name_label>]`: install an Elastic Agent policy, setting the environment variables named in the container_name and network_name arguments
  - `uninstall_agent [-profile <profile>] [-timeout <duration>]`: remove an installed Elastic Agent policy
  - `compile_registry_state [-start <first_id_to_use>] [-pretty] <path_to_registry_log>`: compile a Filebeat registry log.json file into a registry state and print it to stdout with optional pretty printing

- package commands:
  - `add_package [-profile <profile>] [-timeout <duration>]`: add the current package's assets
  - `remove_package [-profile <profile>] [-timeout <duration>]`: remove assets for the current package
  - `install_package_from_registry [-profile <profile>] [-timeout <duration>] <name> <version>`: install a published package version from the EPR via Fleet, download and extract its zip so manifests are available locally; registers the package for cleanup
  - `add_package_zip [-profile <profile>] [-timeout <duration>] <path_to_zip>`: add assets from a Zip-packaged integration package
  - `remove_package_zip [-profile <profile>] [-timeout <duration>] <path_to_zip>`: remove assets for Zip-packaged integration package
  - `upgrade_package_latest [-profile <profile>] [-timeout <duration>] [-acknowledge_breaking_changes] [<package_name>]`: upgrade the current package or another named package to the latest version; since Kibana 9.5.7, Fleet rejects upgrades whose version range includes a `breaking-change` changelog entry unless `-acknowledge_breaking_changes` is set (the flag has no effect on older Kibana versions, which don't check breaking changes)
  - `add_package_policy [-profile <profile>] [-timeout <duration>] [-policy <policy_name>] [-version <version>] <config.yaml> <name_var_label>`: add a package policy, setting the environment variable named in the positional argument; when `-version` is set, reads manifests from the EPR package extracted by a prior `install_package_from_registry` call for that version instead of from `PACKAGE_ROOT`
  - `remove_package_policy [-profile <profile>] [-timeout <duration>] <data_stream_name>`: remove a package policy
  - `get_docs [-profile <profile>] [-want <n>] [-size <n>] [-confirm <duration>] [-timeout <duration>] [<data_stream>]`: get documents from a data stream; `-want` sets expected count (-1 means any positive number), `-size` sets query size, `-confirm` sets a duration to hold steady at the expected count

- docker commands:
  - `docker_up [-profile <profile>] [-network <name>] [-timeout <duration>] <dir>`: start a docker service defined in the provided directory
  - `docker_down [-timeout <duration>] <name>`: stop a started docker service and print the docker logs to stdout
  - `docker_signal [-timeout <duration>] <name> <signal>`: send a signal to a running docker service
  - `docker_wait_exit [-timeout <duration>] <name>`: wait for a docker service to exit 

- pipeline commands:
  - `install_pipelines [-profile <profile>] [-timeout <duration>] <path_to_data_stream>`: install ingest pipelines from a path
  - `simulate [-profile <profile>] [-index <name>] [-timeout <duration>] <path_to_data_stream> <pipeline> <path_to_data>`: run a pipeline test, printing the result as pretty-printed JSON to standard output; `-index` sets the simulate index name (default `index-default`)
  - `uninstall_pipelines [-profile <profile>] [-timeout <duration>] <path_to_data_stream>`: remove installed ingest pipelines


## Environment variables

- `PROFILE`: the `elastic-package` profile being used
- `CONFIG_ROOT`: the `elastic-package` configuration root path
- `CONFIG_PROFILES`: the `elastic-package` profiles configuration root path
- `HOME`: the user's home directory path
- `PACKAGE_NAME`: the name of the running package
- `PACKAGE_BASE`: the basename of the path to the root of the running package
- `PACKAGE_ROOT`: the path to the root of the running package
- `LATEST_EPR_VERSION`: the version of the latest EPR-available version
- `CURRENT_VERSION`: the current version of the package
- `PREVIOUS_VERSION`: the previous version of the package
- `STACK_VERSION`: the version of the running stack (e.g. `9.5.0-SNAPSHOT`), set when `--external-stack` is used
- `DATA_STREAM`: the name of the data stream
- `DATA_STREAM_ROOT`: the path to the root of the data stream
- `ECS_BASE_SCHEMA_URL`: the ECS base schema URL
- `PACKAGE_REGISTRY_BASE_URL`: the base URL for the Elastic Package Registry
- `WORK`: the path to the directory that the script is run in
- `DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG`, `DOCKER_TLS_VERIFY` and `DOCKER_CERT_PATH`: the Docker client settings, when they are set in the environment of `elastic-package`, so that `exec docker` in a script uses the same daemon as `elastic-package`


## Conditions

The testscript package allows conditions to be set that allow conditional
execution of commands. The test script command adds a condition that reflects
the state of the `--external-stack` flag, `external_stack`. This allows tests to
be written that conditionally use either an externally managed stack, or a stack
that has been started by the test script.

The breaking-change status of the most recent version of the package is available
as the `breaking_change` condition. If a test is not expected to pass due to a
breaking change, this condition can be used to skip it.

Whether the current version is greater than the latest EPR-available version is
made available via the `is_latest_version` condition. This can be use to skip
test for changes that are back-ports.

The `has_previous_release` condition indicates whether there is a previous version
in the changelog file.

The `stack_constraint:<constraint>` condition checks whether the running stack
version satisfies a [semver constraint](https://github.com/Masterminds/semver#checking-version-constraints).
Pre-release suffixes (e.g. `-SNAPSHOT`) are stripped before checking, so a
`9.5.0-SNAPSHOT` stack satisfies `>=9.5.0`. When no stack version is available
(e.g. the stack has not been started), the condition evaluates to false. This is
useful for skipping tests that depend on features introduced in a specific stack
version.

The `env:<VAR>` condition is true when the named environment variable is set and
non-empty. For example, `[!env:LATEST_EPR_VERSION] skip` skips when there is no
EPR release for the package.


## Example

As an example, a basic system test could be expressed as follows.
```
# Only run the test if --external-stack=true.
[!external_stack] skip 'Skipping external stack test.'
# Only run the test if the stack is >= 9.5.0.
[!stack_constraint:>=9.5.0] skip 'requires stack >= 9.5.0'
# Only run the test if the jq executable is in $PATH. This is needed for a test below.
[!exec:jq] skip 'Skipping test requiring absent jq command'

# Register running stack.
use_stack -profile ${CONFIG_PROFILES}/${PROFILE}

# Install an agent.
install_agent -profile ${CONFIG_PROFILES}/${PROFILE} -network_name NETWORK_NAME

# Bring up a docker container.
#
# The service is described in the test-hits/docker-compose.yml below with
# its logs in test-hits/logs/generated.log.
docker_up -profile ${CONFIG_PROFILES}/${PROFILE} -network ${NETWORK_NAME} test-hits

# Add the package resources.
add_package -profile ${CONFIG_PROFILES}/${PROFILE}

# Add the data stream.
#
# The configuration for the test is described in test_config.yaml below.
add_package_policy -profile ${CONFIG_PROFILES}/${PROFILE} test_config.yaml DATA_STREAM_NAME

# Start the service.
docker_signal test-hits SIGHUP

# Wait for the service to exit.
docker_wait_exit -timeout 5m test-hits

# Check that we can see our policy.
get_policy -profile ${CONFIG_PROFILES}/${PROFILE} -timeout 1m ${DATA_STREAM_NAME}
cp stdout got_policy.json
exec jq '.name=="'${DATA_STREAM_NAME}'"' got_policy.json
stdout true

# Take down the service and check logs for our message.
docker_down test-hits
! stderr .
stdout '"total_lines":10'

# Get documents from the data stream.
get_docs -profile ${CONFIG_PROFILES}/${PROFILE} -want 10 -timeout 5m ${DATA_STREAM_NAME}
cp stdout got_docs.json

# Remove the data stream.
remove_package_policy -profile ${CONFIG_PROFILES}/${PROFILE} ${DATA_STREAM_NAME}

# Uninstall the agent.
uninstall_agent -profile ${CONFIG_PROFILES}/${PROFILE} -timeout 1m 

# Remove the package resources.
remove_package -profile ${CONFIG_PROFILES}/${PROFILE}

-- test-hits/docker-compose.yml --
version: '2.3'
services:
  test-hits:
    image: docker.elastic.co/observability/stream:v0.20.0
    volumes:
      - ./logs:/logs:ro
    command: log --start-signal=SIGHUP --delay=5s --addr elastic-agent:9999 -p=tcp /logs/generated.log
-- test-hits/logs/generated.log --
ntpd[1001]: kernel time sync enabled utl
restorecond: : Reset file context quasiarc: liqua
auditd[5699]: Audit daemon rotating log files
anacron[5066]: Normal exit ehend
restorecond: : Reset file context vol: luptat
heartbeat: : <<eumiu.medium> Processing command: accept
restorecond: : Reset file context nci: ofdeFin
auditd[6668]: Audit daemon rotating log files
anacron[1613]: Normal exit mvolu
ntpd[2959]: ntpd gelit-r tatno
-- test_config.yaml --
input: tcp
vars: ~
data_stream:
  vars:
    tcp_host: 0.0.0.0
    tcp_port: 9999
```

Other complete examples can be found in the [with_script test package](https://github.com/elastic/elastic-package/blob/main/test/packages/other/with_script/data_stream/first/_dev/test/scripts).


## Running script tests

The `elastic-package test script` command has the following sub-command-specific
flags:

- `--continue`: continue running the script if an error occurs
- `--data-streams`: comma-separated data streams to test
- `--external-stack`: use external stack for script tests (default true)
- `--run`: run only tests matching the regular expression
- `--scripts`: path to directory containing test scripts (advanced use only)
- `--update`: update archive file if a cmp fails
- `--verbose-scripts`: verbose script test output (show all script logging)
- `--work`: print temporary work directory and do not remove when done


## Limitations

While the testscript package allows reference to paths outside the configuration
root and the package's root, the backing `elastic-package` infrastructure does
not, so it is advised that tests only refer to paths within the `$WORK` and
`$PACKAGE_ROOT` directories.