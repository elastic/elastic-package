# Agent Instructions for elastic-package

Contribution rules for people and agents. Change rules here; other docs link to these sections.
Rules for AI-assisted contributions are in [AI.md](AI.md).

## Agent Skills

Skills live in `.agents/skills/`. `.claude/skills`, `.github/skills` and `.cursor/skills` are
symlinks to it.

- `review-pr`: read-only review of a PR number, a branch, or the current branch against `main`.
  Writes a gitignored report to `.agents/review-pr-output-<target>.md`.
- `open-pull-request`: drafts a PR body from `.github/PULL_REQUEST_TEMPLATE.md`.

## Build & Test

```bash
go build ./...
go test ./...
```

Run tests for specific packages:
```bash
go test ./internal/packages/... ./internal/kibana/... ./internal/resources/... ./internal/testrunner/...
```

Run integration tests with test packages:
```bash
go run . stack up -v -d
go run . test -C ./test/packages/parallel/apache
```

*Important*: Linting before giving the task for complete.
```bash
make build format lint licenser gomod update
```

`make check-static` runs the same targets and then fails if the tree is not clean, so run it
after committing.

## Contribution Rules

### Contribution Process

Contributors outside Elastic agree on the approach before writing code, on a proposal shared
with the Ecosystem team: an issue, or a document that describes the solution. Their pull requests
reference an issue labeled `help wanted` or `good first issue`, or the issue or document where a
maintainer has agreed to the approach. Other issues are usually already planned by the Elastic
team: a newly opened issue or document is not an invitation to submit a fix. Pull requests
without that agreement may be closed without review. Agents do not open such a pull request; if
no agreed proposal exists, stop and tell the user to propose the change on an issue first.

