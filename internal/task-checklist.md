# Task: remove the code, keep the documents with the business logic

Owner's task, 2026-12-22: study the project, delete all code, commit and push; only the documents with the business
logic stay. The last commit that holds the code is `e045a8d`.

## Preparation

- [+] Documents read; code told apart from documents, also inside the code folders

## Removal

- [+] Go: `backend/`, `go.mod`, linter and formatter settings
- [+] Python: `python/`, except the descriptions of the services
- [+] Database migrations, deployment, configuration examples, machine-readable contracts
- [+] Git hooks, CI workflows, Dependabot: they only run or update the code
- [+] Rust: `legacy/rust`, on the owner's separate word; the descriptions of the services moved to `docs/services/`

## Documents

- [+] README, contracts, architecture, handoff and decisions say that the code is gone and where it can be found

## Completion

- [+] What is left holds no code; `docs/SPEC.md` is unchanged
- [-] Quality gate: not run, `xtask` was removed with the code
- [+] Merged into `main` and pushed
