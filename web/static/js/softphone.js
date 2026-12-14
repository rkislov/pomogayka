import {
  UserAgent,
  Registerer,
  SessionState,
  Inviter,
  RegistererState,
} from "https://cdn.jsdelivr.net/npm/sip.js@0.21.2/+esm";

const el = {
  root: () => document.getElementById("softphone"),
  status: () => document.getElementById("sip-status"),
  dot: () => document.getElementById("sip-dot"),
  ext: () => document.getElementById("sip-extension"),
  pass: () => document.getElementById("sip-password"),
  connect: () => document.getElementById("sip-connect"),
  disconnect: () => document.getElementById("sip-disconnect"),
  auto: () => document.getElementById("sip-auto"),
  call: () => document.getElementById("sip-call"),
  caller: () => document.getElementById("sip-caller"),
  answer: () => document.getElementById("sip-answer"),
  reject: () => document.getElementById("sip-reject"),
  hangup: () => document.getElementById("sip-hangup"),
  audio: () => document.getElementById("sip-remote-audio"),
};

let cfg = null;
let userAgent = null;
let registerer = null;
let currentSession = null;
let screenPopOpened = false;

function setStatus(text, state) {
  const s = el.status();
  const d = el.dot();
  if (s) s.textContent = text;
  if (d) d.dataset.state = state || "off";
}

function extractPhone(uri) {
  if (!uri) return "";
  let raw = String(uri);
  const m = raw.match(/sip:([^@>;]+)/i);
  if (m) raw = m[1];
  raw = raw.replace(/^"/, "").replace(/"$/, "");
  return raw.trim();
}

async function screenPop(phone, callerName, callID) {
  const body = new URLSearchParams();
  if (phone) body.set("phone", phone);
  if (callerName) body.set("caller_name", callerName);
  const res = await fetch("/api/calls/screen-pop", {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body,
  });
  if (!res.ok) return;
  const data = await res.json();
  if (data.redirect) {
    const url = new URL(data.redirect, location.origin);
    if (callID) url.searchParams.set("call_id", callID);
    const dialog = document.createElement("dialog");
    dialog.className = "call-card-dialog";
    const close = document.createElement("button"); close.textContent = "Свернуть карточку"; close.className = "btn btn-secondary";
    close.onclick = () => dialog.close();
    const frame = document.createElement("iframe"); frame.src = url.pathname + url.search; frame.title = "Карточка звонка";
    dialog.append(close, frame); document.body.append(dialog); dialog.showModal();
  }
}

async function setupSession(session, direction = "inbound", context = {}) {
  const logPromise = callAPI("/api/calls", {direction, phone: context.phone || extractPhone(session.remoteIdentity?.uri?.toString()), client_id: context.clientID || "", ticket_id: context.ticketID || ""});
  session.callLogPromise = logPromise;
  let updateChain = logPromise;
  const updateLog = status => { updateChain = updateChain.then(log => callAPI(`/api/calls/${log.ID}/status`, {status}).then(() => log)); updateChain.catch(e => setStatus("Журнал: " + e.message,"err")); };
  currentSession = session;
  screenPopOpened = false;
  const remote = session.remoteIdentity;
  const phone = context.phone || extractPhone(remote?.uri?.toString?.() || remote?.friendlyName || "");
  const name = remote?.displayName || "";
  el.caller().textContent = name ? `${name} · ${phone || "без номера"}` : phone || "Входящий звонок";
  el.call().hidden = false;
  el.answer().hidden = direction !== "inbound";
  el.reject().hidden = direction !== "inbound";
  el.hangup().hidden = direction === "inbound";
  setStatus(direction === "inbound" ? "Входящий звонок" : "Исходящий вызов", "ring");

  session.stateChange.addListener((state) => {
    switch (state) {
      case SessionState.Established:
        updateLog("answered");
        el.answer().hidden = true;
        el.reject().hidden = true;
        el.hangup().hidden = false;
        setStatus("Разговор", "talk");
        try {
          const pc = session.sessionDescriptionHandler?.peerConnection;
          if (pc && el.audio()) {
            const remoteStream = new MediaStream();
            pc.getReceivers().forEach((r) => {
              if (r.track) remoteStream.addTrack(r.track);
            });
            el.audio().srcObject = remoteStream;
          }
        } catch (_) {}
        if (!screenPopOpened) {
          screenPopOpened = true;
          if (direction === "inbound") logPromise.then(log => screenPop(phone, name, log.ID)).catch(console.error);
        }
        break;
      case SessionState.Terminated:
        updateLog(session.callResult || (screenPopOpened ? "completed" : direction === "inbound" ? "missed" : "failed"));
        el.call().hidden = true;
        currentSession = null;
        setStatus(registerer ? "На линии" : "SIP выкл.", registerer ? "ok" : "off");
        break;
      default:
        break;
    }
  });
  await logPromise;
}

