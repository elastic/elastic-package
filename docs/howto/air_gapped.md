# HOWTO: Use elastic-package in air-gapped environments

By default, `elastic-package` needs access to:

- `docker.elastic.co` and Docker Hub, to pull the images of the stack.
- `https://epr.elastic.co`, the production Package Registry. It is used by the build, install, test
  and status commands, and as proxy target by the Package Registry of the stack.
- `https://raw.githubusercontent.com`, to download the ECS schemas and files of the Kibana repository.

This page lists the settings to use the stack managed by `elastic-package` (compose provider)
without access to these services.

## Stack images

Mirror the images of the stack, and override them in `~/.elastic-package/config.yml` for the
version given to `--version` (see [Use your own custom images](./custom_images.md)):

```yaml
stack:
  image_ref_overrides:
    9.5.6:
      elasticsearch: mirror.example.com/elasticsearch/elasticsearch:9.5.6
      kibana: mirror.example.com/kibana/kibana:9.5.6
      elastic-agent: mirror.example.com/elastic-agent/elastic-agent-wolfi:9.5.6
      is_ready: mirror.example.com/tianon/true:multiarch
      package-registry: mirror.example.com/package-registry/package-registry:v1.41.2
```

`package-registry` is the base image of the Package Registry of the stack. Use the tag of
`PackageRegistryBaseImage` in [`internal/stack/versions.go`](../../internal/stack/versions.go).

The Elastic Agents started by system tests don't read the `elastic-agent` entry above. Set
`ELASTIC_AGENT_IMAGE_REF_OVERRIDE` when running system tests. The images of the services used by
system tests (`_dev/deploy`) also have to be in the mirror.

## Package Registry of the stack

The Package Registry of the stack serves the packages from `build/packages/` and proxies the other
requests to `https://epr.elastic.co`, or to `stack.epr.proxy_to`. If the proxy target can't be
reached, all searches fail, Kibana can't install `fleet_server` and `elastic_agent`, and
`elastic-package stack up` fails.

To serve only the local packages, disable the proxy mode in the profile `config.yml` (for example
`~/.elastic-package/profiles/default/config.yml`):

```yaml
stack.epr.proxy_mode: false
```

Kibana installs `fleet_server` and `elastic_agent` from the packages it bundles.

Without proxy mode, the Package Registry doesn't start if there are no local packages
(`No local packages found.`). Run `elastic-package build` first, and start the stack from the
repository.

If an internal Package Registry can be reached from the containers, you can keep the proxy mode and
set `stack.epr.proxy_to` instead (see [Use a local or custom package registry](./local_package_registry.md)).

## Other URLs

In `~/.elastic-package/config.yml`:

```yaml
package_registry:
  base_url: https://epr.mirror.example.com
schema_urls:
  ecs_base: https://ecs.mirror.example.com
status:
  kibana_repository:
    base_url: https://kibana.mirror.example.com
```

In the profile `config.yml`:

```yaml
stack.epr.base_url: https://epr.mirror.example.com
```

See the [README](../../README.md#elastic-package-configuration) for details. Required input
packages (`requires.input`) have to be available from one of these registries at build time.

## Example

```shell
cd /path/to/package
elastic-package build
elastic-package stack up -d --version 9.5.6
ELASTIC_AGENT_IMAGE_REF_OVERRIDE=mirror.example.com/elastic-agent/elastic-agent-wolfi:9.5.6 \
  elastic-package test
```

You can also use an Elasticsearch and Kibana deployed in the restricted network, see
[Use an existing stack](./use_existing_stack.md).
