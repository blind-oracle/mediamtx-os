"use strict";

// MediaMTX OS web UI: a tiny hash-routed single-page app (no build step).

const S = { csrf: null, hostname: "", timers: [], route: null };

// ---------- helpers ----------

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") e.className = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (v !== false && v != null) e.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat()) {
    if (c != null) e.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return e;
}

function tpl(id) {
  return document.getElementById(id).content.cloneNode(true);
}

let toastTimer;
function toast(msg, isErr = false, ms = 4000) {
  const t = $("#toast");
  t.textContent = msg;
  t.className = "toast" + (isErr ? " err" : "");
  t.hidden = false;
  clearTimeout(toastTimer);
  if (ms) toastTimer = setTimeout(() => (t.hidden = true), ms);
}

class HTTPError extends Error {
  constructor(status, msg) { super(msg); this.status = status; }
}

async function api(method, path, body) {
  const opts = { method, headers: {}, credentials: "same-origin" };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  if (method !== "GET" && S.csrf) opts.headers["X-CSRF-Token"] = S.csrf;
  const res = await fetch(path, opts);
  let data = null;
  const text = await res.text();
  if (text) { try { data = JSON.parse(text); } catch { data = null; } }
  if (res.status === 401 && !path.startsWith("/api/login") && !path.startsWith("/api/system/password")) {
    S.csrf = null;
    showAuth(false);
    throw new HTTPError(401, "Please log in");
  }
  if (!res.ok) throw new HTTPError(res.status, (data && data.error) || res.statusText);
  return data;
}

function every(ms, fn) {
  fn();
  S.timers.push(setInterval(fn, ms));
}

function clearTimers() {
  S.timers.forEach(clearInterval);
  S.timers = [];
}

async function busy(btn, fn) {
  if (btn) btn.disabled = true;
  try { return await fn(); }
  catch (e) { toast(e.message, true, 8000); }
  finally { if (btn) btn.disabled = false; }
}

const fmtBytes = (b) => {
  if (b == null) return "–";
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
  return `${b.toFixed(b < 10 && i ? 1 : 0)} ${u[i]}`;
};

const fmtDuration = (sec) => {
  sec = Math.floor(sec);
  const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
  if (d) return `${d}d ${h}h`;
  if (h) return `${h}h ${m}m`;
  return `${m}m ${sec % 60}s`;
};

function kv(dl, rows) {
  dl.replaceChildren(...rows.filter(Boolean).flatMap(([k, v]) => [el("dt", {}, k), el("dd", {}, v ?? "–")]));
}

async function copy(text, btn) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    // Clipboard API needs HTTPS; fall back to a temporary text area.
    const ta = el("textarea", { style: "position:fixed;opacity:0" }, text);
    document.body.append(ta);
    ta.select();
    document.execCommand("copy");
    ta.remove();
  }
  if (btn) { const o = btn.textContent; btn.textContent = "Copied"; setTimeout(() => (btn.textContent = o), 1200); }
}

// ---------- auth ----------

async function boot() {
  $("#logout").addEventListener("click", async () => {
    await api("POST", "/api/logout").catch(() => {});
    S.csrf = null;
    showAuth(false);
  });
  window.addEventListener("hashchange", () => S.csrf && route());
  try {
    const s = await api("GET", "/api/session");
    S.hostname = s.hostname;
    if (s.authenticated) { S.csrf = s.csrf; startApp(); }
    else showAuth(s.setupRequired);
  } catch (e) {
    $("#app").replaceChildren(el("p", { class: "error center" }, "Cannot reach the camera: " + e.message));
  }
}

