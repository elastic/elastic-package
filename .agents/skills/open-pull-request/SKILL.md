---
name: open-pull-request
description: Draft an elastic-package pull request title and body that follow .github/PULL_REQUEST_TEMPLATE.md, with a concise What/Why, a verified checklist, related issue links, downstream impact, test steps and a proposed squash commit message. Use when the user asks to open a PR, create a pull request, or write a PR description.
---

# Open pull request

1. **Read the template** at `.github/PULL_REQUEST_TEMPLATE.md`. The body **must** use the same
   section headings and checklist structure (do not rename sections or drop checklist items).

2. **Gather facts (short):**
   - Diff the branch against `main` (`git diff main...HEAD --stat`, then the diff itself).
   - Summarise **what** changed in a few tight bullets, pointing at commands, flags or paths
     rather than narrating.
   - Summarise **why** in 1–3 sentences (motivation, risk or user impact).

3. **Title:** the squash commit title becomes the release note
   ([Release Notes](../../../AGENTS.md#release-notes)). Write one line that says what changed
   for the user, e.g. `feat(export): add export workflows command`.

4. **Related issues / PRs / other repos:**
   - Parse the user's request and recent commits (`git log --oneline main..HEAD`, plus
     `git log --format=%B main..HEAD` if needed) for URLs, `#123`, `owner/repo#123`, or
     `Closes` / `Fixes` / `Relates`.
   - If the author is outside Elastic, apply the agreed-proposal rule in
     [Contribution Process](../../../AGENTS.md#contribution-process).
   - If nothing is found, **ask once** whether to link related issues, PRs or repositories, and
     merge the answer into **Related issues** using the template's bullet style
     (`Closes #…`, `Relates #…`).

5. **Checklist:** copy the template's checklist verbatim. Mark `[x]` only when verified from the
   diff, the file tree or a command you ran (for example, a new directory under
   `test/packages/`, a `tools/readme/readme.md.tmpl` hunk with the regenerated `README.md`, a
   passing `make check-static`). Leave unverified items `[ ]`. Strike through items that do not
   apply with `~~...~~`; do not delete them.

6. **Downstream impact:** when the change triggers the rule in
   [Downstream Compatibility](../../../AGENTS.md#downstream-compatibility), add one line under
   **Why is it important?** on the impact for the integrations repository and package
   developers, and suggest that the user comments `test integrations` on the PR. Say "none"
   explicitly when the change is internal.

7. **How to test this PR locally:** list the commands a reviewer can run, using the test packages
   the PR adds or changes.

8. **Proposed commit message:** fill the template's section with a fenced block the maintainer can
   paste when squash-merging. Use the PR title as its first line, wrap the body at ~72
   characters, and describe the change as a whole, not the list of branch commits.

9. **Generative AI disclosure** ([Pull Requests](../../../AGENTS.md#pull-requests),
   [AI.md](../../../AI.md#disclose-your-use-of-ai)): tick one of the template's two items. If the
   PR was drafted or generated with AI assistance, tick the second and complete it with the
   assistant (and model, if known) and how it was used. Do not invent a tool or model name.

10. **Output:** a single Markdown body (no title line) usable with `gh pr create --body-file`,
    plus the suggested PR title. Open the PR with `gh` only if the user asks; otherwise hand over
    the Markdown.

## Example

````markdown
## What does this PR do?

- Adds `elastic-package export workflows`, which stores Kibana workflows as assets of the
  current package in `kibana/workflow/`.
- Adds unit tests with recorded Kibana responses and `docs/howto/export_workflows.md`.

## Why is it important?

Package developers can now keep workflows in the package instead of exporting them by hand.

Downstream impact: none; the command is new and no existing validation changes.

## Checklist

- [x] I have added unit tests and a test package under [`test/packages`](https://github.com/elastic/elastic-package/tree/main/test/packages) where needed.
- [x] I have updated the docs (`docs/howto/`, `tools/readme/readme.md.tmpl` or command descriptions, then `make update`).
- [x] I have run `make check-static`.
- [ ] ~~I have considered the impact on the integrations repository and on supported stack versions, and run `test integrations` (or asked a maintainer to) where the change affects how packages are built, checked or tested.~~
- [x] The PR title describes the change for the release notes.

## Generative AI disclosure

- [ ] No generative AI tool was used to create this contribution.
- [x] A generative AI tool was used. Tool(s), model(s), and how they were used: Claude Code (Claude Opus 5.5) drafted the command and the tests, which I reviewed and ran locally.

## Related issues

- Closes #1234

## How to test this PR locally

```bash
go test ./cmd/... ./internal/export/... ./internal/kibana/...
go run . stack up -v -d
cd /path/to/package && elastic-package export workflows
```

## Proposed commit message

```
feat(export): add export workflows command

Add elastic-package export workflows, which downloads workflows from
Kibana and stores them as workflow assets of the current package, in
kibana/workflow/.
```
````
