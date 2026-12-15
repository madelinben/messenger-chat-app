import type { Room } from "./protocol";

export interface Me {
  id: number;
  name: string;
}

/** Error from the server with its machine code and a message that is safe to show. */
export class ApiError extends Error {
  constructor(
    readonly code: string,
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

async function call<T>(path: string, init?: RequestInit & { json?: unknown }): Promise<T> {
  const res = await fetch(path, {
    ...init,
    credentials: "same-origin",
    headers: init?.json === undefined ? init?.headers : { "Content-Type": "application/json", ...init?.headers },
    body: init?.json === undefined ? init?.body : JSON.stringify(init.json),
  });
  const body = (await res.json().catch(() => ({}))) as { error?: string; message?: string };
  if (!res.ok) throw new ApiError(body.error ?? "error", body.message ?? "Something went wrong.", res.status);
  return body as T;
}

export const api = {
  me: () => call<Me>("/api/me"),
  register: (name: string, password: string) => call<Me>("/api/register", { method: "POST", json: { name, password } }),
  login: (name: string, password: string) => call<Me>("/api/login", { method: "POST", json: { name, password } }),
  logout: () => call<{ ok: boolean }>("/api/logout", { method: "POST" }),
  rooms: () => call<{ rooms: Room[] }>("/api/rooms").then((r) => r.rooms),
  createRoom: (name: string) => call<Room>("/api/rooms", { method: "POST", json: { name } }),
};

export const socketUrl = (): string => `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws`;
