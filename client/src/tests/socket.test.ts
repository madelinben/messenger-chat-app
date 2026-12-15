import { describe, expect, it, vi } from "vitest";
import { parseServerMessage } from "../protocol";
import { ReconnectingSocket, backoffMs, type Status } from "../socket";

/** Just enough of a WebSocket for the tests. */
class FakeWs {
  static instances: FakeWs[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onclose: (() => void) | null = null;
  onmessage: ((e: { data: unknown }) => void) | null = null;
  sent: string[] = [];
  constructor(readonly url: string) { FakeWs.instances.push(this); }
  send(s: string) { this.sent.push(s); }
  close() { this.readyState = 3; this.onclose?.(); }
  open() { this.readyState = 1; this.onopen?.(); }
  drop() { this.readyState = 3; this.onclose?.(); }
}
// The class under test reads WebSocket.OPEN.
(globalThis as unknown as { WebSocket: unknown }).WebSocket = Object.assign(FakeWs, { OPEN: 1 });

function setup() {
  FakeWs.instances = [];
  const statuses: Status[] = [];
  const messages: unknown[] = [];
  const timers: { fn: () => void; ms: number }[] = [];
  const sock = new ReconnectingSocket({
    url: "ws://x/ws",
    onStatus: (s) => statuses.push(s),
    onMessage: (d) => messages.push(d),
    create: (u) => new FakeWs(u) as unknown as WebSocket,
    setTimer: (fn, ms) => (timers.push({ fn, ms }), timers.length),
    clearTimer: vi.fn(),
  });
  return { sock, statuses, messages, timers };
}

describe("backoff", () => {
  it("doubles from 1 s and stops at 15 s", () => {
    expect([0, 1, 2, 3, 4, 5].map(backoffMs)).toEqual([1000, 2000, 4000, 8000, 15000, 15000]);
  });
});

describe("ReconnectingSocket", () => {
  it("reports connecting, then open, and passes messages through", () => {
    const { sock, statuses, messages } = setup();
    sock.connect();
    FakeWs.instances[0]!.open();
    FakeWs.instances[0]!.onmessage?.({ data: "hi" });
    expect(statuses).toEqual(["connecting", "open"]);
    expect(messages).toEqual(["hi"]);
  });

  it("only sends while connected", () => {
    const { sock } = setup();
    sock.connect();
    expect(sock.send("early")).toBe(false);
    FakeWs.instances[0]!.open();
    expect(sock.send("later")).toBe(true);
    expect(FakeWs.instances[0]!.sent).toEqual(["later"]);
  });

  it("reconnects after a drop with growing waits, and resets after success", () => {
    const { sock, statuses, timers } = setup();
    sock.connect();
    FakeWs.instances[0]!.drop();
    expect(timers.map((t) => t.ms)).toEqual([1000]);
    timers[0]!.fn(); // second socket tries and fails too
    FakeWs.instances[1]!.drop();
    expect(timers.map((t) => t.ms)).toEqual([1000, 2000]);
    timers[1]!.fn();
    FakeWs.instances[2]!.open(); // success resets the counter
    FakeWs.instances[2]!.drop();
    expect(timers.at(-1)!.ms).toBe(1000);
    expect(statuses).toContain("reconnecting");
  });

  it("does not reconnect after close()", () => {
    const { sock, statuses, timers } = setup();
    sock.connect();
    FakeWs.instances[0]!.open();
    sock.close();
    expect(timers).toHaveLength(0);
    expect(statuses.at(-1)).toBe("closed");
  });
});

describe("parseServerMessage", () => {
  it("accepts typed JSON and rejects everything else", () => {
    expect(parseServerMessage('{"type":"presence","room":1,"users":["a"]}')).toMatchObject({ type: "presence" });
    expect(parseServerMessage("not json")).toBeNull();
    expect(parseServerMessage('{"no":"type"}')).toBeNull();
    expect(parseServerMessage(42)).toBeNull();
  });
});
