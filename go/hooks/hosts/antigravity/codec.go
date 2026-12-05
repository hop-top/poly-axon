// Package antigravity implements the axon hooks Codec for the Antigravity
// CLI (agy). Envelopes were captured from agy 1.5.23 on 2026-12-05; the
// decision shapes follow antigravity.google/docs/hooks, and the PreToolUse
// deny path (JSON on stdout, exit 0) was confirmed live.
package antigravity

import (
	"bytes"
	"encoding/json"
	"fmt"

	"hop.top/axon"
	"hop.top/axon/hooks"
)

type codec struct {
	host            axon.Host
	caps            hooks.Capabilities
	hostToCanonical map[string]axon.Event
}

// New returns the Antigravity codec. Panics if the spec lacks the host,
// which the conformance test prevents.
func New() hooks.Codec {
	h, ok := axon.Get(axon.HostAntigravity)
	if !ok {
		panic("axon: antigravity host missing from spec")
	}
	caps, err := hooks.LoadCapabilities(axon.HostAntigravity)
	if err != nil {
		panic(err)
	}
	rev, err := caps.DecodeMap()
	if err != nil {
		panic(err)
	}
	return &codec{host: h, caps: caps, hostToCanonical: rev}
}

func (c *codec) Host() string                     { return c.host.Name }
func (c *codec) Capabilities() hooks.Capabilities { return c.caps }

// Extra keys the codec reserves for fields with no canonical slot but a
// fixed place in the wire envelope.
const extraToolCallID = "toolCallId"

// EncodeInput builds agy's native hook stdin envelope. Only native and
// close events can be encoded.
func (c *codec) EncodeInput(in hooks.Input) ([]byte, error) {
	level, ok := c.caps.Level(in.Event)
	if !ok || (level != hooks.LevelNative && level != hooks.LevelClose) {
		return nil, fmt.Errorf("%w: %s/%s", hooks.ErrUnsupportedEvent, c.host.Name, in.Event)
	}
	hostEvent, ok := c.caps.HostEvent(in.Event)
	if !ok {
		return nil, fmt.Errorf("%w: %s/%s", hooks.ErrUnsupportedEvent, c.host.Name, in.Event)
	}
	// Extra first; canonical fields overwrite colliding keys.
	out := map[string]any{}
	for k, v := range in.Extra {
		if k != extraToolCallID && k != "session_id" {
			out[k] = v
		}
	}
	out["hookEventName"] = hostEvent
	out["conversationId"] = in.SessionID
	out["cwd"] = in.Cwd
	if _, ok := out["workspacePaths"]; !ok {
		out["workspacePaths"] = []string{in.Cwd}
	}
	switch in.Event {
	case axon.EventPreToolUse, axon.EventPostToolUse:
		id, _ := in.Extra[extraToolCallID].(string)
		args := in.ToolInput
		if args == nil {
			args = map[string]any{}
		}
		out["toolCall"] = map[string]any{"id": id, "name": in.ToolName, "args": args}
		if in.Event == axon.EventPostToolUse {
			if r, ok := in.ToolResponse["result"].(string); ok {
				out["result"] = r
			}
		}
	case axon.EventUserPromptSubmit:
		out["lastUserInput"] = in.Prompt
		if _, ok := out["invocationNum"]; !ok {
			out["invocationNum"] = 0
		}
	case axon.EventStop:
		if _, ok := out["fullyIdle"]; !ok {
			out["fullyIdle"] = true
		}
	}
	return json.Marshal(out)
}

// DecodeInput parses agy's native hook stdin envelope. A hookEventName
// with no canonical mapping (PostInvocation) is ErrUnsupportedEvent.
func (c *codec) DecodeInput(raw []byte) (hooks.Input, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return hooks.Input{}, fmt.Errorf("%w: antigravity input: %v", hooks.ErrSchema, err)
	}
	hostEvent, ok := m["hookEventName"].(string)
	if !ok || hostEvent == "" {
		return hooks.Input{}, fmt.Errorf("%w: antigravity input: missing hookEventName", hooks.ErrSchema)
	}
	ev, known := c.hostToCanonical[hostEvent]
	if !known {
		return hooks.Input{}, fmt.Errorf("%w: %s/%s", hooks.ErrUnsupportedEvent, c.host.Name, hostEvent)
	}
	in := hooks.Input{Event: ev, Extra: map[string]any{}}
	in.SessionID, _ = m["conversationId"].(string)
	in.Cwd, _ = m["cwd"].(string)
	if tc, ok := m["toolCall"].(map[string]any); ok {
		in.ToolName, _ = tc["name"].(string)
		in.ToolInput, _ = tc["args"].(map[string]any)
		if id, ok := tc["id"].(string); ok {
			in.Extra[extraToolCallID] = id
		}
	}
	if r, ok := m["result"].(string); ok {
		in.ToolResponse = map[string]any{"result": r}
	}
	if ev == axon.EventUserPromptSubmit {
		in.Prompt, _ = m["lastUserInput"].(string)
	}
	for k, v := range m {
		switch k {
		case "hookEventName", "conversationId", "cwd", "toolCall", "result":
		case "lastUserInput":
			if ev != axon.EventUserPromptSubmit {
				in.Extra[k] = v
			}
		default:
			in.Extra[k] = v
		}
	}
	return in, nil
}

