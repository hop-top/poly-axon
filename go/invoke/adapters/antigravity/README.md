# antigravity adapter

Invocation adapter for the Antigravity CLI (`agy` binary).

## Last verified

- Date: 2026-12-05
- Binary: `agy` 1.5.23 (`agy --help`, `agy changelog`)

## Mapping summary

Source of truth: `Mappings()` in `mappings.go`.

| Universal | Native | Notes |
|---|---|---|
| `ModeRun` | `-p <prompt>` | print mode |
| `ModeInteractive` | (default) | `-i <prompt>` seeds an interactive session |
| `ModeResume` | `--conversation <id>` | alias `-r` |
| `Continue` | `--continue` | alias `-c` |
| `Fork` | unsupported | refused with error |
| `CWD` | `CommandSpec.Dir` | no `--cd` flag |
| `Model` | `--model` | |
| `Agent` | `--agent` | |
| `OutputJSON` | `--output-format json` | print mode only |
| `OutputStreamJSON` | `--output-format stream-json` | print mode only |
| `SandboxReadOnly` | `--mode plan` | shim |
| `SandboxWorkspaceWrite` | `--sandbox` (boolean) | shim, no tier value |
| `SandboxDangerFullAccess` | `--dangerously-skip-permissions` | **dangerous**; opt-in required |
| `ApprovalAsk` | (default) | shim; default Agent Mode is auto, no ask-every-time flag |
| `ApprovalPlan` | `--mode plan` | |
| `ApprovalAutoEdit` | `--mode accept-edits` | |
| `ApprovalAutoAll` | `--dangerously-skip-permissions` | **dangerous**; opt-in required |
| `ApprovalNever` | unsupported | no equivalent to claude's `dontAsk` |
| `AddDirs` | `--add-dir <dir>` | repeatable |
| `Files` | S-1 + S-3 | parent-dir reduce to `--add-dir`; prompt-block listing |
| `Images` | S-3 (prompt-block) | no headless image flag |

## Anti-shims (refused mappings)

- `Fork = true`: error.
- `Approval = ApprovalNever`: error.
- `Approval = ApprovalAutoAll` or `Sandbox = SandboxDangerFullAccess` without `Config["uxp.allow_dangerous"]="true"`: error.

## Recognized Config keys (`antigravity.*` namespace)

`effort`, `project`, `settings`, `json_schema`, `print_timeout`, `disable_slash_commands`. Unknown keys yield an info diagnostic.
