// Package antigravity implements the InvocationAdapter for the
// Antigravity CLI (binary agy).
//
// Help-text basis: agy 1.5.23 (2026-12-05 `agy --help` capture).
//
// Shape: print mode is `-p <prompt>`; resume is `--conversation <id>`
// (alias -r), continue is `--continue` (-c). `--agent` and `--model` are
// native. Approval is `--mode accept-edits|auto|plan`; there is no
// flag for ask-every-time and the default Agent Mode is auto.
// `--dangerously-skip-permissions` is the auto-all flag. `--sandbox` is a
// boolean terminal-restriction switch, not a tier.
package antigravity

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"hop.top/axon"
	"hop.top/axon/invoke"
	"hop.top/axon/invoke/shim"
)

// Binary is the executable name CommandSpec.Path carries.
const Binary = "agy"

type Adapter struct{}

func New() Adapter { return Adapter{} }

func (Adapter) CLI() string { return axon.HostAntigravity }

func (Adapter) Build(inv invoke.Invocation) (invoke.CommandSpec, invoke.Diagnostics, error) {
	var ds invoke.Diagnostics

	if !inv.Mode.Valid() {
		return invoke.CommandSpec{}, ds, fmt.Errorf("antigravity: Mode %q is not valid", inv.Mode)
	}
	if inv.Fork {
		return invoke.CommandSpec{}, ds, errors.New("antigravity: Fork is unsupported")
	}

	args := []string{}

	switch inv.Mode {
	case invoke.ModeInteractive, invoke.ModeRun:
		// prompt flag appended last
	case invoke.ModeResume:
		if inv.SessionID == "" && !inv.Continue {
			return invoke.CommandSpec{}, ds,
				errors.New("antigravity: ModeResume requires SessionID or Continue=true")
		}
		if inv.Continue {
			args = append(args, "--continue")
		} else {
			args = append(args, "--conversation", inv.SessionID)
		}
	}

	if inv.Model != "" {
		args = append(args, "--model", inv.Model)
	}
	if inv.Agent != "" {
		args = append(args, "--agent", inv.Agent)
	}

	switch inv.Output {
	case invoke.OutputDefault, invoke.OutputText:
	case invoke.OutputJSON:
		args = append(args, "--output-format", "json")
	case invoke.OutputStreamJSON:
		args = append(args, "--output-format", "stream-json")
	default:
		return invoke.CommandSpec{}, ds, fmt.Errorf("antigravity: Output %q is not valid", inv.Output)
	}

	switch inv.Approval {
	case invoke.ApprovalDefault, invoke.ApprovalAsk:
	case invoke.ApprovalAutoEdit:
		args = append(args, "--mode", "accept-edits")
	case invoke.ApprovalPlan:
		args = append(args, "--mode", "plan")
	case invoke.ApprovalAutoAll:
		if !configBool(inv.Config, "uxp.allow_dangerous") {
			ds.Add(shim.RefuseDangerousDegradation(
				"Approval", string(inv.Approval),
				"--dangerously-skip-permissions",
				[]string{"ApprovalAsk", "ApprovalAutoEdit"}))
			return invoke.CommandSpec{}, ds,
				errors.New("antigravity: ApprovalAutoAll is dangerous; set Config[\"uxp.allow_dangerous\"]=\"true\" to opt in")
		}
		args = append(args, "--dangerously-skip-permissions")
	case invoke.ApprovalNever:
		return invoke.CommandSpec{}, ds, errors.New(
			"antigravity: ApprovalNever is unsupported (no equivalent to claude's dontAsk)")
	default:
		return invoke.CommandSpec{}, ds, fmt.Errorf("antigravity: Approval %q is not valid", inv.Approval)
	}

	switch inv.Sandbox {
	case invoke.SandboxDefault:
	case invoke.SandboxReadOnly:
		if !slices.Contains(args, "--mode") {
			args = append(args, "--mode", "plan")
		}
		ds.Add(invoke.Diagnostic{Level: "warning", Option: "Sandbox",
			Message: "SandboxReadOnly shimmed via --mode plan; not a true sandbox"})
	case invoke.SandboxWorkspaceWrite:
		args = append(args, "--sandbox")
		ds.Add(invoke.Diagnostic{Level: "info", Option: "Sandbox",
			Message: "SandboxWorkspaceWrite mapped to agy's boolean --sandbox flag (terminal restrictions)"})
	case invoke.SandboxDangerFullAccess:
		if !configBool(inv.Config, "uxp.allow_dangerous") {
			ds.Add(shim.RefuseDangerousDegradation(
				"Sandbox", string(inv.Sandbox),
				"--dangerously-skip-permissions",
				[]string{"SandboxWorkspaceWrite", "SandboxReadOnly"}))
			return invoke.CommandSpec{}, ds, errors.New(
				"antigravity: SandboxDangerFullAccess is dangerous; set Config[\"uxp.allow_dangerous\"]=\"true\" to opt in")
		}
		if !slices.Contains(args, "--dangerously-skip-permissions") {
			args = append(args, "--dangerously-skip-permissions")
		}
	default:
		return invoke.CommandSpec{}, ds, fmt.Errorf("antigravity: Sandbox %q is not valid", inv.Sandbox)
	}

	for _, d := range inv.AddDirs {
		args = append(args, "--add-dir", d)
	}

	if len(inv.Files) > 0 {
		parents := shim.ExpandToParentDirs(inv.Files)
		for _, p := range parents {
			if !slices.Contains(inv.AddDirs, p) {
				args = append(args, "--add-dir", p)
			}
		}
		ds.Add(invoke.Diagnostic{Level: "warning", Option: "Files",
			Message: fmt.Sprintf("Files reduced to %d parent dir(s) via --add-dir and listed in prompt block (S-1+S-3)", len(parents))})
	}
	if len(inv.Images) > 0 {
		ds.Add(invoke.Diagnostic{Level: "warning", Option: "Images",
			Message: fmt.Sprintf("%d image(s) listed in prompt block; agy has no headless image flag", len(inv.Images))})
	}

	args = appendConfigArgs(args, inv.Config, &ds)

	args = append(args, inv.ExtraArgs...)

	if prompt := composePrompt(inv); prompt != "" {
		switch inv.Mode {
		case invoke.ModeInteractive:
			args = append(args, "-i", prompt)
		default:
			args = append(args, "-p", prompt)
		}
	}

	return invoke.CommandSpec{Path: Binary, Args: args, Dir: inv.CWD, Env: inv.Env}, ds, nil
}