Packages follow the [package-spec](https://github.com/elastic/package-spec) specification.
Changes to the package format (manifest fields, file layout, spec validation) are proposed to
package-spec first; elastic-package follows.

### Downstream Compatibility

The [integrations](https://github.com/elastic/integrations) repository and package developers
run elastic-package in their CI. CI here runs `stack up` from 7.14.2 to the latest 9.x snapshot
(the `test-stack-command-*` targets in the `Makefile`).

- Removing or renaming a command, flag, environment variable or profile setting breaks the
  scripts and CI that use it: call it out as breaking in the PR description.
- Changes to what `check`, `build`, `lint` or `test` accept or reject can fail packages that
  passed before. Gate them on the package spec version (as in `internal/fields/exceptionfields.go`)
  or the stack version (as in `internal/packages/installer/factory.go`) where possible, or put the
  new behaviour behind an environment variable feature flag (as in
  `internal/testrunner/runners/system/tester.go`) until it becomes the default.
- State the downstream impact on integrations and package developers in the PR description
  whenever the CLI, the validation result (such as field validation, the system test process or
  policy test comparisons) or the stack setup changes. For those changes, run the
  integrations suite with a `test integrations` comment on the PR (see
  [Testing with integrations repository](README.md#testing-with-integrations-repository)). The
  comment needs write access to the repository; other contributors ask a maintainer to post it.

### Test Packages

Test packages live in `test/packages/`, grouped by how CI runs them:

- `parallel/`: each package runs in its own CI step.
- `other/`: the packages run one after another in a single CI step.
- `false_positives/`: packages whose tests must fail, with the expected failures in
  `<package>.expected_errors`.
- `groups/`: package group directories with their member packages. CI checks each group directory,
  and checks and tests each member.
- `benchmarks/`, `composable/`, `with-kind/`, `with-logstash/`, `with-custom-agent/`: the
  scenarios their names describe.

A change in how packages are built, checked or tested comes with a test package scenario: a new
package, or a change to an existing one when that is the smallest change that proves the
behaviour. Unit tests use these packages as fixtures (see [Tests](#tests)). These changes also
need a `test integrations` run on the PR (see [Downstream Compatibility](#downstream-compatibility)).

### Docs in Sync

Update the docs in the same PR when the change touches what they describe:

- `README.md` is generated: edit `tools/readme/readme.md.tmpl` or the command descriptions in
  `cmd/`, then run `make update`. Never edit `README.md` by hand.
- `docs/howto/*.md`: how-to guides for testing, benchmarks, stack setup and package authoring.
- `internal/profile/_static/config.yml.example`: profile settings and their defaults.

### Release Notes

There is no changelog file. Pull requests are squash-merged and GoReleaser lists the squash
commit titles as the release notes. GitHub uses the PR title as that commit title (the commit
title for single-commit PRs), so write it as one line that says what changed for the user, e.g.
`Add export workflows command`.

### Safety for Agents

- Never push tags, create GitHub releases or publish artifacts.
- Never run commands against real Elastic Cloud or serverless projects unless the user asks;
  use a local stack (`elastic-package stack up`).
- Never post PR comments, including the `test integrations` and `test serverless` triggers. Tell
  the user to post them.

### Pull Requests

- Fill in the [PR template](.github/PULL_REQUEST_TEMPLATE.md), including the **Generative AI
  disclosure** section ([AI.md](AI.md#disclose-your-use-of-ai)).

### Releases

Maintainers follow the README [Release process](README.md#release-process).

## Code Conventions

### Go Style
- Keep exported surface small — unexport functions that are only used within the same package.
- Do not leave trailing spaces on new lines.
- Do not leave trailing newlines at the end of files.
- Every `.go` file has the Elastic license header (`make licenser` adds it).

### Error Handling
- Wrap errors with context using `fmt.Errorf("...: %w", err)`.
- Return explicit errors rather than silently falling back to a default value.

### Function Placement
- Place functions in the package that owns the types they primarily operate on.
- Functions that produce `kibana.*` types and call `kibana.*` helpers belong in `internal/kibana`.
- Functions that navigate or filter `packages.*` types belong in `internal/packages`.
- Resource lifecycle logic (create/update/delete) belongs in `internal/resources`.
- Disk I/O should happen at the call site, not inside builder/helper functions that are meant to be pure transformations over already-loaded data.

## Internal Package Import Hierarchy

The import graph must be acyclic. The established layering is:

```
internal/packages
    ↑
internal/kibana       (imports packages)
    ↑
internal/resources    (imports kibana, packages)
    ↑
internal/testrunner   (imports resources, kibana, packages)
```

## Tests

- When possible use real package fixtures from `test/packages/` or `testdata` directories rather than inline YAML strings. Refer to them with relative paths like `../../test/packages/...`.

## Fleet Package Policy API

elastic-package uses the objects-based Fleet API (`PackagePolicy`) — not the deprecated arrays-based API (`PackageDataStream`).

### Key concepts
- **Input key**: `"{policyTemplate.Name}-{input.Type}"` (e.g. `"apache-logfile"`).
- **Stream key**: built by `datasetKey(pkgName, ds)` — uses `ds.Dataset` when set, otherwise `"{pkgName}.{ds.Name}"`.
- **Sibling stream disabling**: Fleet auto-enables all streams for an enabled input unless they are explicitly listed with `enabled: false`. Always send `{enabled: false}` for every sibling data stream sharing the same input type within the same policy template.
- **Policy template scoping**: When a policy template declares a `data_streams` list, only include data streams from that list as siblings. Use `packages.FilterDatastreamsForPolicyTemplate(datastreams, policyTemplate)` on the result of `packages.ReadAllDataStreamManifests(packageRoot)` to get the correct set.
- **Variable format**: the objects-based API expects raw values, not `{"type": ..., "value": ...}` wrappers. `Vars.ToMapStr()` extracts raw values via `val.Value.Value()`.
- **otelcol input packages**: `data_stream.dataset` is the **base** dataset name (without a `.otel` suffix). Elastic Agent appends `.otel` at ingest; Fleet does not add it in the policy payload. System tests in elastic-package mirror that append when resolving data stream names and expected document datasets—do not put `.otel` in the override unless you intentionally want a `*.otel.otel` dataset in Elasticsearch.