function showAuth(setup) {
  clearTimers();
  $("#topbar").hidden = true;
  const view = tpl("tpl-auth");
  const form = $("[data-form]", view);
  const err = $("[data-error]", view);
  if (setup) {
    $("[data-title]", view).textContent = "Welcome";
    $("[data-lead]", view).textContent = "Choose the password for this camera. You will use it to log in here and to watch the streams (user admin).";
    $("[data-confirm]", view).hidden = false;
    $("[data-confirm] input", view).required = true;
    $("[name=password]", view).autocomplete = "new-password";
    $("[data-submit]", view).textContent = "Set password";
    $("[data-hint]", view).textContent = "Tip: to skip this step, set ADMIN_PASSWORD in mediamtx-os.txt on the SD card.";
  } else {
    $("[data-lead]", view).textContent = S.hostname ? `Camera ${S.hostname}` : "";
    $("[data-hint]", view).textContent = "Forgot the password? Set a new ADMIN_PASSWORD in mediamtx-os.txt on the SD card and restart the camera.";
  }
  form.addEventListener("submit", (ev) => {
    ev.preventDefault();
    err.hidden = true;
    const pw = form.password.value;
    if (setup && pw !== form.confirm.value) {
      err.textContent = "The passwords do not match.";
      err.hidden = false;
      return;
    }
    busy($("[data-submit]", form), async () => {
      try {
        const r = await api("POST", setup ? "/api/setup" : "/api/login", { password: pw });
        S.csrf = r.csrf;
        S.hostname = r.hostname || S.hostname;
        startApp();
      } catch (e) {
        if (e.status === 409 && setup) { showAuth(false); toast(e.message, true); return; }
        err.textContent = e.message;
        err.hidden = false;
      }
    });
  });
  $("#app").replaceChildren(view);
}

function startApp() {
  $("#topbar").hidden = false;
  $("#host").textContent = S.hostname;
  route();
}

// ---------- router ----------

const routes = { "": dashboard, live, camera, network, system };

