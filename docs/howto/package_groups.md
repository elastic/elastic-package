# HOWTO: Work with package groups

## Introduction

A package group puts related packages in a single directory, with a `group.yml` file that
describes them all, for example the integration and the OpenTelemetry input package for the
same service. The packages of a group are its members. They are still independent packages:
each one is built, tested, versioned and published on its own.

## Layout

A group is a directory that contains a `group.yml` file and no `manifest.yml` file. Its members
are the package directories right below it:

```
packages/
└── nginx_grouped/              <- group directory
    ├── group.yml
    ├── img/
    │   └── group_nginx_grouped.svg
    ├── nginx_grouped/          <- member package
    │   └── manifest.yml
    └── nginx_grouped_otel/     <- member package
        └── manifest.yml
```

The name of the group directory is the group identifier. It must match `^[a-z0-9_]+$`.

`group.yml` holds the title, the description and the icons of the group:

```yaml
title: Nginx
description: Collect logs and metrics from Nginx servers.
icons:
  - src: /img/group_nginx_grouped.svg
    title: Nginx group logo
    size: 32x32
    type: image/svg+xml
```

Icon paths are relative to the group directory.

See [test/packages/groups/nginx_grouped](../../test/packages/groups/nginx_grouped) for a complete
example.

## Building a member

Run `elastic-package build` from a member package, as for any other package. When the package
is in a group directory, the build:

- sets `group: <group directory name>` in the built `manifest.yml`, right after `name`.
- copies `group.yml` and the icons it references into the built package.

The `group` field can be left out of the source `manifest.yml`. If it is set, it must be the name
of the group directory, otherwise the build fails:

```
Error: building package failed: including group (path: <group directory>) failed: package manifest sets group "other", but the package is in the group directory "nginx_grouped"
```

Group files never overwrite package files. If a file with the same path already exists in the
member, the build fails:

```
Error: building package failed: including group (path: <group directory>) failed: copying group icon "/img/group_nginx_grouped.svg" failed: file "img/group_nginx_grouped.svg" already exists in the package, group files must not overwrite package files (rename the group file)
```

To avoid this, give the group icons names that the members don't use, such as
`img/group_<group>.svg`.

Each icon `src` can be listed only once in `group.yml`, even for entries that differ in other
fields such as `dark_mode`. Otherwise the build fails:

```
Error: building package failed: including group (path: <group directory>) failed: group icon "/img/group_nginx_grouped.svg" is listed more than once in "group.yml"
```

## Linting and checking

`elastic-package lint` and `elastic-package check` run from a member package also validate its
group, so a member can't pass while its group is invalid:

```
Lint the package group (path: <group directory>)
Error: linting package group failed: package group (path: <group directory>) is not valid: found 1 validation error:
   1. file "<group directory>/group.yml" is invalid: field icons.0.src: relative path is invalid, target doesn't exist or it exceeds the file size limit
```

Run from the group directory, both commands validate only the group. `check` doesn't build
anything there, because a group directory is not a package.

Errors in the group are not filtered by the `validation.yml` file of the member.

## Other commands

The other package commands, such as `build`, `format`, `test`, `install`, `benchmark` or
`clean`, work on a single package. Run them from a member package, or with
`-C <path to the member>`. In the group directory they fail:

```
Error: locating package root failed: group directory is not a package (path: <group directory>), run the command from one of its member packages
```

`format` formats the member package only, never `group.yml`.

## Finding group members

`elastic-package find` looks for packages up to a depth of 3, which covers
`packages/<group>/<package>` from the root of a repository. With groups, the directory name of a
package doesn't say where it is, so:

- use `--output-info absolute_path` (the default) or `--output-info package_name` to tell the
  packages apart. `--output-info dir_name` prints only the last directory of the path.
- `--package-dirs` matches the directory names of the members, not of the group.

## Moving a package into a group

A package moved into a group directory is one level deeper, so the relative paths in its
`.link` files need one more `../`. The checksum doesn't change. For example, in a
`data_stream/<name>/fields/` directory:

```
../../../../../shared/agent.yml d8fa2d1b28a9d9832ac2d4012c7154b484071c71ecc8c3225b7bbc5515fe286a
```

becomes:

```
../../../../../../shared/agent.yml d8fa2d1b28a9d9832ac2d4012c7154b484071c71ecc8c3225b7bbc5515fe286a
```

Run `elastic-package links check` to verify the links after moving the package. See
[links.md](./links.md) for more about links.
