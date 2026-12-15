# Messenger chat app

A small, complete real-time chat: accounts, rooms, and persistent two-way WebSocket messaging. A Go server and a TypeScript browser client. It is a test bed for ideas that get reused in bigger projects, so it stays small and readable.

(Earlier versions were a Vue and Laravel app: that code is kept on the `legacy-laravel` branch.)

## What it does
- Create an account and sign in (session in an `HttpOnly` cookie).
- Rooms: a default `general` room, create more.
- Live messages to everyone in the room, who is online, a typing hint.
- Messages are saved; joining a room shows the last 50.
- The browser reconnects by itself (1 s, 2 s, 4 s ... up to 15 s), shows a banner, and replays history after reconnecting.

## Run it
```bash
# 1. server (Go 1.22+; the module asks for a newer toolchain and Go downloads it)
cd server
export JWT_SECRET="$(openssl rand -base64 32)"
go run .                       # http://localhost:8080 (API and WebSocket)

# 2. client in development (hot reload on :5173, proxies /api and /ws to :8080)
cd client && pnpm install && pnpm dev

# or: one process serving the built client
cd client && pnpm build && cd ../server && CLIENT_DIR=../client/dist JWT_SECRET=... go run .
```
Settings are environment variables: see `.env.example`.

## Tests
```bash
cd server && go test -race ./...          # API, WebSocket, store, auth, limits
cd client && pnpm test && pnpm ts-check   # reconnect logic and protocol
```
The server tests open real HTTP and WebSocket connections against an in-memory database: sign-up and login rules, delivery to several users, saved history, presence and typing, message size and rate limits, bad tokens (garbage, unsigned, wrong key), foreign origins and cross-site posts.

## How it works
```
browser ──HTTP──▶ /api/register /login /logout /me /rooms
browser ◀─WebSocket─▶ /ws   (needs the session cookie; origin checked)
```
Messages are JSON `{type, ...}`.

| Browser sends | Server sends |
|---|---|
| `{"type":"join","room":1}` | `{"type":"history","room":1,"messages":[...]}`, then `presence` to the room |
| `{"type":"message","room":1,"body":"hi"}` | `{"type":"message","id":7,"user":"alice","body":"hi","ts":"..."}` to everyone in the room |
| `{"type":"typing","room":1}` | `{"type":"typing","user":"alice"}` to the others |
| `{"type":"leave"}` | `presence` to the room |
| (any bad input) | `{"type":"error","code":"invalid_message","message":"..."}` |

Layout: `server/internal/{store,auth,hub,httpapi,ratelimit}` and `client/src/{main,socket,api,protocol}.ts`.

## Security notes
- Passwords: bcrypt. Sessions: JWT (HS256) in an `HttpOnly`, `SameSite=Lax` cookie, only HS256 accepted, issuer and expiry required.
- Login and sign-up are rate limited per address; a missing user costs the same time as a wrong password.
- WebSocket origin check; browser requests that change data from another origin are refused (CSRF); JSON content type required.
- Message text is only ever put on the page as text, never as HTML. Messages are capped at 2000 characters and frames at 8 KB; each connection is rate limited.
- Strict `Content-Security-Policy` and other headers; API responses are not cached.

## Limits (it is a demo)
One server process (the room list lives in memory; SQLite holds the data). No password reset, email or private messages. To scale out you would move presence to a shared store such as Redis and put a load balancer with sticky sessions in front. Deploy behind HTTPS and set `SECURE_COOKIE=1`.
