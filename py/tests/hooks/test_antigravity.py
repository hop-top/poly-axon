"""Matches hooks/hosts/antigravity/codec_test.go. Fixtures are envelopes
captured from agy 1.5.23.
"""

from __future__ import annotations

import pytest

from axon import UnsupportedActionError, UnsupportedEventError
from axon.hooks import Decision, Input, codec_for
from axon.hooks.hosts import all as _all  # noqa: F401

from .testutil import fixture


def _codec():
    c = codec_for("antigravity")
    assert c is not None, "antigravity codec not registered"
    return c


class TestAntigravityCodec:
    def test_host_returns_the_canonical_name(self) -> None:
        assert _codec().host() == "antigravity"

    def test_decodes_the_captured_pretooluse_envelope(self) -> None:
        inp = _codec().decode_input(fixture("antigravity", "PreToolUse.input.json"))
        assert inp.event == "PreToolUse"
        assert inp.tool_name == "read_file"
        assert inp.tool_input == {"Path": "/tmp/axon/a.txt"}
        assert inp.session_id == "00000000-0000-4000-8000-000000000000"

    def test_posttooluse_carries_result(self) -> None:
        inp = _codec().decode_input(fixture("antigravity", "PostToolUse.input.json"))
        assert inp.tool_response == {"result": "Showing lines 1-1 of 1\n1: hello"}

    def test_preinvocation_is_user_prompt_submit(self) -> None:
        inp = _codec().decode_input(fixture("antigravity", "UserPromptSubmit.input.json"))
        assert inp.event == "UserPromptSubmit"
        assert inp.prompt == "Read the file a.txt and tell me its contents in one word."

    def test_extra_cannot_clobber_discriminator_or_session_id(self) -> None:
        out = _codec().encode_input(
            Input(
                event="PreToolUse",
                session_id="real",
                cwd="/w",
                extra={"hookEventName": "Bogus", "conversationId": "fake", "session_id": "fake"},
            )
        )
        assert out["hookEventName"] == "PreToolUse"
        assert out["conversationId"] == "real"
        assert "session_id" not in out

    def test_encode_input_rejects_events_agy_does_not_raise(self) -> None:
        with pytest.raises(UnsupportedEventError):
            _codec().encode_input(Input(event="SessionEnd"))

    def test_decode_input_rejects_post_invocation(self) -> None:
        with pytest.raises(UnsupportedEventError):
            _codec().decode_input({"hookEventName": "PostInvocation"})

    @pytest.mark.parametrize(
        "decision,want",
        [
            (Decision(action="allow"), {"decision": "allow"}),
            (Decision(action="block", message="no"), {"decision": "deny", "reason": "no"}),
            (Decision(action="warn", message="careful"), {"decision": "allow", "reason": "careful"}),
            (
                Decision(action="rewrite", rewrite={"CommandLine": "ls"}),
                {"decision": "allow", "overwrite": {"CommandLine": "ls"}},
            ),
            (Decision(event="Stop", action="block", message="more"), {"decision": "continue", "reason": "more"}),
            (Decision(event="Stop", action="allow"), {"decision": "allow"}),
            (
                Decision(event="UserPromptSubmit", action="block", message="nope"),
                {"injectSteps": [{"errorMessage": {"userMessage": "nope"}}], "terminationBehavior": "terminate"},
            ),
            (Decision(event="SessionStart", action="allow"), {}),
            (Decision(event="PostToolUse", action="allow"), {}),
        ],
    )
    def test_encode_decision_shapes_exit_zero(self, decision, want) -> None:
        stdout, code = _codec().encode_decision(decision)
        assert stdout == want
        assert code == 0

    def test_refuses_actions_an_event_cannot_express(self) -> None:
        with pytest.raises(UnsupportedActionError):
            _codec().encode_decision(Decision(event="PostToolUse", action="block"))
        with pytest.raises(UnsupportedActionError):
            _codec().encode_decision(Decision(event="Stop", action="rewrite"))
        with pytest.raises(UnsupportedActionError):
            _codec().encode_decision(Decision(action="bogus"))  # type: ignore[arg-type]
        with pytest.raises(UnsupportedEventError):
            _codec().encode_decision(Decision(event="SessionEnd", action="allow"))

    def test_decode_decision_shapes(self) -> None:
        c = _codec()
        d = c.decode_decision({"decision": "deny", "reason": "r"}, 0)
        assert (d.action, d.message) == ("block", "r")
        assert c.decode_decision({"decision": "auto_approve"}, 0).action == "allow"
        assert c.decode_decision({"decision": "allow", "reason": "w"}, 0).action == "warn"
        assert c.decode_decision({"decision": "continue"}, 0).action == "block"
        assert c.decode_decision({"decision": "allow", "overwrite": {"a": 1}}, 0).action == "rewrite"
        assert c.decode_decision({"decision": "ask"}, 0).action == "warn"
        d = c.decode_decision(
            {"injectSteps": [{"errorMessage": {"userMessage": "m"}}], "terminationBehavior": "terminate"}, 0
        )
        assert (d.action, d.message) == ("block", "m")
        assert c.decode_decision({}, 0).action == "allow"

    def test_exit_status_carries_no_decision(self) -> None:
        assert _codec().decode_decision("", 2).action == "allow"
