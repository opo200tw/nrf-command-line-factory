# Repository Guidelines

## Project Structure & Module Organization

`README.md` defines a Go-based nRF programming desktop application for Windows 10 and 11, with external firmware selection, L/R target selection, status output, and success counters.

Firmware images must remain external files selected at runtime; do not embed them in the application.

Keep sample firmware for local testing under `sample/<project_name>/`, where `<project_name>` is the firmware project the files came from (for example `sample/example-project/LEFT.hex`). `sample/` is git-ignored and must stay out of version control. `test/` holds local scratch such as device backups and analysis notes, also git-ignored.

## Build, Test, and Development Commands

- `make dist` cross-compiles the release binaries (windows/amd64, darwin/arm64) into `dist/` with version stamping; `make package` also builds the release zips and `SHA256SUMS`. A bare `GOOS=windows GOARCH=amd64 go build -o dist/nrf-factory-windows-amd64.exe ./cmd/nrf-factory` works too but reports version `dev`.

Do not document a command as supported until its required module, package, or configuration file is committed.

## Coding Style & Naming Conventions

Keep UI code separate from nRF command execution so device behavior can be tested without launching the desktop interface. Preserve the user-facing `L` and `R` terminology used by the requirements.

Write no comments by default. Keep a comment only when it records a reason the code itself cannot express: a measured value or hardware limit together with its source, a workaround and the problem it works around, or an invariant a reader would otherwise break. Do not restate what the code does, narrate steps, add section-divider headings, or describe the change history.

## Testing Guidelines

Isolate hardware access behind interfaces and use fakes in routine tests. Clearly identify tests requiring an attached nRF device in the pull request.

## Windows Verification

Before starting a Windows-side check, look it up in `docs/TESTING.md` to see which tier it belongs to: Mac-only checks and the CI `windows-test` job need no VM, and only third-tier items (interactive desktop, real console window, USB device, or installer) need the local VM or real hardware.

Those checks run against the local Parallels VM named `Windows 11`, driven purely from the Mac CLI with `prlctl`. The reliable patterns and known traps live in the `my-windows-parallels-verify` skill, checked in under `.claude/skills/`; the full verified record is in `.docs/reviews/windows-parallels-verification.md`.

## Commit & Pull Request Guidelines

Use concise, imperative subjects such as `Add firmware selection validation`, and keep each commit focused on one concern.

Merge pull requests with a merge commit (`gh pr merge --merge`); do not rebase-merge or squash-merge.

Pull requests should explain the user-visible change, list verification commands, and link the relevant issue. Include screenshots for UI changes. For hardware-dependent work, record the Windows version, device model, programming tool, and observed result. Do not commit proprietary firmware, device identifiers, credentials, or machine-specific tool paths.
