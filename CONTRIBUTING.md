# Contributing

Thanks for helping with smologdb.

## Setup

You need Go 1.26 and Node.js (for the UI).

```sh
make demo    # a local cluster with fake logs
make ui      # the web UI at http://127.0.0.1:3000
make unit    # run this before opening a PR
```

Don't commit the built UI (`cmd/smologdb/ui`) in a pull request. The maintainer rebuilds it with `make ui-build` before a release.

## Picking an issue

- Start with one labeled [`good first issue`](https://github.com/niladrix719/SmologDB/labels/good%20first%20issue).
- Comment on the issue before you start, so two people don't work on the same thing.
- Ask questions in the issue. Asking is part of the work.

## Pull requests

- One issue per PR. Keep it small.
- Add a test that fails without your change.
- In the description, say what you changed and why, and link the issue (`Fixes #12`).
- Expect review comments. Each one explains the reason, so you can learn from it.

## Using AI

AI-assisted is fine. AI-generated is not.

- You must understand every change in your PR and be able to explain any line of it when asked.
- Write the PR description and your replies to review comments yourself, without AI.
- Use AI to learn: to explain code, an error, or a Go feature. Don't submit its output as your own work.
- PRs that look like AI slop will be closed.
