# Contributing to Mitosis

Mitosis is an early-stage MySQL database-branching project. Bug reports,
documentation improvements, and focused pull requests are welcome.

## Development

Requirements: Go 1.25+, Docker for runtime work, and ZFS plus MySQL tooling for
host integration tests.

```bash
git clone https://github.com/butterball04/mitosis.git
cd mitosis
go test ./...
go vet ./...
go test -race ./...
```

Run `scripts/release-gate.sh` before opening a pull request. Changes to
observable behavior should follow a red-green-refactor loop and include tests
against exported CLI, API, or package behavior where possible.

## Pull requests

- Keep changes scoped and explain the user-visible outcome.
- Never commit database credentials, API tokens, customer data, Terraform
  state, or private certificate keys.
- Add migration and rollback notes for state, infrastructure, or database
  changes.
- Update user-facing documentation when commands or configuration change.

By contributing, you agree that your contribution is licensed under the MIT
License.