async function connect() {
  if (!cfg?.enabled) {
    setStatus("SIP не настроен", "off");
    return;
  }
  const extension = (el.ext().value || "").trim();
  const password = el.pass().value || "";
  if (!extension || !password) {
    setStatus("Укажите добавочный и пароль", "err");
    return;
  }

  await fetch("/api/softphone/credentials", {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      extension,
      auth_username: extension,
      password,
      display_name: cfg.display_name || "",
      auto_register: el.auto().checked ? "1" : "0",
    }),
  });

  await disconnect(true);

  const uri = UserAgent.makeURI(`sip:${extension}@${cfg.sip_domain}`);
  if (!uri) {
    setStatus("Некорректный SIP URI", "err");
    return;
  }

  const iceServers = [];
  (cfg.stun_urls || []).forEach((u) => iceServers.push({ urls: u }));
  (cfg.turn_urls || []).forEach((u) => {
    iceServers.push({
      urls: u,
      username: cfg.turn_username || undefined,
      credential: cfg.turn_password || undefined,
    });
  });

  userAgent = new UserAgent({
    uri,
    transportOptions: { server: cfg.websocket_url },
    authorizationUsername: extension,
    authorizationPassword: password,
    displayName: cfg.display_name || extension,
    sessionDescriptionHandlerFactoryOptions: {
      constraints: { audio: true, video: false },
      peerConnectionConfiguration: { iceServers },
    },
    delegate: {
      onInvite: (invitation) => {if (currentSession) {invitation.reject({statusCode:486});return;} setupSession(invitation).catch(error => {setStatus(error.message,"err");currentSession=null;el.call().hidden=true;invitation.reject();});},
    },
  });

  setStatus("Подключение…", "wait");
  await userAgent.start();
  registerer = new Registerer(userAgent);
  registerer.stateChange.addListener(state => {
    const registered = state === RegistererState.Registered;
    setStatus(registered ? "На линии" : "Линия не зарегистрирована", registered ? "ok" : "off");
    el.connect().hidden = registered; el.disconnect().hidden = !registered;
  });
  await registerer.register();
}

async function disconnect(silent) {
  try {
    if (currentSession) {
      try { await currentSession.bye?.(); } catch (_) {}
      try { currentSession.reject?.(); } catch (_) {}
      currentSession = null;
    }
    if (registerer) {
      try { await registerer.unregister(); } catch (_) {}
      registerer = null;
    }
    if (userAgent) {
      try { await userAgent.stop(); } catch (_) {}
      userAgent = null;
    }
  } finally {
    el.call().hidden = true;
    el.connect().hidden = false;
    el.disconnect().hidden = true;
    if (!silent) setStatus("Снято с линии", "off");
  }
}

async function answer() {
  if (!currentSession) return;
  await currentSession.accept({
    sessionDescriptionHandlerOptions: { constraints: { audio: true, video: false } },
  });
}

async function reject() {
  if (!currentSession) return;
  currentSession.callResult = "rejected";
  try { await currentSession.reject(); } catch (_) {}
  currentSession = null;
  el.call().hidden = true;
  setStatus("На линии", "ok");
}

async function hangup() {
  if (!currentSession) return;
  try {
    if (currentSession.state === SessionState.Established) await currentSession.bye();
    else {currentSession.callResult = "cancelled"; if (currentSession instanceof Inviter) await currentSession.cancel(); else await currentSession.reject();}
  } catch (_) {}
}

async function init() {
  if (window.self !== window.top) return;
  const root = el.root();
  if (!root) return;
  const res = await fetch("/api/softphone/config");
  if (!res.ok) return;
  cfg = await res.json();
  if (!cfg.enabled) {
    root.hidden = true;
    return;
  }
  root.hidden = false;
  el.ext().value = cfg.extension || "";
  if (cfg.password) el.pass().value = cfg.password;
  el.auto().checked = !!cfg.auto_register;
  setStatus("Готов к регистрации", "off");

  el.connect().addEventListener("click", () => connect().catch((e) => setStatus(String(e.message || e), "err")));
  el.disconnect().addEventListener("click", () => disconnect(false));
  el.answer().addEventListener("click", () => answer().catch((e) => setStatus(String(e.message || e), "err")));
  el.reject().addEventListener("click", () => reject());
  el.hangup().addEventListener("click", () => hangup());

  if (cfg.auto_register && cfg.extension && cfg.password) {
    connect().catch((e) => setStatus(String(e.message || e), "err"));
  }
}

async function callAPI(path, data) {
  const res = await fetch(path, {method:"POST", headers:{"Content-Type":"application/x-www-form-urlencoded"}, body:new URLSearchParams(data)});
  const result = await res.json(); if (!res.ok) throw new Error(result.error || "Ошибка запроса"); return result;
}

document.addEventListener("click", async event => {
  const button = event.target.closest("[data-dial]"); if (!button) return;
  event.preventDefault();
  if (!registerer || registerer.state !== RegistererState.Registered) {alert("Сначала зарегистрируйтесь на SIP-линии");return;}
  if (currentSession) {alert("Сначала завершите текущий звонок");return;}
  const phone = button.dataset.dial.replace(/[^+0-9*#]/g, "");
  const uri = UserAgent.makeURI(`sip:${encodeURIComponent(phone)}@${cfg.sip_domain}`);
  if (!uri) return;
  const session = new Inviter(userAgent, uri, {sessionDescriptionHandlerOptions:{constraints:{audio:true,video:false}}});
  try {
    await setupSession(session, "outbound", {phone, clientID:button.dataset.clientId, ticketID:button.dataset.ticketId});
    await session.invite();
  } catch (error) {
    session.callResult="failed";
    if (session.callLogPromise) session.callLogPromise.then(log => callAPI(`/api/calls/${log.ID}/status`, {status:"failed"})).catch(console.error);
    currentSession=null;el.call().hidden=true;setStatus(error.message,"err");
  }
});
window.addEventListener("beforeunload", event => {if(currentSession){event.preventDefault();event.returnValue="";}});

init().catch(console.error);
