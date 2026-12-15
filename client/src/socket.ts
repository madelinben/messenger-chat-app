export type Status = "connecting" | "open" | "reconnecting" | "closed";

interface Options {
  url: string;
  onMessage: (data: unknown) => void;
  onStatus: (status: Status) => void;
  /** Injectable for tests. */
  create?: (url: string) => WebSocket;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (id: unknown) => void;
}

/** Wait before reconnect attempt n (0, 1, 2, ...): 1 s, 2 s, 4 s ... capped at 15 s. */
export const backoffMs = (attempt: number): number => Math.min(1000 * 2 ** attempt, 15_000);

/** A WebSocket that reconnects by itself with growing waits, and tells the app its status. */
export class ReconnectingSocket {
  private ws: WebSocket | null = null;
  private attempt = 0;
  private timer: unknown = null;
  private stopped = false;
  private readonly create: (url: string) => WebSocket;
  private readonly setTimer: (fn: () => void, ms: number) => unknown;
  private readonly clearTimer: (id: unknown) => void;

  constructor(private readonly opts: Options) {
    this.create = opts.create ?? ((u) => new WebSocket(u));
    this.setTimer = opts.setTimer ?? ((fn, ms) => setTimeout(fn, ms));
    this.clearTimer = opts.clearTimer ?? ((id) => clearTimeout(id as ReturnType<typeof setTimeout>));
  }

  connect(): void {
    this.stopped = false;
    this.opts.onStatus(this.attempt === 0 ? "connecting" : "reconnecting");
    const ws = this.create(this.opts.url);
    this.ws = ws;
    ws.onopen = () => {
      this.attempt = 0;
      this.opts.onStatus("open");
    };
    ws.onmessage = (e) => this.opts.onMessage(e.data);
    ws.onclose = () => {
      if (this.ws !== ws) return;
      this.ws = null;
      if (this.stopped) return this.opts.onStatus("closed");
      this.opts.onStatus("reconnecting");
      this.timer = this.setTimer(() => this.connect(), backoffMs(this.attempt++));
    };
  }

  /** Sends when connected; returns false (and sends nothing) otherwise. */
  send(data: string): boolean {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(data);
      return true;
    }
    return false;
  }

  close(): void {
    this.stopped = true;
    if (this.timer !== null) this.clearTimer(this.timer);
    this.ws?.close();
    if (!this.ws) this.opts.onStatus("closed");
  }
}
