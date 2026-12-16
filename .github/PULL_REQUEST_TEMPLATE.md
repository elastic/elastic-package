## What does this PR do?

<!-- Mandatory
Explain here WHAT changes you made in the PR.
-->

## Why is it important?

<!-- Mandatory
Explain here the WHY, or the rationale/motivation for the changes.
-->

## Checklist

<!-- Mandatory
List here all the items you have verified BEFORE sending this PR. Please DO NOT remove any item, striking through those that do not apply. (Just in case, strikethrough uses two tildes. ~~Scratch this.~~)
See AGENTS.md for the rules behind each item.
-->

- [ ] I have added unit tests and a test package under [`test/packages`](https://github.com/elastic/elastic-package/tree/main/test/packages) where needed.
- [ ] I have updated the docs (`docs/howto/`, `tools/readme/readme.md.tmpl` or command descriptions, then `make update`).
- [ ] I have run `make check-static`.
- [ ] I have considered the impact on the integrations repository and on supported stack versions, and run `test integrations` (or asked a maintainer to) where the change affects how packages are built, checked or tested.
- [ ] The PR title describes the change for the release notes.

## Generative AI disclosure

<!-- Mandatory
See AI.md. You are the author of this change and must be able to explain every line of it.
-->

- [ ] No generative AI tool was used to create this contribution.
- [ ] A generative AI tool was used. Tool(s), model(s), and how they were used:

## Related issues

<!-- Mandatory for contributors outside Elastic
Link an issue labeled `help wanted` or `good first issue`, or an issue or proposal document where a maintainer agreed to the approach.
Pull requests without one may be closed without review. See CONTRIBUTING.md.

Link related issues below. Insert the issue link or reference after the word "Closes" if merging this should automatically close it.

- Closes #123
- Relates #123
- Requires #123
- Supersedes #123
-->
-

## How to test this PR locally

<!-- Recommended
Commands a reviewer can run to see the change working, e.g. `elastic-package test -C test/packages/parallel/apache`.
-->

## Proposed commit message

<!-- Recommended
Commit message to use when squash-merging this PR, instead of the list of branch commits: a title, a blank line, then a few lines on what changed and why, wrapped at ~72 characters. The title becomes the release note.
-->
