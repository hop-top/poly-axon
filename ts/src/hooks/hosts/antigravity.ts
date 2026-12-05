import { loadCapabilities, level, hostEvent as capHostEvent, type Capabilities } from "../../capabilities";
import type { Event } from "../../events";
import { UnsupportedActionError, UnsupportedEventError, SchemaError } from "../../errors";
import type { Codec } from "../codec";
import type { Input } from "../input";
import type { Decision } from "../decision";

// Antigravity (agy) codec. Mirrors hooks/hosts/antigravity/codec.go.
// Envelopes were captured from agy 1.5.23; decision shapes follow
// antigravity.google/docs/hooks. agy ignores a hook's exit status, so every
// action exits 0 and the decision travels in JSON only.

const EXTRA_TOOL_CALL_ID = "toolCallId";

class AntigravityCodec implements Codec {
  private readonly caps: Capabilities;
  private readonly hostToCanonical: Map<string, Event>;

  constructor() {
    this.caps = loadCapabilities("antigravity");
    this.hostToCanonical = decodeMap(this.caps);
  }

  host(): string {
    return "antigravity";
  }

  capabilities(): Capabilities {
    return this.caps;
  }

  encodeInput(input: Input): unknown {
    requireNativeOrClose(this.caps, input.event);
    const hostEventName = capHostEvent(this.caps, input.event);
    if (hostEventName === undefined) {
      throw new UnsupportedEventError("antigravity", input.event);
    }
    const out: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(input.extra ?? {})) {
      if (k !== EXTRA_TOOL_CALL_ID && k !== "session_id") out[k] = v;
    }
    out.hookEventName = hostEventName;
    out.conversationId = input.sessionId;
    out.cwd = input.cwd;
    if (!("workspacePaths" in out)) out.workspacePaths = [input.cwd];
    switch (input.event) {
      case "PreToolUse":
      case "PostToolUse": {
        const id = input.extra?.[EXTRA_TOOL_CALL_ID];
        out.toolCall = {
          id: typeof id === "string" ? id : "",
          name: input.toolName,
          args: input.toolInput ?? {},
        };
        if (input.event === "PostToolUse" && typeof input.toolResponse?.result === "string") {
          out.result = input.toolResponse.result;
        }
        break;
      }
      case "UserPromptSubmit":
        out.lastUserInput = input.prompt;
        if (!("invocationNum" in out)) out.invocationNum = 0;
        break;
      case "Stop":
        if (!("fullyIdle" in out)) out.fullyIdle = true;
        break;
      default:
        break;
    }
    return out;
  }

  decodeInput(raw: unknown): Input {
    const m = asRecord(raw, "antigravity input");
    const hostEventName = m.hookEventName;
    if (typeof hostEventName !== "string" || hostEventName === "") {
      throw new SchemaError("antigravity input: missing hookEventName");
    }
    const event = this.hostToCanonical.get(hostEventName);
    if (event === undefined) {
      throw new UnsupportedEventError("antigravity", hostEventName);
    }
    const extra: Record<string, unknown> = {};
    const input: Input = {
      event,
      sessionId: typeof m.conversationId === "string" ? m.conversationId : "",
      cwd: typeof m.cwd === "string" ? m.cwd : "",
      extra,
    };
    if (isRecord(m.toolCall)) {
      if (typeof m.toolCall.name === "string") input.toolName = m.toolCall.name;
      if (isRecord(m.toolCall.args)) input.toolInput = m.toolCall.args;
      if (typeof m.toolCall.id === "string") extra[EXTRA_TOOL_CALL_ID] = m.toolCall.id;
    }
    if (typeof m.result === "string") input.toolResponse = { result: m.result };
    if (event === "UserPromptSubmit" && typeof m.lastUserInput === "string") input.prompt = m.lastUserInput;
    for (const [k, v] of Object.entries(m)) {
      switch (k) {
        case "hookEventName":
        case "conversationId":
        case "cwd":
        case "toolCall":
        case "result":
          break;
        case "lastUserInput":
          if (event !== "UserPromptSubmit") extra[k] = v;
          break;
        default:
          extra[k] = v;
      }
    }
    return input;
  }

  encodeDecision(d: Decision): { stdout: unknown; exit: number } {
    this.checkEvent(d.event);
    const ev: Event = d.event === undefined || d.event === "" ? "PreToolUse" : d.event;
    return { stdout: shape(ev, d), exit: 0 };
  }

  // Empty stdout or an unrecognized shape is allow: the exit code is no
  // signal because agy ignores it.
  decodeDecision(stdout: unknown, _exit: number): Decision {
    if (isEmptyStdout(stdout)) return { action: "allow" };
    return decodeShape(asRecord(stdout, "antigravity decision"));
  }

  private checkEvent(ev: Event | undefined): void {
    if (ev === undefined || ev === "") return;
    const { level: lvl, ok } = level(this.caps, ev);
    if (!ok || (lvl !== "native" && lvl !== "close")) {
      throw new UnsupportedEventError("antigravity", ev);
    }
  }
}