// EncodeDecision emits agy's native decision JSON. agy ignores a hook's
// exit status (exit 2 with stderr did not block a tool call), so every
// action exits 0 and the decision travels in JSON only.
//
// Shapes by event: PreToolUse (and a blank Event) uses {decision, reason,
// overwrite}; Stop uses decision "continue" to keep the agent running;
// UserPromptSubmit (agy PreInvocation) blocks with terminationBehavior
// "terminate" plus an errorMessage; SessionStart and PostToolUse accept
// {}. agy has no warn decision: on PreToolUse warn is allow with a
// reason, elsewhere it is an injected systemMessage step.
func (c *codec) EncodeDecision(d hooks.Decision) ([]byte, int, error) {
	if err := c.checkEvent(d.Event); err != nil {
		return nil, 0, err
	}
	ev := d.Event
	if ev == "" {
		ev = axon.EventPreToolUse
	}
	out, err := c.shape(ev, d)
	if err != nil {
		return nil, 0, err
	}
	b, err := json.Marshal(out)
	return b, c.host.ExitCodes.Allow, err
}

func (c *codec) shape(ev axon.Event, d hooks.Decision) (map[string]any, error) {
	unsupported := fmt.Errorf("%w: antigravity %s cannot express action %q", hooks.ErrUnsupportedAction, ev, d.Action)
	switch ev {
	case axon.EventPreToolUse:
		switch d.Action {
		case hooks.ActionAllow:
			return map[string]any{"decision": "allow"}, nil
		case hooks.ActionWarn:
			out := map[string]any{"decision": "allow"}
			if d.Message != "" {
				out["reason"] = d.Message
			}
			return out, nil
		case hooks.ActionRewrite:
			return map[string]any{"decision": "allow", "overwrite": d.Rewrite}, nil
		case hooks.ActionBlock:
			return map[string]any{"decision": "deny", "reason": d.Message}, nil
		}
	case axon.EventStop:
		switch d.Action {
		case hooks.ActionAllow:
			return map[string]any{"decision": "allow"}, nil
		case hooks.ActionBlock:
			out := map[string]any{"decision": "continue"}
			if d.Message != "" {
				out["reason"] = d.Message
			}
			return out, nil
		}
	case axon.EventUserPromptSubmit:
		switch d.Action {
		case hooks.ActionAllow:
			return map[string]any{}, nil
		case hooks.ActionWarn:
			return systemMessage(d.Message), nil
		case hooks.ActionBlock:
			return map[string]any{
				"injectSteps":         []any{map[string]any{"errorMessage": map[string]any{"userMessage": d.Message}}},
				"terminationBehavior": "terminate",
			}, nil
		}
	case axon.EventSessionStart:
		switch d.Action {
		case hooks.ActionAllow:
			return map[string]any{}, nil
		case hooks.ActionWarn:
			return systemMessage(d.Message), nil
		}
	case axon.EventPostToolUse:
		if d.Action == hooks.ActionAllow {
			return map[string]any{}, nil
		}
	}
	return nil, unsupported
}

func systemMessage(msg string) map[string]any {
	return map[string]any{"injectSteps": []any{
		map[string]any{"systemMessage": map[string]any{"systemMessage": msg}},
	}}
}

func (c *codec) checkEvent(ev axon.Event) error {
	if ev == "" {
		return nil
	}
	lvl, ok := c.caps.Level(ev)
	if !ok || (lvl != hooks.LevelNative && lvl != hooks.LevelClose) {
		return fmt.Errorf("%w: %s/%s", hooks.ErrUnsupportedEvent, c.host.Name, ev)
	}
	return nil
}

// DecodeDecision reads agy's decision JSON. Empty stdout or an
// unrecognized shape is allow: agy ignores exit status, so the exit code
// is no signal.
func (c *codec) DecodeDecision(stdout []byte, _ int) (hooks.Decision, error) {
	if len(bytes.TrimSpace(stdout)) == 0 {
		return hooks.Decision{Action: hooks.ActionAllow}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(stdout, &m); err != nil {
		return hooks.Decision{}, fmt.Errorf("%w: antigravity decision: %v", hooks.ErrSchema, err)
	}
	return decodeShape(m), nil
}

func decodeShape(m map[string]any) hooks.Decision {
	d := hooks.Decision{Action: hooks.ActionAllow}
	d.Message, _ = m["reason"].(string)
	if s, _ := m["decision"].(string); s != "" {
		switch s {
		case "deny", "deny_unless_prior_grant", "continue":
			d.Action = hooks.ActionBlock
		case "ask", "force_ask":
			d.Action = hooks.ActionWarn
			d.Metadata = map[string]any{"decision": s}
		case "allow", "auto_approve":
			// allow with a reason only serves to warn
			if d.Message != "" {
				d.Action = hooks.ActionWarn
			}
		}
	}
	if ov, ok := m["overwrite"]; ok {
		d.Action, d.Rewrite = hooks.ActionRewrite, ov
	}
	msg, kind := stepMessage(m["injectSteps"])
	if m["terminationBehavior"] == "terminate" {
		d.Action = hooks.ActionBlock
	} else if kind != "" && d.Action == hooks.ActionAllow {
		d.Action = hooks.ActionWarn
	}
	if msg != "" && d.Message == "" {
		d.Message = msg
	}
	return d
}

// stepMessage returns the first message text found in injectSteps and
// which step kind carried it.
func stepMessage(v any) (string, string) {
	steps, _ := v.([]any)
	for _, s := range steps {
		step, _ := s.(map[string]any)
		for _, kind := range []string{"errorMessage", "systemMessage", "userMessage"} {
			val, ok := step[kind]
			if !ok {
				continue
			}
			switch x := val.(type) {
			case string:
				return x, kind
			case map[string]any:
				key := kind
				if kind == "errorMessage" {
					key = "userMessage"
				}
				t, _ := x[key].(string)
				return t, kind
			}
		}
	}
	return "", ""
}
