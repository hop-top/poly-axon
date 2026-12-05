import { describe, expect, it } from "vitest";
import { UnsupportedActionError, UnsupportedEventError } from "../../src/index";
import { codecFor } from "../../src/hooks";
import "../../src/hooks/hosts/all";
import { fixture } from "./testutil";

// Matches hooks/hosts/antigravity/codec.go and codec_test.go. Fixtures are
// envelopes captured from agy 1.5.23.

const codec = () => {
  const c = codecFor("antigravity");
  if (!c) throw new Error("antigravity codec not registered");
  return c;
};

describe("antigravity codec", () => {
  it("host() returns the canonical name", () => {
    expect(codec().host()).toBe("antigravity");
  });

  it("decodes the captured PreToolUse envelope into canonical fields", () => {
    const input = codec().decodeInput(fixture("antigravity", "PreToolUse.input.json"));
    expect(input.event).toBe("PreToolUse");
    expect(input.toolName).toBe("read_file");
    expect(input.toolInput).toEqual({ Path: "/tmp/axon/a.txt" });
    expect(input.sessionId).toBe("00000000-0000-4000-8000-000000000000");
  });

  it("PostToolUse carries result in toolResponse", () => {
    const input = codec().decodeInput(fixture("antigravity", "PostToolUse.input.json"));
    expect(input.toolResponse).toEqual({ result: "Showing lines 1-1 of 1\n1: hello" });
  });

  it("PreInvocation decodes to UserPromptSubmit with the prompt from lastUserInput", () => {
    const input = codec().decodeInput(fixture("antigravity", "UserPromptSubmit.input.json"));
    expect(input.event).toBe("UserPromptSubmit");
    expect(input.prompt).toBe("Read the file a.txt and tell me its contents in one word.");
  });

  it("extra cannot clobber the discriminator or session id", () => {
    const out = codec().encodeInput({
      event: "PreToolUse",
      sessionId: "real",
      cwd: "/w",
      extra: { hookEventName: "Bogus", conversationId: "fake", session_id: "fake" },
    }) as Record<string, unknown>;
    expect(out.hookEventName).toBe("PreToolUse");
    expect(out.conversationId).toBe("real");
    expect(out.session_id).toBeUndefined();
  });

  it("encodeInput rejects events agy does not raise", () => {
    expect(() => codec().encodeInput({ event: "SessionEnd", sessionId: "s", cwd: "/" })).toThrow(UnsupportedEventError);
  });

  it("decodeInput rejects PostInvocation (no canonical mapping)", () => {
    expect(() => codec().decodeInput({ hookEventName: "PostInvocation" })).toThrow(UnsupportedEventError);
  });

  it("encodes decision shapes by event and always exits 0", () => {
    const c = codec();
    const cases: [Parameters<typeof c.encodeDecision>[0], unknown][] = [
      [{ action: "allow" }, { decision: "allow" }],
      [{ action: "block", message: "no" }, { decision: "deny", reason: "no" }],
      [{ action: "warn", message: "careful" }, { decision: "allow", reason: "careful" }],
      [{ action: "rewrite", rewrite: { CommandLine: "ls" } }, { decision: "allow", overwrite: { CommandLine: "ls" } }],
      [{ event: "Stop", action: "block", message: "more" }, { decision: "continue", reason: "more" }],
      [{ event: "Stop", action: "allow" }, { decision: "allow" }],
      [
        { event: "UserPromptSubmit", action: "block", message: "nope" },
        { injectSteps: [{ errorMessage: { userMessage: "nope" } }], terminationBehavior: "terminate" },
      ],
      [{ event: "SessionStart", action: "allow" }, {}],
      [{ event: "PostToolUse", action: "allow" }, {}],
    ];
    for (const [d, want] of cases) {
      const r = c.encodeDecision(d);
      expect(r.stdout).toEqual(want);
      expect(r.exit).toBe(0);
    }
  });

  it("refuses actions an event cannot express", () => {
    expect(() => codec().encodeDecision({ event: "PostToolUse", action: "block" })).toThrow(UnsupportedActionError);
    expect(() => codec().encodeDecision({ event: "Stop", action: "rewrite" })).toThrow(UnsupportedActionError);
    expect(() => codec().encodeDecision({ action: "bogus" as never })).toThrow(UnsupportedActionError);
    expect(() => codec().encodeDecision({ event: "SessionEnd", action: "allow" })).toThrow(UnsupportedEventError);
  });

  it("decodes decision shapes", () => {
    const c = codec();
    expect(c.decodeDecision({ decision: "deny", reason: "r" }, 0)).toMatchObject({ action: "block", message: "r" });
    expect(c.decodeDecision({ decision: "auto_approve" }, 0).action).toBe("allow");
    expect(c.decodeDecision({ decision: "allow", reason: "w" }, 0).action).toBe("warn");
    expect(c.decodeDecision({ decision: "continue" }, 0).action).toBe("block");
    expect(c.decodeDecision({ decision: "allow", overwrite: { a: 1 } }, 0).action).toBe("rewrite");
    expect(c.decodeDecision({ decision: "ask" }, 0).action).toBe("warn");
    expect(
      c.decodeDecision({ injectSteps: [{ errorMessage: { userMessage: "m" } }], terminationBehavior: "terminate" }, 0),
    ).toMatchObject({ action: "block", message: "m" });
    expect(c.decodeDecision({}, 0).action).toBe("allow");
  });

  it("exit status carries no decision: agy ignores it", () => {
    expect(codec().decodeDecision("", 2).action).toBe("allow");
  });
});