function route() {
  clearTimers();
  const name = location.hash.replace(/^#\/?/, "").split("/")[0];
  const page = routes[name] || dashboard;
  S.route = name || "dashboard";
  $$("#nav a").forEach((a) => a.classList.toggle("active", a.dataset.route === S.route));
  page().catch((e) => e.status !== 401 && toast(e.message, true, 8000));
}

const playerURL = (controls) =>
  `/webrtc/cam/?controls=${controls}&muted=true&autoplay=true&playsinline=true`;

// ---------- dashboard ----------

async function dashboard() {
  const view = tpl("tpl-dashboard");
  $("[data-preview]", view).src = playerURL(false);
  const root = el("div");
  root.append(view);
  $("#app").replaceChildren(root);

  every(5000, async () => {
    if (S.route !== "dashboard") return;
    let st;
    try { st = await api("GET", "/api/status"); } catch (e) { if (e.status !== 401) toast(e.message, true); return; }
    S.hostname = st.hostname;
    $("#host").textContent = st.hostname;

    const badge = $("[data-stream-badge]", root);
    let label = "Starting…", cls = "warn";
    if (!st.mediamtx.running) { label = "Camera service stopped"; cls = "err"; }
    else if (st.stream.online || st.stream.available) { label = "Live"; cls = "ok"; }
    else if (st.cameras && st.cameras.length === 0) { label = "No camera detected"; cls = "err"; }
    badge.textContent = label;
    badge.className = "badge " + cls;

    const video = (st.stream.tracks || []).map((t) => t.width ? `${t.codec} ${t.width}×${t.height}` : t.codec).join(", ");
    const cam = (st.cameras || [])[0];
    kv($("[data-stream-kv]", root), [
      ["Sensor", cam ? `${cam.sensor} (up to ${cam.maxWidth}×${cam.maxHeight})` : (st.cameraError ? "error: " + st.cameraError : "none detected — check the ribbon cable")],
      ["Video", video || "–"],
      ["Viewers", String(st.stream.readers ?? 0)],
      ["Sent", fmtBytes(st.stream.outboundBytes)],
    ]);

    const s = st.system;
    kv($("[data-system-kv]", root), [
      ["Board", st.board.model || "–"],
      ["Software", `MediaMTX OS ${st.release.version || "dev"} · MediaMTX ${st.mediamtx.version || st.release.mediamtxVersion || "–"}`],
      ["OS", s.os],
      ["Uptime", fmtDuration(s.uptimeSec)],
      ["CPU", `${s.tempC != null ? s.tempC.toFixed(1) + " °C · " : ""}load ${s.load1.toFixed(2)}${s.cpus ? " / " + s.cpus + " cores" : ""}`],
      ["Memory", s.memTotalKB ? `${fmtBytes(s.memAvailKB * 1024)} free of ${fmtBytes(s.memTotalKB * 1024)}` : "–"],
      ["Storage", s.diskTotalB ? `${fmtBytes(s.diskFreeB)} free of ${fmtBytes(s.diskTotalB)}` : "–"],
    ]);
    const warn = [];
    const th = s.throttled;
    if (th && th.underVoltage) warn.push("Under-voltage now: use a better power supply (5 V, 3 A or more).");
    else if (th && th.underVoltageOccurred) warn.push("Under-voltage happened since boot: the power supply may be too weak.");
    if (th && th.throttled) warn.push("CPU is throttled: the board is too hot or under-powered.");
    if (s.tempC != null && s.tempC > 80) warn.push("Running hot: add a heatsink or fan.");
    $("[data-warnings]", root).replaceChildren(...warn.map((w) => el("p", { class: "warning" }, "⚠ " + w)));

    const devs = (st.network.devices || []).map((d) => [d.device, `${d.state}${d.connection ? " · " + d.connection : ""}`]);
    const addrs = (s.addresses || []).map((a) => [a.iface, a.cidr]);
    kv($("[data-net-kv]", root), [["Name", `${st.hostname}.local`], ...addrs, ...devs, st.network.wifiSsid && ["Wi-Fi", st.network.wifiSsid]]);

    const urls = $("[data-urls]", root);
    if (!urls.childElementCount) {
      for (const [k, v] of [["RTSP", st.urls.rtsp], ["HLS", st.urls.hls], ["WebRTC", st.urls.webrtc]]) {
        const b = el("button", { type: "button", class: "secondary" }, "Copy");
        b.addEventListener("click", () => copy(v, b));
        urls.append(el("div", { class: "url" }, el("span", { class: "lbl" }, k), el("code", {}, v), b));
      }
      urls.append(el("p", { class: "muted small" }, st.streamAuth.public
        ? "Stream access is public (no password)."
        : "Players ask for user and password; for RTSP you can also use rtsp://admin:PASSWORD@…"));
    }
  });
}

// ---------- live ----------

async function live() {
  const view = tpl("tpl-live");
  $("[data-live]", view).src = playerURL(true);
  $("#app").replaceChildren(view);
}

// ---------- camera ----------

const RESOLUTIONS = [
  [640, 480], [1280, 720], [1296, 972], [1640, 1232], [1920, 1080], [2028, 1520], [2304, 1296], [2592, 1944],
];

async function camera() {
  const resp = await api("GET", "/api/camera");
  const view = tpl("tpl-camera");
  const form = $("[data-form]", view);
  const resSel = $("[data-resolution]", view);
  const hw = resp.hwEncoder;

  for (const [w, h] of RESOLUTIONS) {
    const big = w > 1920 || h > 1920;
    resSel.append(el("option", { value: `${w}x${h}` }, `${w} × ${h}${big && hw ? " (software encoder)" : ""}`));
  }
  resSel.append(el("option", { value: "custom" }, "Custom…"));
  if (!hw) {
    $("[data-hw]", form).disabled = true;
    $("[data-encoder-note]", form).textContent = "This board (Raspberry Pi 5) has no hardware video encoder; H.264 is encoded by the CPU. Keep 1080p or lower.";
  } else {
    $("[data-encoder-note]", form).textContent = "The hardware H.264 encoder supports up to 1920×1080. Larger sizes use the CPU.";
  }

  const fill = (c) => {
    const res = `${c.width}x${c.height}`;
    const known = $$("option", resSel).some((o) => o.value === res);
    resSel.value = known ? res : "custom";
    $("[data-custom-res]", form).hidden = known;
    form.width.value = c.width;
    form.height.value = c.height;
    form.fps.value = c.fps;
    form.bitrateKbps.value = Math.round(c.bitrate / 1000);
    for (const k of ["codec", "h264Profile", "h264Level", "idrPeriod", "mjpegQuality", "brightness", "contrast",
      "saturation", "sharpness", "ev", "exposure", "metering", "awb", "denoise", "afMode", "afRange", "afSpeed",
      "lensPosition", "textOverlay"]) {
      if (form[k]) form[k].value = c[k];
    }
    form.flickerPeriod.value = [0, 10000, 8333].includes(c.flickerPeriod) ? c.flickerPeriod : 0;
    form.hdr.checked = c.hdr;
    form.textOverlayEnable.checked = c.textOverlayEnable;
    form.orientation.value = c.hflip && c.vflip ? "180" : c.hflip ? "h" : c.vflip ? "v" : "0";
    $$("label.range", form).forEach((l) => ($("output", l).textContent = $("input", l).value));
  };
  fill(resp.camera);

  resSel.addEventListener("change", () => {
    const custom = resSel.value === "custom";
    $("[data-custom-res]", form).hidden = !custom;
    if (!custom) {
      const [w, h] = resSel.value.split("x").map(Number);
      form.width.value = w;
      form.height.value = h;
    }
  });
  $$("label.range input", form).forEach((i) => i.addEventListener("input", () => ($("output", i.parentElement).textContent = i.value)));
  $("[data-defaults]", form).addEventListener("click", () => { fill({ ...resp.camera, ...resp.defaults }); toast("Board defaults loaded — press Save to apply."); });

  form.addEventListener("submit", (ev) => {
    ev.preventDefault();
    const o = form.orientation.value;
    const c = {
      ...resp.camera,
      width: +form.width.value, height: +form.height.value, fps: +form.fps.value,
      bitrate: Math.round(+form.bitrateKbps.value * 1000),
      codec: form.codec.value, h264Profile: form.h264Profile.value, h264Level: form.h264Level.value,
      idrPeriod: +form.idrPeriod.value, mjpegQuality: +form.mjpegQuality.value,
      brightness: +form.brightness.value, contrast: +form.contrast.value, saturation: +form.saturation.value,
      sharpness: +form.sharpness.value, ev: +form.ev.value, exposure: form.exposure.value, metering: form.metering.value,
      awb: form.awb.value, denoise: form.denoise.value, flickerPeriod: +form.flickerPeriod.value, hdr: form.hdr.checked,
      afMode: form.afMode.value, afRange: form.afRange.value, afSpeed: form.afSpeed.value, lensPosition: +form.lensPosition.value,
      textOverlayEnable: form.textOverlayEnable.checked, textOverlay: form.textOverlay.value,
      hflip: o === "180" || o === "h", vflip: o === "180" || o === "v",
    };
    busy($("button[type=submit]", form), async () => {
      const r = await api("PUT", "/api/camera", c);
      resp.camera = r.camera;
      fill(r.camera);
      toast("Saved. The stream restarts with the new settings.");
    });
  });
  $("#app").replaceChildren(view);
}

// ---------- network ----------

function ipv4Field(fs, kind, cfg) {
  fs.append(tpl("tpl-ipv4"));
  const radios = $$("input[type=radio]", fs);
  radios.forEach((r) => (r.name = "ipv4-" + kind));
  const stat = $("[data-static]", fs);
  const f = (n) => $(`[data-f=${n}]`, fs);
  const sync = () => (stat.hidden = !radios[1].checked);
  radios.forEach((r) => r.addEventListener("change", sync));
  const set = (c) => {
    c = c || { method: "dhcp" };
    radios[c.method === "static" ? 1 : 0].checked = true;
    f("address").value = c.address || "";
    f("gateway").value = c.gateway || "";
    f("dns").value = (c.dns || []).join(", ");
    sync();
  };
  set(cfg);
  return {
    set,
    get: () => radios[1].checked
      ? { method: "static", address: f("address").value.trim(), gateway: f("gateway").value.trim(), dns: f("dns").value.split(/[\s,;]+/).filter(Boolean) }
      : { method: "dhcp" },
  };
}

async function waitJob(job) {
  toast("Applying network settings… (up to a minute)", false, 0);
  const started = Date.now();
  let lost = false;
  while (Date.now() - started < 120000) {
    await new Promise((r) => setTimeout(r, 1500));
    try {
      const j = await api("GET", "/api/network/jobs/" + encodeURIComponent(job.id));
      if (j.status === "running") continue;
      if (j.status === "ok") toast("Network settings applied.");
      else toast(j.message || "Failed", true, 12000);
      return j.status === "ok";
    } catch (e) {
      if (e.status === 401) return false;
      if (!lost) { lost = true; toast("Connection to the camera was interrupted while switching networks; still trying…", false, 0); }
    }
  }
  toast("Lost contact with the camera. If it moved to another network or address, find it via its name (.local) or your router.", true, 0);
  return false;
}

async function network() {
  const data = await api("GET", "/api/network");
  const view = tpl("tpl-network");
  const statusRows = [
    ...(data.addresses || []).map((a) => [a.iface, a.cidr]),
    ...(data.devices || []).map((d) => [d.device + " (" + d.type + ")", d.state + (d.connection ? " · " + d.connection : "")]),
  ];
  kv($("[data-status]", view), statusRows.length ? statusRows : [["Network", "no information"]]);

  const wf = $("[data-wifi]", view);
  wf.country.value = data.wifiCountry || "";
  if (data.wifi) {
    wf.ssid.value = data.wifi.ssid;
    wf.security.value = data.wifi.security === "open" ? "open" : data.wifi.security;
    wf.hiddenNet.checked = data.wifi.hidden;
    if (data.wifi.hasPassword) wf.password.placeholder = "unchanged";
  } else {
    $("[data-remove]", wf).hidden = true;
  }
  const wifiIP = ipv4Field($("[data-ipv4=wifi]", wf), "wifi", data.wifi && data.wifi.ipv4);

  $("[data-scan]", wf).addEventListener("click", (ev) => busy(ev.target, async () => {
    const aps = await api("GET", "/api/network/scan");
    $("#ssids").replaceChildren(...aps.map((a) => el("option", { value: a.ssid }, `${a.signal}% ${a.security || "open"}`)));
    toast(aps.length ? `${aps.length} networks found — pick one in the name field.` : "No networks found.");
    wf.ssid.focus();
  }));

  wf.addEventListener("submit", (ev) => {
    ev.preventDefault();
    busy($("button[type=submit]", wf), async () => {
      const job = await api("PUT", "/api/network/wifi", {
        ssid: wf.ssid.value, password: wf.password.value, hidden: wf.hiddenNet.checked,
        security: wf.security.value, country: wf.country.value.trim(), ipv4: wifiIP.get(),
      });
      if (await waitJob(job)) network();
    });
  });
  $("[data-remove]", wf).addEventListener("click", (ev) => {
    if (!confirm("Remove the Wi-Fi connection? Make sure Ethernet is connected, or you will lose access.")) return;
    busy(ev.target, async () => {
      const job = await api("PUT", "/api/network/wifi", { ssid: "", password: "", hidden: false, security: "auto", country: "", ipv4: { method: "dhcp" } });
      if (await waitJob(job)) network();
    });
  });

  const ef = $("[data-eth]", view);
  const ethIP = ipv4Field($("[data-ipv4=eth]", ef), "eth", data.eth && data.eth.ipv4);
  ef.addEventListener("submit", (ev) => {
    ev.preventDefault();
    busy($("button[type=submit]", ef), async () => {
      const job = await api("PUT", "/api/network/eth", { ipv4: ethIP.get() });
      if (await waitJob(job)) network();
    });
  });
  $("#app").replaceChildren(view);
}

// ---------- system ----------

async function waitForReboot() {
  toast("Rebooting… this page reloads when the camera is back (about a minute).", false, 0);
  await new Promise((r) => setTimeout(r, 15000));
  for (let i = 0; i < 60; i++) {
    try { await fetch("/api/session", { cache: "no-store" }); location.reload(); return; }
    catch { await new Promise((r) => setTimeout(r, 3000)); }
  }
  toast("The camera did not come back yet. Check its power and network.", true, 0);
}

async function system() {
  const d = await api("GET", "/api/system");
  const view = tpl("tpl-system");

  const hf = $("[data-hostname]", view);
  hf.hostname.value = d.hostname;
  const prev = $("[data-preview-host]", hf);
  const upd = () => (prev.textContent = hf.hostname.value.toLowerCase() || "name");
  hf.hostname.addEventListener("input", upd);
  upd();
  hf.addEventListener("submit", (ev) => {
    ev.preventDefault();
    busy($("button", hf), async () => {
      await api("PUT", "/api/system/hostname", { hostname: hf.hostname.value });
      const name = hf.hostname.value.toLowerCase();
      toast(`Saved. The camera is now ${name}.local — this page keeps working at its IP address.`, false, 8000);
      if (location.hostname.endsWith(".local") || location.hostname === S.hostname) {
        setTimeout(() => (location.href = `http://${name}.local/#/system`), 3000);
      }
      S.hostname = name;
      $("#host").textContent = name;
    });
  });

  const tf = $("[data-timezone]", view);
  tf.timezone.value = d.timezone;
  try {
    $("#tzlist", view).replaceChildren(...Intl.supportedValuesOf("timeZone").map((z) => el("option", { value: z })));
  } catch { /* old browser */ }
  $("[data-browser-tz]", tf).addEventListener("click", () => (tf.timezone.value = Intl.DateTimeFormat().resolvedOptions().timeZone));
  tf.addEventListener("submit", (ev) => {
    ev.preventDefault();
    busy($("button.primary", tf), async () => {
      await api("PUT", "/api/system/timezone", { timezone: tf.timezone.value.trim() });
      toast("Time zone saved.");
    });
  });

  const pf = $("[data-password]", view);
  pf.addEventListener("submit", (ev) => {
    ev.preventDefault();
    if (pf.new.value !== pf.confirm.value) { toast("The new passwords do not match.", true); return; }
    busy($("button", pf), async () => {
      const r = await api("POST", "/api/system/password", { current: pf.current.value, new: pf.new.value });
      S.csrf = r.csrf;
      pf.reset();
      toast("Password changed. Update it in your players and NVR too.", false, 8000);
    });
  });

  const sf = $("[data-stream]", view);
  sf.public.checked = d.streamAuth.public;
  sf.viewerUser.value = d.streamAuth.viewerUser || "";
  if (!d.streamAuth.viewerUser) sf.viewerPassword.placeholder = "";
  sf.addEventListener("submit", (ev) => {
    ev.preventDefault();
    if (sf.public.checked && !d.streamAuth.public &&
      !confirm("Allow anyone on your network to watch the camera without a password?")) return;
    busy($("button", sf), async () => {
      await api("PUT", "/api/system/stream-auth", { public: sf.public.checked, viewerUser: sf.viewerUser.value.trim(), viewerPassword: sf.viewerPassword.value });
      d.streamAuth.public = sf.public.checked;
      sf.viewerPassword.value = "";
      toast("Stream access saved.");
    });
  });

  kv($("[data-about]", view), [
    ["Board", d.board.model],
    ["MediaMTX OS", `${d.release.version || "dev"}${d.release.gitSha ? " (" + d.release.gitSha.slice(0, 7) + ")" : ""}`],
    ["MediaMTX", d.release.mediamtxVersion],
    ["Build", d.release.buildDate],
    d.release.repoUrl && ["Project", el("a", { href: d.release.repoUrl, target: "_blank", rel: "noopener" }, d.release.repoUrl.replace(/^https?:\/\//, ""))],
  ]);
  $("[data-restart]", view).addEventListener("click", (ev) => busy(ev.target, async () => {
    await api("POST", "/api/system/restart-mediamtx");
    toast("Camera service restarting…");
  }));
  $("[data-reboot]", view).addEventListener("click", (ev) => {
    if (!confirm("Reboot the camera now?")) return;
    busy(ev.target, async () => { await api("POST", "/api/system/reboot"); waitForReboot(); });
  });
  $("[data-shutdown]", view).addEventListener("click", async (ev) => {
    if (!confirm("Shut down the camera now?\n\nTo start it again, unplug its power and plug it back in. It cannot be started from this page.")) return;
    const ok = await busy(ev.target, async () => { await api("POST", "/api/system/shutdown"); return true; });
    if (!ok) return;
    $$("#app button").forEach((b) => (b.disabled = true));
    toast("Shutting down. Wait until the green light on the board has gone out, then you can unplug the power.", false, 0);
  });

  const logs = $("[data-logs]", view);
  const unit = $("[data-log-unit]", view);
  const loadLogs = () => busy($("[data-log-refresh]", view), async () => {
    const r = await api("GET", "/api/system/logs?unit=" + encodeURIComponent(unit.value));
    logs.textContent = r.text || "(empty)";
    logs.scrollTop = logs.scrollHeight;
  });
  unit.addEventListener("change", loadLogs);
  $("[data-log-refresh]", view).addEventListener("click", loadLogs);

  $("#app").replaceChildren(view);
  loadLogs();
}

boot();
