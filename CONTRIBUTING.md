# Contributing to elastic-package

This guide walks you through making a change and getting it reviewed. The rules a change must
follow are in [AGENTS.md](AGENTS.md); this guide links to them and does not repeat them.

To build or develop packages with elastic-package, see the
[integrations contributing guide](https://github.com/elastic/integrations/blob/main/CONTRIBUTING.md)
instead.

## Discuss before you code

Propose your idea on a GitHub issue, or in a document shared with the Ecosystem team, and wait
for a maintainer to agree on the approach before writing code. Issues where community
contributions are welcome are labeled `help wanted` or `good first issue`. Pull requests from
contributors outside Elastic need one of these
([Contribution Process](AGENTS.md#contribution-process)).

## Setup

Clone and build the repository as described in [Development](README.md#development). The Go
version is pinned in [`.go-version`](.go-version), and Docker is needed to run the Elastic stack.

## Making a change

1. Branch from `main`.
2. Make the change, following [Contribution Rules](AGENTS.md#contribution-rules) and
   [Code Conventions](AGENTS.md#code-conventions).
3. Run the tests and checks in [Build & Test](AGENTS.md#build--test).
4. For changes to how packages are built, checked or tested, run the integrations suite and the
   serverless tests from your pull request
   ([Testing with integrations repository](README.md#testing-with-integrations-repository),
   [Testing with Elastic serverless](README.md#testing-with-elastic-serverless)).

## Opening a pull request

Fill in [the PR template](.github/PULL_REQUEST_TEMPLATE.md). Reviews come from the owners in
`.github/CODEOWNERS`.

## AI-assisted contributions

AI-assisted contributions are welcome and held to the same bar as any other. Read
[AI.md](AI.md) before opening a pull request that was written with the help of an AI tool.

The repository ships [Agent Skills](AGENTS.md#agent-skills) for Claude Code, GitHub Copilot and
Cursor. Run `review-pr` on your branch before asking for review.

## Releases

Maintainers follow the README [Release process](README.md#release-process).
