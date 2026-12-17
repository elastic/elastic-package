# elastic-package PR Review Checklist

Review items grouped by changed-file category. The rules and rationale live in
[AGENTS.md](../../../../AGENTS.md); each section links to the one to apply. Do not restate rules
here — update AGENTS.md instead.

## Pull request (always)

Rules: [Contribution Process](../../../../AGENTS.md#contribution-process), [Pull Requests](../../../../AGENTS.md#pull-requests), [Release Notes](../../../../AGENTS.md#release-notes).

- [ ] A PR from outside Elastic references an agreed issue or proposal document.
- [ ] The title works as a release note: one line that says what changed for the user.
- [ ] The Generative AI disclosure section has one item ticked, and names the tool and model when AI was used.

## Docs in sync (always)

Rules: [Docs in Sync](../../../../AGENTS.md#docs-in-sync).

- [ ] Changed commands, flags, environment variables or profile settings are reflected in the docs listed there.
- [ ] `README.md` changes come from `tools/readme/readme.md.tmpl` or `cmd/` and `make update`, not hand edits.

## CLI (`cmd/**`, `internal/cobraext/**`)

Rules: [Downstream Compatibility](../../../../AGENTS.md#downstream-compatibility).

- [ ] A removed or renamed command, flag or environment variable is called out as breaking.
- [ ] New flags are declared in `internal/cobraext` like the existing ones.

## Package validation

Rules: [Downstream Compatibility](../../../../AGENTS.md#downstream-compatibility), [Contribution Process](../../../../AGENTS.md#contribution-process), [Test Packages](../../../../AGENTS.md#test-packages).

- [ ] New or stricter checks are gated on the spec or stack version, or the PR explains why packages that passed before should now fail.
- [ ] The PR states downstream impact and suggests a `test integrations` run when the CLI, validation (field validation, system test process, policy test comparisons), stack setup or test packages change.
- [ ] A test package or unit test proves the behaviour; test results that must fail go in `false_positives/` with their `.expected_errors`.

## Stack and APIs

Rules: [Downstream Compatibility](../../../../AGENTS.md#downstream-compatibility), [Fleet Package Policy API](../../../../AGENTS.md#fleet-package-policy-api), [Function Placement](../../../../AGENTS.md#function-placement).

- [ ] Kibana, Fleet and Elasticsearch calls branch on the stack version where the API differs between versions.
- [ ] Package policies use the objects-based API, disable sibling streams and scope them to the policy template.
- [ ] Profile settings keep their defaults; new ones are added to `config.yml.example`.

## Go

Rules: [Code Conventions](../../../../AGENTS.md#code-conventions), [Internal Package Import Hierarchy](../../../../AGENTS.md#internal-package-import-hierarchy), [Tests](../../../../AGENTS.md#tests).

- [ ] Errors are wrapped with context; no silent fallback to defaults.
- [ ] Functions live in the package that owns their types; the import graph keeps its layering.
- [ ] Exported surface is as small as possible.
- [ ] Tests use fixtures from `test/packages/` or `testdata/` rather than inline YAML.
- [ ] New files have the license header.

## Test packages (`test/packages/**`, `testdata/**`)

Rules: [Test Packages](../../../../AGENTS.md#test-packages).

- [ ] The package sits in the folder that matches how CI must run it.
- [ ] The change to an existing package is the smallest one that proves the behaviour.

## CI (`.buildkite/**`, `scripts/**`, `Makefile`)

Rules: [Safety for Agents](../../../../AGENTS.md#safety-for-agents).

- [ ] New test scripts are wired into the `Makefile` and the Buildkite pipeline.

## Dependencies (`go.mod`, `go.sum`, `.go-version`)

- [ ] `go.mod` is tidy.
