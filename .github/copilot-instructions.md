# Workspace Instructions — Homestead Manager

## Rules
Before generating or reviewing any code in this repository:
1. Read and follow all rules in `AGI.md` at the repository root
2. Read `STYLE_GUIDE.md` at the repository root — all code must comply, even when surrounding code does not

## Project structure
The current repository structure is summarized in `Plan.md`. Keep this document and `README.md` in sync when the project layout or major design changes.

## Key commands
All interactions with the project should go through the `Makefile`. Run `make help` for a full list. Most common:

| Task | Command |
|---|---|
| Start dev environment | `make dev` |
| Type check | `make type-check` |
| Lint / pre-commit checks | `make pre-commit` |
| View logs | `make dev-logs` |