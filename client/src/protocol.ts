/** Messages the browser sends over the WebSocket. */
export type ClientMessage =
  | { type: "join"; room: number }
  | { type: "leave" }
  | { type: "message"; room: number; body: string }
  | { type: "typing"; room: number };

export interface ChatMessage {
  id: number;
  room: number;
  user: string;
  body: string;
  ts: string;
}

/** Messages the server sends back. */
export type ServerMessage =
  | { type: "history"; room: number; messages?: ChatMessage[] }
  | ({ type: "message" } & Partial<ChatMessage>)
  | { type: "presence"; room: number; users?: string[] }
  | { type: "typing"; room: number; user: string }
  | { type: "error"; code: string; message: string };

export interface Room {
  id: number;
  name: string;
}

/** Parses a server frame; returns null for anything that is not a known message. */
export function parseServerMessage(raw: unknown): ServerMessage | null {
  if (typeof raw !== "string") return null;
  try {
    const v = JSON.parse(raw) as { type?: unknown };
    return typeof v === "object" && v !== null && typeof v.type === "string" ? (v as ServerMessage) : null;
  } catch {
    return null;
  }
}
