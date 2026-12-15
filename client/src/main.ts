import "./style.css";
import { ApiError, api, socketUrl, type Me } from "./api";
import { parseServerMessage, type ChatMessage, type ClientMessage, type Room } from "./protocol";
import { ReconnectingSocket, type Status } from "./socket";

const app = document.getElementById("app") as HTMLElement;

type Props<T> = Partial<T> & { class?: string } & { [K in `aria-${string}`]?: string };

/** Tiny element helper. Only textContent is ever set from data, so message text cannot inject HTML. aria-* become real attributes. */
function h<K extends keyof HTMLElementTagNameMap>(tag: K, props: Props<HTMLElementTagNameMap[K]> = {}, ...kids: (Node | string)[]): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  for (const [key, value] of Object.entries(props)) {
    if (value === undefined) continue;
    if (key === "class") el.className = String(value);
    else if (key.startsWith("aria-")) el.setAttribute(key, String(value));
    else (el as unknown as Record<string, unknown>)[key] = value;
  }
  el.append(...kids);
  return el;
}

const STATUS_TEXT: Record<Status, string> = { connecting: "Connecting…", open: "Connected", reconnecting: "Connection lost. Reconnecting…", closed: "Disconnected" };

function showAuth(): void {
  const error = h("p", { class: "error", role: "alert" });
  const name = h("input", { id: "name", autocomplete: "username", required: true, minLength: 3, maxLength: 20 });
  const password = h("input", { id: "password", type: "password", autocomplete: "current-password", required: true, minLength: 8, maxLength: 72 });
  const submit = async (kind: "login" | "register") => {
    error.textContent = "";
    try {
      const me = await api[kind](name.value.trim(), password.value);
      void showChat(me);
    } catch (e) {
      error.textContent = e instanceof ApiError ? e.message : "Could not reach the server.";
    }
  };
  const form = h("form", { class: "card" },
    h("h1", {}, "Messenger"),
    h("label", { htmlFor: "name" }, "Name"), name,
    h("label", { htmlFor: "password" }, "Password"), password,
    error,
    h("div", { class: "row" },
      h("button", { type: "submit" }, "Sign in"),
      h("button", { type: "button", class: "secondary", onclick: () => form.reportValidity() && void submit("register") }, "Create account")),
    h("p", { class: "hint" }, "Names: 3 to 20 letters, digits or underscores. Passwords: at least 8 characters."),
  );
  form.addEventListener("submit", (e) => { e.preventDefault(); void submit("login"); });
  app.replaceChildren(h("main", {}, form));
  name.focus();
}

async function showChat(me: Me): Promise<void> {
  let rooms: Room[] = await api.rooms();
  let current = 0;
  const typingTimers = new Map<string, ReturnType<typeof setTimeout>>();
  let lastTypingSent = 0;

  const status = h("p", { class: "status", role: "status" }, STATUS_TEXT.connecting);
  const roomList = h("ul", { class: "rooms", "aria-label": "Rooms" });
  const people = h("p", { class: "people" }, "");
  const log = h("ol", { class: "log", role: "log", "aria-live": "polite", "aria-label": "Messages" });
  const typing = h("p", { class: "typing", "aria-live": "polite" });
  const input = h("input", { id: "body", autocomplete: "off", maxLength: 2000, placeholder: "Write a message", "aria-label": "Message" });
  const send = h("button", { type: "submit" }, "Send");
  const form = h("form", { class: "compose" }, input, send);
  const newRoom = h("button", { type: "button", class: "secondary", onclick: async () => {
    const name = prompt("Room name (2 to 30 characters)");
    if (!name) return;
    try { rooms = [...rooms, await api.createRoom(name)]; renderRooms(); } catch (e) { alert(e instanceof ApiError ? e.message : "Could not create the room."); }
  } }, "New room");

  const addMessage = (m: Partial<ChatMessage>) => {
    const mine = m.user === me.name;
    const time = m.ts ? new Date(m.ts).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
    log.append(h("li", { class: mine ? "msg mine" : "msg" }, h("span", { class: "who" }, `${m.user ?? "?"} `), h("time", { dateTime: m.ts ?? "" }, time), h("p", {}, m.body ?? "")));
    log.lastElementChild?.scrollIntoView({ block: "end" });
  };

  const sock = new ReconnectingSocket({
    url: socketUrl(),
    onStatus: (s) => {
      status.textContent = STATUS_TEXT[s];
      status.dataset.state = s;
      send.disabled = s !== "open";
      if (s === "open" && current) post({ type: "join", room: current }); // after a reconnect: rejoin and replay history
    },
    onMessage: (raw) => {
      const m = parseServerMessage(raw);
      if (!m || (m.type !== "error" && m.room !== undefined && m.room !== current)) return;
      switch (m.type) {
        case "history": log.replaceChildren(); (m.messages ?? []).forEach(addMessage); break;
        case "message": addMessage(m); typing.textContent = ""; break;
        case "presence": people.textContent = `In this room: ${(m.users ?? []).join(", ")}`; break;
        case "typing": typing.textContent = `${m.user} is typing…`; clearTimeout(typingTimers.get(m.user)); typingTimers.set(m.user, setTimeout(() => (typing.textContent = ""), 2500)); break;
        case "error": status.textContent = m.message; break;
      }
    },
  });
  const post = (m: ClientMessage) => sock.send(JSON.stringify(m));

  const join = (id: number) => { current = id; log.replaceChildren(); people.textContent = ""; post({ type: "join", room: id }); renderRooms(); input.focus(); };
  function renderRooms() {
    roomList.replaceChildren(...rooms.map((r) => h("li", {}, h("button", { type: "button", class: r.id === current ? "room current" : "room", "aria-current": r.id === current ? "true" : "false", onclick: () => join(r.id) }, `# ${r.name}`))));
  }

  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const body = input.value.trim();
    if (!body || !current) return;
    if (post({ type: "message", room: current, body })) input.value = "";
  });
  input.addEventListener("input", () => {
    if (current && Date.now() - lastTypingSent > 1500) { lastTypingSent = Date.now(); post({ type: "typing", room: current }); }
  });

  const logout = h("button", { type: "button", class: "secondary", onclick: async () => { sock.close(); await api.logout(); showAuth(); } }, `Sign out ${me.name}`);
  app.replaceChildren(h("div", { class: "chat" },
    h("header", {}, h("h1", {}, "Messenger"), status, logout),
    h("nav", { "aria-label": "Rooms" }, roomList, newRoom),
    h("section", { class: "room-view" }, people, log, typing, form)));
  renderRooms();
  sock.connect();
  if (rooms[0]) join(rooms[0].id);
}

api.me().then(showChat, showAuth);