func composePrompt(inv invoke.Invocation) string {
	var b strings.Builder
	if len(inv.Files) > 0 {
		b.WriteString(shim.FormatFileBlock(inv.Files, inv.CWD))
		b.WriteString("\n")
	}
	if len(inv.Images) > 0 {
		b.WriteString("Images relevant to this task:\n")
		for _, img := range inv.Images {
			fmt.Fprintf(&b, "- %s\n", img)
		}
		b.WriteString("\n")
	}
	b.WriteString(inv.Prompt)
	return b.String()
}

func appendConfigArgs(args []string, cfg map[string]string, ds *invoke.Diagnostics) []string {
	const ns = "antigravity."
	keys := make([]string, 0, len(cfg))
	for k := range cfg {
		if strings.HasPrefix(k, ns) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		v := cfg[k]
		switch strings.TrimPrefix(k, ns) {
		case "effort":
			args = append(args, "--effort", v)
		case "project":
			args = append(args, "--project", v)
		case "settings":
			args = append(args, "--settings", v)
		case "json_schema":
			args = append(args, "--json-schema", v)
		case "print_timeout":
			args = append(args, "--print-timeout", v)
		case "disable_slash_commands":
			if configBoolStr(v) {
				args = append(args, "--disable-slash-commands")
			}
		default:
			ds.Add(invoke.Diagnostic{Level: "info", Option: "Config",
				Message: fmt.Sprintf("unknown antigravity Config key: %s", k)})
		}
	}
	return args
}

func configBool(cfg map[string]string, key string) bool {
	return configBoolStr(cfg[key])
}

func configBoolStr(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes", "on":
		return true
	}
	return false
}
