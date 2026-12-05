"""The Antigravity (agy) codec. Mirrors hooks/hosts/antigravity/codec.go
and ts/src/hooks/hosts/antigravity.ts. Envelopes were captured from agy
1.5.23; decision shapes follow antigravity.google/docs/hooks. agy ignores a
hook's exit status, so every action exits 0 and the decision travels in
JSON only.
"""

from __future__ import annotations

from axon.capabilities import Capabilities, host_event as cap_host_event, level, load_capabilities
from axon.errors import SchemaError, UnsupportedActionError, UnsupportedEventError
from axon.hooks.decision import Decision
from axon.hooks.input import Input

_EXTRA_TOOL_CALL_ID = "toolCallId"
_CONSUMED_INPUT_KEYS = {"hookEventName", "conversationId", "cwd", "toolCall", "result"}


class AntigravityCodec:
    def __init__(self) -> None:
        self._caps = load_capabilities("antigravity")
        self._host_to_canonical = _decode_map(self._caps)

    def host(self) -> str:
        return "antigravity"

    def capabilities(self) -> Capabilities:
        return self._caps

    def encode_input(self, inp: Input) -> dict:
        _require_native_or_close(self._caps, inp.event)
        host_event_name = cap_host_event(self._caps, inp.event)
        if host_event_name is None:
            raise UnsupportedEventError("antigravity", inp.event)

        out: dict = {k: v for k, v in (inp.extra or {}).items() if k not in (_EXTRA_TOOL_CALL_ID, "session_id")}
        out["hookEventName"] = host_event_name
        out["conversationId"] = inp.session_id
        out["cwd"] = inp.cwd
        out.setdefault("workspacePaths", [inp.cwd])
        if inp.event in ("PreToolUse", "PostToolUse"):
            tool_id = (inp.extra or {}).get(_EXTRA_TOOL_CALL_ID)
            out["toolCall"] = {
                "id": tool_id if isinstance(tool_id, str) else "",
                "name": inp.tool_name,
                "args": inp.tool_input if inp.tool_input is not None else {},
            }
            if inp.event == "PostToolUse" and isinstance((inp.tool_response or {}).get("result"), str):
                out["result"] = inp.tool_response["result"]
        elif inp.event == "UserPromptSubmit":
            out["lastUserInput"] = inp.prompt
            out.setdefault("invocationNum", 0)
        elif inp.event == "Stop":
            out.setdefault("fullyIdle", True)
        return out

    def decode_input(self, raw: dict) -> Input:
        m = _as_dict(raw, "antigravity input")
        host_event_name = m.get("hookEventName")
        if not isinstance(host_event_name, str) or host_event_name == "":
            raise SchemaError("antigravity input: missing hookEventName")
        event = self._host_to_canonical.get(host_event_name)
        if event is None:
            raise UnsupportedEventError("antigravity", host_event_name)

        extra: dict = {}
        inp = Input(
            event=event,
            session_id=m["conversationId"] if isinstance(m.get("conversationId"), str) else "",
            cwd=m["cwd"] if isinstance(m.get("cwd"), str) else "",
            extra=extra,
        )
        tc = m.get("toolCall")
        if isinstance(tc, dict):
            if isinstance(tc.get("name"), str):
                inp.tool_name = tc["name"]
            if isinstance(tc.get("args"), dict):
                inp.tool_input = tc["args"]
            if isinstance(tc.get("id"), str):
                extra[_EXTRA_TOOL_CALL_ID] = tc["id"]
        if isinstance(m.get("result"), str):
            inp.tool_response = {"result": m["result"]}
        if event == "UserPromptSubmit" and isinstance(m.get("lastUserInput"), str):
            inp.prompt = m["lastUserInput"]
        for k, v in m.items():
            if k in _CONSUMED_INPUT_KEYS:
                continue
            if k == "lastUserInput" and event == "UserPromptSubmit":
                continue
            extra[k] = v
        return inp

    def encode_decision(self, d: Decision) -> tuple[object, int]:
        self._check_event(d.event)
        return _shape(d.event or "PreToolUse", d), 0

    # Empty stdout or an unrecognized shape is allow: the exit code is no
    # signal because agy ignores it.
    def decode_decision(self, stdout: object, exit_code: int) -> Decision:
        if _is_empty_stdout(stdout):
            return Decision(action="allow")
        return _decode_shape(_as_dict(stdout, "antigravity decision"))

    def _check_event(self, ev: str) -> None:
        if not ev:
            return
        lvl, ok = level(self._caps, ev)
        if not ok or lvl not in ("native", "close"):
            raise UnsupportedEventError("antigravity", ev)


