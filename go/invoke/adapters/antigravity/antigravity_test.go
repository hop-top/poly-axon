package antigravity

import (
	"slices"
	"strings"
	"testing"

	"hop.top/axon"
	"hop.top/axon/invoke"
)

func build(t *testing.T, inv invoke.Invocation) (invoke.CommandSpec, invoke.Diagnostics) {
	t.Helper()
	inv.CLI = axon.HostAntigravity
	spec, ds, err := New().Build(inv)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return spec, ds
}

func buildErr(t *testing.T, inv invoke.Invocation) error {
	t.Helper()
	inv.CLI = axon.HostAntigravity
	_, _, err := New().Build(inv)
	return err
}

func hasSeq(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		if slices.Equal(args[i:i+len(seq)], seq) {
			return true
		}
	}
	return false
}

func TestCLIAndBinary(t *testing.T) {
	if New().CLI() != axon.HostAntigravity {
		t.Fatalf("CLI() = %q", New().CLI())
	}
	spec, _ := build(t, invoke.Invocation{Mode: invoke.ModeRun, Prompt: "hi"})
	if spec.Path != "agy" {
		t.Errorf("Path = %q, want agy", spec.Path)
	}
}

func TestRunUsesPrint(t *testing.T) {
	spec, _ := build(t, invoke.Invocation{Mode: invoke.ModeRun, Prompt: "hi"})
	if !hasSeq(spec.Args, "-p", "hi") {
		t.Errorf("args = %v", spec.Args)
	}
}

func TestInteractiveWithPrompt(t *testing.T) {
	spec, _ := build(t, invoke.Invocation{Mode: invoke.ModeInteractive, Prompt: "hi"})
	if !hasSeq(spec.Args, "-i", "hi") {
		t.Errorf("args = %v", spec.Args)
	}
}

func TestResume(t *testing.T) {
	spec, _ := build(t, invoke.Invocation{Mode: invoke.ModeResume, SessionID: "abc"})
	if !hasSeq(spec.Args, "--conversation", "abc") {
		t.Errorf("args = %v", spec.Args)
	}
	spec, _ = build(t, invoke.Invocation{Mode: invoke.ModeResume, Continue: true})
	if !slices.Contains(spec.Args, "--continue") {
		t.Errorf("args = %v", spec.Args)
	}
	if err := buildErr(t, invoke.Invocation{Mode: invoke.ModeResume}); err == nil {
		t.Error("resume without id or continue must fail")
	}
}

func TestForkRefused(t *testing.T) {
	if err := buildErr(t, invoke.Invocation{Mode: invoke.ModeRun, Fork: true}); err == nil {
		t.Error("Fork must be refused")
	}
}

func TestAgentModelCWD(t *testing.T) {
	spec, _ := build(t, invoke.Invocation{Mode: invoke.ModeRun, Prompt: "x",
		Agent: "reviewer", Model: "m1", CWD: "/w"})
	if !hasSeq(spec.Args, "--agent", "reviewer") || !hasSeq(spec.Args, "--model", "m1") {
		t.Errorf("args = %v", spec.Args)
	}
	if spec.Dir != "/w" {
		t.Errorf("Dir = %q", spec.Dir)
	}
}

func TestOutputFormats(t *testing.T) {
	for out, want := range map[invoke.OutputFormat]string{
		invoke.OutputJSON: "json", invoke.OutputStreamJSON: "stream-json"} {
		spec, _ := build(t, invoke.Invocation{Mode: invoke.ModeRun, Prompt: "x", Output: out})
		if !hasSeq(spec.Args, "--output-format", want) {
			t.Errorf("%s: args = %v", out, spec.Args)
		}
	}
}

func TestApproval(t *testing.T) {
	for a, mode := range map[invoke.ApprovalMode]string{
		invoke.ApprovalPlan: "plan", invoke.ApprovalAutoEdit: "accept-edits"} {
		spec, _ := build(t, invoke.Invocation{Mode: invoke.ModeRun, Prompt: "x", Approval: a})
		if !hasSeq(spec.Args, "--mode", mode) {
			t.Errorf("%s: args = %v", a, spec.Args)
		}
	}
	if err := buildErr(t, invoke.Invocation{Mode: invoke.ModeRun, Approval: invoke.ApprovalNever}); err == nil {
		t.Error("ApprovalNever must be refused")
	}
	if err := buildErr(t, invoke.Invocation{Mode: invoke.ModeRun, Approval: invoke.ApprovalAutoAll}); err == nil {
		t.Error("AutoAll without opt-in must be refused")
	}
	spec, _ := build(t, invoke.Invocation{Mode: invoke.ModeRun, Prompt: "x",
		Approval: invoke.ApprovalAutoAll, Config: map[string]string{"uxp.allow_dangerous": "true"}})
	if !slices.Contains(spec.Args, "--dangerously-skip-permissions") {
		t.Errorf("args = %v", spec.Args)
	}
}

func TestSandbox(t *testing.T) {
	spec, _ := build(t, invoke.Invocation{Mode: invoke.ModeRun, Prompt: "x", Sandbox: invoke.SandboxWorkspaceWrite})
	if !slices.Contains(spec.Args, "--sandbox") {
		t.Errorf("args = %v", spec.Args)
	}
	if err := buildErr(t, invoke.Invocation{Mode: invoke.ModeRun, Sandbox: invoke.SandboxDangerFullAccess}); err == nil {
		t.Error("danger sandbox without opt-in must be refused")
	}
}

func TestAddDirsAndFiles(t *testing.T) {
	spec, ds := build(t, invoke.Invocation{Mode: invoke.ModeRun, Prompt: "review",
		AddDirs: []string{"/a"}, Files: []string{"pkg/x.go"}})
	if !hasSeq(spec.Args, "--add-dir", "/a") || !hasSeq(spec.Args, "--add-dir", "pkg") {
		t.Errorf("args = %v", spec.Args)
	}
	var p string
	for i, a := range spec.Args {
		if a == "-p" {
			p = spec.Args[i+1]
		}
	}
	if !strings.Contains(p, "pkg/x.go") || !strings.Contains(p, "review") {
		t.Errorf("prompt block missing: %q", p)
	}
	if len(ds) == 0 {
		t.Error("Files shim must emit a diagnostic")
	}
}

func TestMappingsAndToolsCoverUniversal(t *testing.T) {
	if len(New().Mappings()) != 22 {
		t.Errorf("mappings = %d, want 22", len(New().Mappings()))
	}
	if len(New().ToolCapabilities()) != 14 {
		t.Errorf("tools = %d, want 14", len(New().ToolCapabilities()))
	}
}
