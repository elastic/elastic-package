---
name: review-pr
description: Review an elastic-package pull request or branch for completeness and correctness, the way an @elastic/ecosystem reviewer would. Use when the user asks to review a PR, check their branch is ready to merge, verify they have not missed required changes (tests, test packages, docs, generated README, downstream impact), or wants a pre-submission checklist. Accepts a PR number, a branch name, or no argument (current branch vs main).
---

# elastic-package PR review

**Read-only.** No edits, no state-changing git commands (commit, push, checkout, reset, stash,
merge, rebase), no posting. Describe issues; do not fix them. The only file it writes is the
report (Step 5); files regenerated in Step 4 are restored before finishing.

Input: a PR number, a branch name, or nothing (current branch vs `main`). PR numbers need an
authenticated `gh` CLI.

## Step 1 — Resolve the target

**If a PR number was given** (e.g., `4186`):

```bash
gh pr view 4186 --repo elastic/elastic-package --json headRefName,baseRefName,title,url,body
gh pr diff 4186 --repo elastic/elastic-package --name-only
gh pr diff 4186 --repo elastic/elastic-package
```

`gh pr diff` reads the PR from `elastic/elastic-package` whatever `origin` points to (a fork, for
most contributors), and needs no fetch. Keep the PR title and body: the
checklist asks whether the title works as a release note, whether the body states downstream
impact, references an agreed issue or proposal document and fills in the Generative AI
disclosure.

**If a branch name was given** (e.g., `my-feature`):

```bash
git diff main...<branch> --stat
git diff main...<branch>
```

**If no argument was given** (review the current branch):

```bash
git branch --show-current          # confirm we are not on main
git diff main...HEAD --stat
git diff main...HEAD
git status --short                 # uncommitted changes are part of the review
```

If the current branch is `main` and no argument was given, review the uncommitted changes
(`git diff HEAD` plus untracked files from `git status --short`); report that there is nothing to
review only when `git status --short` is empty.

## Step 2 — Categorise changed files

Bucket each changed file into one or more categories:

| Category | File pattern |
| --- | --- |
| **CLI** | `cmd/**`, `internal/cobraext/**` |
| **Go** | `internal/**`, `main.go` (Go files) |
| **Package validation** | `internal/packages/**`, `internal/builder/**`, `internal/validation/**`, `internal/fields/**` |
| **Stack and APIs** | `internal/stack/**`, `internal/install/**`, `internal/kibana/**`, `internal/elasticsearch/**`, `internal/fleetserver/**`, `internal/profile/**` |
| **Test packages** | `test/packages/**`, `**/testdata/**` |
| **CI** | `.buildkite/**`, `scripts/**`, `Makefile` |
| **Docs** | `docs/**`, `tools/readme/**`, `README.md` |
| **Dependencies** | `go.mod`, `go.sum`, `.go-version` |

Use the categories internally to pick checklist sections; do not paste the categorised file list
into the report unless it clarifies an extra-review item.

## Step 3 — Run the checklist

For each category found, work through the matching section of
[references/checklist.md](references/checklist.md). Each section links to the rules in
[AGENTS.md](../../../AGENTS.md), the single source of truth; read the linked section when an
item needs detail.

## Step 4 — Run local validation, scoped by change

Run what applies; note `skipped` for anything that cannot run (no toolchain, no Docker, no
network). Run commands against the code under review: for a PR or another branch that is not
checked out, validation can only cover the diff by reading it — say `skipped (not checked out)`
rather than checking it out.

- **Always**:
  ```bash
  go build ./...
  go test ./...
  make lint
  ```
- **`cmd/`, `tools/readme/` or `README.md` changed**: check the generated README is up to date.
  ```bash
  make update
  git diff --exit-code README.md
  ```
  A non-empty diff means `README.md` is stale. Then run `git restore README.md`. Skip this check
  (and say so) if `README.md` already had uncommitted changes before you ran it.
- **`go.mod` changed**: `go mod tidy` followed by `git diff --exit-code go.mod go.sum`, then
  `git restore go.mod go.sum`. Skip this check (and say so) if either file already had
  uncommitted changes before you ran it.
- **Test packages changed**: do not start a stack. Tell the user which packages to run with
  `elastic-package test`, and whether to comment `test integrations` on the PR.
- **Never run `make check-static`**: its prerequisites (`format`, `licenser`, `gomod`, `update`)
  rewrite files even on a clean tree. Tell the user to run it themselves after committing.

## Step 5 — Write the report

Write a **short** report to `.agents/review-pr-output-<target>.md`, where `<target>` is the PR
number (e.g. `.agents/review-pr-output-4186.md`) or, for a branch, the branch name with `/`
replaced by `-`. The file is gitignored. A new run for the same target overwrites the previous
one. Plain text only (no emoji). Aim for one screen.

Include **only** what follows. Omit empty sections entirely.

```markdown
# PR review: <branch or PR title>
<!-- reviewed: <ISO date> -->

## Scope

At most 2–4 bullets on what the diff changes, only if that context helps a reviewer.

## Extra review

Bullets only for items that need human attention: checklist gaps, blockers, open questions, or
parts of the change that are easy to get wrong. Each bullet: `blocker`, `suggestion` or
`question`, then `path:approximate-line`, then one sentence.

If there is nothing to flag and validation passed, a single line instead:

No items flagged for extra review.

## Validation

One line per command, e.g. `go test ./...: pass`. Use `fail` or `skipped` as appropriate. On
failure add a short excerpt (failing test name or error lines), not the full log.
```

A removed or renamed command, flag or profile setting that the PR does not call out as
breaking, a hand-edited or stale `README.md`, and a failing test are `blocker`s.

Do not add per-topic sections when there is nothing to say, paste successful command output, or
list files that look fine. Do not post the report anywhere.

After writing the file, print:

```
Review written to .agents/review-pr-output-<target>.md
```