def _shape(ev: str, d: Decision) -> dict:
    if ev == "PreToolUse":
        if d.action == "allow":
            return {"decision": "allow"}
        if d.action == "warn":
            out: dict = {"decision": "allow"}
            if d.message:
                out["reason"] = d.message
            return out
        if d.action == "rewrite":
            return {"decision": "allow", "overwrite": d.rewrite}
        if d.action == "block":
            return {"decision": "deny", "reason": d.message or ""}
    elif ev == "Stop":
        if d.action == "allow":
            return {"decision": "allow"}
        if d.action == "block":
            out = {"decision": "continue"}
            if d.message:
                out["reason"] = d.message
            return out
    elif ev == "UserPromptSubmit":
        if d.action == "allow":
            return {}
        if d.action == "warn":
            return _system_message(d.message)
        if d.action == "block":
            return {
                "injectSteps": [{"errorMessage": {"userMessage": d.message or ""}}],
                "terminationBehavior": "terminate",
            }
    elif ev == "SessionStart":
        if d.action == "allow":
            return {}
        if d.action == "warn":
            return _system_message(d.message)
    elif ev == "PostToolUse":
        if d.action == "allow":
            return {}
    raise UnsupportedActionError(f"antigravity {ev} cannot express action {d.action!r}")


def _system_message(msg: str) -> dict:
    return {"injectSteps": [{"systemMessage": {"systemMessage": msg or ""}}]}


def _decode_shape(m: dict) -> Decision:
    d = Decision(action="allow")
    reason = m.get("reason")
    d.message = reason if isinstance(reason, str) else ""
    s = m.get("decision")
    if s in ("deny", "deny_unless_prior_grant", "continue"):
        d.action = "block"
    elif s in ("ask", "force_ask"):
        d.action = "warn"
        d.metadata = {"decision": s}
    elif s in ("allow", "auto_approve"):
        # allow with a reason only serves to warn
        if d.message:
            d.action = "warn"
    if "overwrite" in m:
        d.action = "rewrite"
        d.rewrite = m["overwrite"]
    msg, kind = _step_message(m.get("injectSteps"))
    if m.get("terminationBehavior") == "terminate":
        d.action = "block"
    elif kind and d.action == "allow":
        d.action = "warn"
    if msg and not d.message:
        d.message = msg
    return d


def _step_message(v: object) -> tuple[str, str]:
    if not isinstance(v, list):
        return "", ""
    for step in v:
        if not isinstance(step, dict):
            continue
        for kind in ("errorMessage", "systemMessage", "userMessage"):
            if kind not in step:
                continue
            val = step[kind]
            if isinstance(val, str):
                return val, kind
            if isinstance(val, dict):
                key = "userMessage" if kind == "errorMessage" else kind
                t = val.get(key)
                return (t if isinstance(t, str) else ""), kind
    return "", ""


def _require_native_or_close(caps: Capabilities, event: str) -> None:
    lvl, ok = level(caps, event)
    if not ok or lvl not in ("native", "close"):
        raise UnsupportedEventError("antigravity", event)


def _decode_map(caps: Capabilities) -> dict[str, str]:
    m: dict[str, str] = {}
    for p in caps.native:
        if p.host_event in m:
            raise SchemaError(
                f"{caps.host}: host event {p.host_event} maps to both {m[p.host_event]} and {p.event} under native"
            )
        m[p.host_event] = p.event
    seen_close: dict[str, str] = {}
    for p in caps.close or []:
        if p.host_event in seen_close:
            raise SchemaError(
                f"{caps.host}: host event {p.host_event} maps to both "
                f"{seen_close[p.host_event]} and {p.event} under close"
            )
        seen_close[p.host_event] = p.event
        if p.host_event in m:
            continue
        m[p.host_event] = p.event
    return m


def _as_dict(v: object, what: str) -> dict:
    if not isinstance(v, dict):
        raise SchemaError(f"{what}: expected a JSON object")
    return v


def _is_empty_stdout(stdout: object) -> bool:
    if stdout is None or stdout == "":
        return True
    if isinstance(stdout, str):
        return stdout.strip() == ""
    return False


def make_codec() -> AntigravityCodec:
    return AntigravityCodec()