function shape(ev: Event, d: Decision): Record<string, unknown> {
  switch (ev) {
    case "PreToolUse":
      switch (d.action) {
        case "allow":
          return { decision: "allow" };
        case "warn": {
          const out: Record<string, unknown> = { decision: "allow" };
          if (d.message) out.reason = d.message;
          return out;
        }
        case "rewrite":
          return { decision: "allow", overwrite: d.rewrite };
        case "block":
          return { decision: "deny", reason: d.message ?? "" };
      }
      break;
    case "Stop":
      if (d.action === "allow") return { decision: "allow" };
      if (d.action === "block") {
        const out: Record<string, unknown> = { decision: "continue" };
        if (d.message) out.reason = d.message;
        return out;
      }
      break;
    case "UserPromptSubmit":
      if (d.action === "allow") return {};
      if (d.action === "warn") return systemMessage(d.message ?? "");
      if (d.action === "block") {
        return {
          injectSteps: [{ errorMessage: { userMessage: d.message ?? "" } }],
          terminationBehavior: "terminate",
        };
      }
      break;
    case "SessionStart":
      if (d.action === "allow") return {};
      if (d.action === "warn") return systemMessage(d.message ?? "");
      break;
    case "PostToolUse":
      if (d.action === "allow") return {};
      break;
    default:
      break;
  }
  throw new UnsupportedActionError(`antigravity ${ev} cannot express action ${String(d.action)}`);
}

function systemMessage(msg: string): Record<string, unknown> {
  return { injectSteps: [{ systemMessage: { systemMessage: msg } }] };
}

function decodeShape(m: Record<string, unknown>): Decision {
  const d: Decision = { action: "allow" };
  d.message = typeof m.reason === "string" ? m.reason : "";
  const s = typeof m.decision === "string" ? m.decision : "";
  switch (s) {
    case "deny":
    case "deny_unless_prior_grant":
    case "continue":
      d.action = "block";
      break;
    case "ask":
    case "force_ask":
      d.action = "warn";
      d.metadata = { decision: s };
      break;
    case "allow":
    case "auto_approve":
      // allow with a reason only serves to warn
      if (d.message) d.action = "warn";
      break;
    default:
      break;
  }
  if ("overwrite" in m) {
    d.action = "rewrite";
    d.rewrite = m.overwrite;
  }
  const { msg, kind } = stepMessage(m.injectSteps);
  if (m.terminationBehavior === "terminate") {
    d.action = "block";
  } else if (kind !== "" && d.action === "allow") {
    d.action = "warn";
  }
  if (msg !== "" && !d.message) d.message = msg;
  return d;
}

function stepMessage(v: unknown): { msg: string; kind: string } {
  if (!Array.isArray(v)) return { msg: "", kind: "" };
  for (const step of v) {
    if (!isRecord(step)) continue;
    for (const kind of ["errorMessage", "systemMessage", "userMessage"]) {
      if (!(kind in step)) continue;
      const val = step[kind];
      if (typeof val === "string") return { msg: val, kind };
      if (isRecord(val)) {
        const key = kind === "errorMessage" ? "userMessage" : kind;
        const t = val[key];
        return { msg: typeof t === "string" ? t : "", kind };
      }
    }
  }
  return { msg: "", kind: "" };
}

function requireNativeOrClose(caps: Capabilities, event: Event): void {
  const { level: lvl, ok } = level(caps, event);
  if (!ok || (lvl !== "native" && lvl !== "close")) {
    throw new UnsupportedEventError("antigravity", event);
  }
}

function decodeMap(caps: Capabilities): Map<string, Event> {
  const m = new Map<string, Event>();
  for (const p of caps.native) {
    if (m.has(p.hostEvent)) {
      throw new SchemaError(`${caps.host}: host event ${p.hostEvent} maps to both ${m.get(p.hostEvent)} and ${p.event} under native`);
    }
    m.set(p.hostEvent, p.event);
  }
  const seenClose = new Map<string, Event>();
  for (const p of caps.close ?? []) {
    if (seenClose.has(p.hostEvent)) {
      throw new SchemaError(`${caps.host}: host event ${p.hostEvent} maps to both ${seenClose.get(p.hostEvent)} and ${p.event} under close`);
    }
    seenClose.set(p.hostEvent, p.event);
    if (m.has(p.hostEvent)) continue;
    m.set(p.hostEvent, p.event);
  }
  return m;
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function asRecord(v: unknown, what: string): Record<string, unknown> {
  if (!isRecord(v)) throw new SchemaError(`${what}: expected a JSON object`);
  return v;
}

function isEmptyStdout(stdout: unknown): boolean {
  if (stdout === undefined || stdout === null || stdout === "") return true;
  if (typeof stdout === "string") return stdout.trim() === "";
  return false;
}

export function makeCodec(): Codec {
  return new AntigravityCodec();
}
