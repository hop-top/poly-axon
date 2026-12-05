package antigravity

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"hop.top/axon"
	"hop.top/axon/hooks"
)

// Fixtures under spec/fixtures/hosts/antigravity are envelopes captured
// from agy 1.5.23 (2026-12-05) with identifiers and paths normalized.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "spec", "fixtures", "hosts", "antigravity", name)) //nolint:gosec // test fixture path, literal names
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func jsonEq(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	return string(p) == string(q)
}

func TestInputRoundTripAndEvent(t *testing.T) {
	want := map[string]axon.Event{
		"SessionStart.input.json":     axon.EventSessionStart,
		"UserPromptSubmit.input.json": axon.EventUserPromptSubmit,
		"PreToolUse.input.json":       axon.EventPreToolUse,
		"PostToolUse.input.json":      axon.EventPostToolUse,
		"Stop.input.json":             axon.EventStop,
	}
	c := New()
	for name, ev := range want {
		raw := fixture(t, name)
		in, err := c.DecodeInput(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if in.Event != ev {
			t.Errorf("%s: event = %q, want %q", name, in.Event, ev)
		}
		again, err := c.EncodeInput(in)
		if err != nil {
			t.Fatalf("%s: encode: %v", name, err)
		}
		if !jsonEq(raw, again) {
			t.Errorf("%s: round trip differs\n%s\n%s", name, raw, again)
		}
		if err := hooks.ValidateInput(axon.HostAntigravity, ev, again); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPreToolUseCanonicalFields(t *testing.T) {
	in, err := New().DecodeInput(fixture(t, "PreToolUse.input.json"))
	if err != nil {
		t.Fatal(err)
	}
	if in.ToolName != "read_file" || in.ToolInput["Path"] != "/tmp/axon/a.txt" {
		t.Errorf("tool = %q %v", in.ToolName, in.ToolInput)
	}
	if in.SessionID != "00000000-0000-4000-8000-000000000000" || in.Cwd != "/tmp/axon" {
		t.Errorf("session/cwd = %q %q", in.SessionID, in.Cwd)
	}
}

func TestPostToolUseCarriesResult(t *testing.T) {
	in, err := New().DecodeInput(fixture(t, "PostToolUse.input.json"))
	if err != nil {
		t.Fatal(err)
	}
	if in.ToolResponse["result"] != "Showing lines 1-1 of 1\n1: hello" {
		t.Errorf("response = %v", in.ToolResponse)
	}
}

func TestUserPromptSubmitPromptFromLastUserInput(t *testing.T) {
	in, err := New().DecodeInput(fixture(t, "UserPromptSubmit.input.json"))
	if err != nil {
		t.Fatal(err)
	}
	if in.Prompt != "Read the file a.txt and tell me its contents in one word." {
		t.Errorf("prompt = %q", in.Prompt)
	}
}

func TestEncodeInputHostEventNames(t *testing.T) {
	c := New()
	raw, err := c.EncodeInput(hooks.Input{Event: axon.EventUserPromptSubmit, SessionID: "s", Cwd: "/w", Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m["hookEventName"] != "PreInvocation" || m["lastUserInput"] != "hi" || m["conversationId"] != "s" {
		t.Errorf("envelope = %v", m)
	}
}

func TestEncodeInputUnsupportedEvent(t *testing.T) {
	for _, ev := range []axon.Event{axon.EventSessionEnd, axon.EventPostToolUseFailure, axon.EventNotification} {
		_, err := New().EncodeInput(hooks.Input{Event: ev})
		if !errors.Is(err, hooks.ErrUnsupportedEvent) {
			t.Errorf("%s: err = %v", ev, err)
		}
	}
}

func TestDecodeInputErrors(t *testing.T) {
	c := New()
	if _, err := c.DecodeInput([]byte(`{`)); !errors.Is(err, hooks.ErrSchema) {
		t.Errorf("bad json: %v", err)
	}
	if _, err := c.DecodeInput([]byte(`{"cwd":"/"}`)); !errors.Is(err, hooks.ErrSchema) {
		t.Errorf("missing discriminator: %v", err)
	}
	// PostInvocation is an agy event with no canonical mapping.
	if _, err := c.DecodeInput([]byte(`{"hookEventName":"PostInvocation"}`)); !errors.Is(err, hooks.ErrUnsupportedEvent) {
		t.Errorf("PostInvocation: %v", err)
	}
}

func TestEncodeDecisionShapes(t *testing.T) {
	c := New()
	cases := []struct {
		name string
		d    hooks.Decision
		want string
	}{
		{"pre allow", hooks.Decision{Action: hooks.ActionAllow}, `{"decision":"allow"}`},
		{"pre block", hooks.Decision{Action: hooks.ActionBlock, Message: "no"}, `{"decision":"deny","reason":"no"}`},
		{"pre warn", hooks.Decision{Action: hooks.ActionWarn, Message: "careful"}, `{"decision":"allow","reason":"careful"}`},
		{"pre rewrite", hooks.Decision{Action: hooks.ActionRewrite, Rewrite: map[string]any{"CommandLine": "ls"}},
			`{"decision":"allow","overwrite":{"CommandLine":"ls"}}`},
		{"stop block", hooks.Decision{Event: axon.EventStop, Action: hooks.ActionBlock, Message: "more"},
			`{"decision":"continue","reason":"more"}`},
		{"stop allow", hooks.Decision{Event: axon.EventStop, Action: hooks.ActionAllow}, `{"decision":"allow"}`},
		{"prompt block", hooks.Decision{Event: axon.EventUserPromptSubmit, Action: hooks.ActionBlock, Message: "nope"},
			`{"injectSteps":[{"errorMessage":{"userMessage":"nope"}}],"terminationBehavior":"terminate"}`},
		{"prompt warn", hooks.Decision{Event: axon.EventUserPromptSubmit, Action: hooks.ActionWarn, Message: "hm"},
			`{"injectSteps":[{"systemMessage":{"systemMessage":"hm"}}]}`},
		{"session allow", hooks.Decision{Event: axon.EventSessionStart, Action: hooks.ActionAllow}, `{}`},
		{"post allow", hooks.Decision{Event: axon.EventPostToolUse, Action: hooks.ActionAllow}, `{}`},
	}
	for _, tc := range cases {
		b, code, err := c.EncodeDecision(tc.d)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if code != 0 {
			t.Errorf("%s: exit %d; agy ignores hook exit status, want 0", tc.name, code)
		}
		if !jsonEq(b, []byte(tc.want)) {
			t.Errorf("%s: got %s want %s", tc.name, b, tc.want)
		}
	}
}

func TestEncodeDecisionRefusals(t *testing.T) {
	c := New()
	if _, _, err := c.EncodeDecision(hooks.Decision{Event: axon.EventPostToolUse, Action: hooks.ActionBlock}); !errors.Is(err, hooks.ErrUnsupportedAction) {
		t.Errorf("post block: %v", err)
	}
	if _, _, err := c.EncodeDecision(hooks.Decision{Event: axon.EventStop, Action: hooks.ActionRewrite}); !errors.Is(err, hooks.ErrUnsupportedAction) {
		t.Errorf("stop rewrite: %v", err)
	}
	if _, _, err := c.EncodeDecision(hooks.Decision{Event: axon.EventSessionEnd, Action: hooks.ActionAllow}); !errors.Is(err, hooks.ErrUnsupportedEvent) {
		t.Errorf("session end: %v", err)
	}
	if _, _, err := c.EncodeDecision(hooks.Decision{}); !errors.Is(err, hooks.ErrUnsupportedAction) {
		t.Errorf("zero action: %v", err)
	}
}

func TestEncodedDecisionsValidateAgainstSchemas(t *testing.T) {
	c := New()
	cases := []hooks.Decision{
		{Event: axon.EventPreToolUse, Action: hooks.ActionAllow},
		{Event: axon.EventPreToolUse, Action: hooks.ActionBlock, Message: "x"},
		{Event: axon.EventPreToolUse, Action: hooks.ActionWarn, Message: "x"},
		{Event: axon.EventPreToolUse, Action: hooks.ActionRewrite, Rewrite: map[string]any{"a": 1}},
		{Event: axon.EventStop, Action: hooks.ActionBlock, Message: "x"},
		{Event: axon.EventStop, Action: hooks.ActionAllow},
		{Event: axon.EventUserPromptSubmit, Action: hooks.ActionBlock, Message: "x"},
	}
	for _, d := range cases {
		b, _, err := c.EncodeDecision(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := hooks.ValidateDecision(axon.HostAntigravity, d.Event, d.Action, b); err != nil {
			t.Errorf("%s/%s: %v", d.Event, d.Action, err)
		}
	}
}

func TestDecodeDecision(t *testing.T) {
	c := New()
	cases := []struct {
		name   string
		in     string
		action hooks.Action
		msg    string
	}{
		{"deny", `{"decision":"deny","reason":"r"}`, hooks.ActionBlock, "r"},
		{"deny_unless_prior_grant", `{"decision":"deny_unless_prior_grant"}`, hooks.ActionBlock, ""},
		{"allow", `{"decision":"allow"}`, hooks.ActionAllow, ""},
		{"auto_approve", `{"decision":"auto_approve"}`, hooks.ActionAllow, ""},
		{"allow+reason is warn", `{"decision":"allow","reason":"w"}`, hooks.ActionWarn, "w"},
		{"continue", `{"decision":"continue","reason":"more"}`, hooks.ActionBlock, "more"},
		{"terminate", `{"injectSteps":[{"errorMessage":{"userMessage":"m"}}],"terminationBehavior":"terminate"}`, hooks.ActionBlock, "m"},
		{"inject system", `{"injectSteps":[{"systemMessage":{"systemMessage":"s"}}]}`, hooks.ActionWarn, "s"},
		{"empty object", `{}`, hooks.ActionAllow, ""},
	}
	for _, tc := range cases {
		d, err := c.DecodeDecision([]byte(tc.in), 0)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if d.Action != tc.action || d.Message != tc.msg {
			t.Errorf("%s: got %+v", tc.name, d)
		}
	}
	d, _ := c.DecodeDecision([]byte(`{"decision":"allow","overwrite":{"CommandLine":"ls"}}`), 0)
	if d.Action != hooks.ActionRewrite || d.Rewrite == nil {
		t.Errorf("rewrite: %+v", d)
	}
	d, _ = c.DecodeDecision([]byte(`{"decision":"ask","reason":"confirm"}`), 0)
	if d.Action != hooks.ActionWarn || d.Metadata["decision"] != "ask" {
		t.Errorf("ask: %+v", d)
	}
}

// agy ignores hook exit status (exit 2 + stderr did not block, probed
// 2026-12-05), so a non-zero exit with empty stdout must not decode to block.
func TestExitCodeCarriesNoDecision(t *testing.T) {
	d, err := New().DecodeDecision(nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	if d.Action != hooks.ActionAllow {
		t.Errorf("action = %q, want allow", d.Action)
	}
}

func TestDecodeDecisionBadJSON(t *testing.T) {
	if _, err := New().DecodeDecision([]byte(`{`), 0); !errors.Is(err, hooks.ErrSchema) {
		t.Errorf("err = %v", err)
	}
}
