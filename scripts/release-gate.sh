#!/bin/sh
set -eu

repo_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$repo_dir"

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
    printf 'gofmt required for:\n%s\n' "$unformatted" >&2
    exit 1
fi

go test ./...
go vet ./...
go test -race ./...

if command -v terraform >/dev/null 2>&1; then
    terraform -chdir=infra fmt -check main.tf variables.tf outputs.tf
    terraform -chdir=infra init -backend=false
    terraform -chdir=infra validate
else
    printf 'terraform not installed; skipping Terraform validation\n' >&2
fi

if command -v goreleaser >/dev/null 2>&1; then
    goreleaser check
else
    printf 'goreleaser not installed; skipping release config validation\n' >&2
fi
