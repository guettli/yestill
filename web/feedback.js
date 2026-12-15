// Feedback button for testing parents, on every page. A page may define window.feedbackContext()
// returning what is on screen (last utterances, the current game task …) and
// window.feedbackOpened() to pause what it is doing (recording, speaking). Recent errors and the
// device are added automatically.
(() => {
  const errors = [];
  const note = (s) => {
    try { errors.push(String(s).slice(0, 300)); } catch { errors.push("(unprintable)"); }
    if (errors.length > 20) errors.shift();
  };
  window.addEventListener("error", (e) => note(e.message));
  window.addEventListener("unhandledrejection", (e) => note(e.reason));
  const origError = console.error;
  console.error = (...args) => {
    try { note(args.map((a) => { try { return String(a); } catch { return "?"; } }).join(" ")); } catch {}
    origError.apply(console, args);
  };

  const css = `
  .fb-btn { position: fixed; right: 12px; bottom: 12px; z-index: 1000; width: 44px; height: 44px; border-radius: 50%;
    border: 1px solid var(--border); background: var(--card); font-size: 1.3rem; opacity: .55; padding: 0; }
  .fb-btn:hover { opacity: 1; }
  dialog.fb-dlg { border: none; border-radius: 16px; padding: 16px; width: min(520px, 92vw); max-height: 90dvh; overflow: auto;
    background: var(--card); color: var(--fg); box-shadow: 0 10px 40px rgba(0,0,0,.3); }
  dialog.fb-dlg::backdrop { background: rgba(0,0,0,.35); }
  .fb-dlg textarea { min-height: 110px; }
  .fb-dlg .row { margin-top: 10px; justify-content: space-between; }
  .fb-rec { background: var(--listen) !important; color: #fff !important; }`;

  async function init() {
    let me;
    try { me = await api("/api/me"); } catch { return; } // only for logged-in users
    if (me.showFeedback === false && !me.isAdmin) return;
    const style = document.createElement("style");
    style.textContent = css;
    document.head.appendChild(style);
    const btn = document.createElement("button");
    btn.className = "fb-btn";
    btn.id = "feedbackBtn";
    btn.title = "Feedback geben";
    btn.setAttribute("aria-label", "Feedback geben");
    btn.textContent = "💬";
    btn.onclick = open;
    document.body.appendChild(btn);
  }

  function context(withScreen) {
    const c = {
      page: location.pathname + location.search,
      time: new Date().toISOString(),
      viewport: `${innerWidth}x${innerHeight}`,
      userAgent: navigator.userAgent,
      online: navigator.onLine,
      errors: errors.slice(-10),
    };
    if (withScreen) {
      try { if (window.feedbackContext) c.screen = window.feedbackContext(); } catch (e) { c.screenError = String(e); }
    }
    return c;
  }

  function open() {
    const full = context(true); // what was on screen when the button was pressed
    try { if (window.feedbackOpened) window.feedbackOpened(); } catch {}
    const dlg = document.createElement("dialog");
    dlg.className = "fb-dlg";
    dlg.innerHTML = `
      <h2 style="margin-top:0">Feedback</h2>
      <p class="muted">Was hat nicht gut funktioniert, was war schön, was fehlt?</p>
      <textarea placeholder="Schreiben oder diktieren …"></textarea>
      <label class="muted"><input type="checkbox" class="fb-screen" style="width:auto" checked>
        Was gerade zu sehen war mitschicken (z. B. die letzten Sätze)</label>
      <div class="row">
        <button class="fb-mic">🎤 Diktieren</button>
        <span class="row"><button class="fb-cancel">Abbrechen</button><button class="primary fb-send">Senden</button></span>
      </div>
      <p class="fb-msg muted"></p>`;
    document.body.appendChild(dlg);
    dlg.showModal(); // Esc closes, focus stays inside
    const q = (s) => dlg.querySelector(s);
    let closed = false, rec = null, stream = null, chunks = [], audio = null, timer = null, starting = false;

    // stopRec resolves once the recording is complete.
    const stopRec = () => new Promise((resolve) => {
      clearTimeout(timer);
      if (rec && rec.state === "recording") { rec.addEventListener("stop", () => resolve(), { once: true }); rec.stop(); }
      else resolve();
      if (stream) stream.getTracks().forEach((t) => t.stop());
      stream = null;
    });
    const close = async () => { closed = true; await stopRec(); dlg.close(); dlg.remove(); };
    dlg.addEventListener("cancel", (e) => { e.preventDefault(); close(); });
    q(".fb-cancel").onclick = close;
    dlg.addEventListener("click", (e) => { if (e.target === dlg && !q("textarea").value.trim() && !audio) close(); });

    q(".fb-mic").onclick = async () => {
      if (rec && rec.state === "recording") { await stopRec(); return; }
      if (starting) return;
      starting = true;
      try {
        let s;
        try { s = await navigator.mediaDevices.getUserMedia({ audio: true }); }
        catch { q(".fb-msg").textContent = "Kein Zugriff auf das Mikrofon."; return; }
        if (closed) { s.getTracks().forEach((t) => t.stop()); return; }
        stream = s;
        const mime = ["audio/webm;codecs=opus", "audio/webm", "audio/mp4"].find((m) => window.MediaRecorder && MediaRecorder.isTypeSupported(m)) || "";
        chunks = [];
        rec = new MediaRecorder(stream, mime ? { mimeType: mime } : undefined);
        rec.ondataavailable = (e) => e.data.size && chunks.push(e.data);
        rec.addEventListener("stop", () => {
          const type = rec.mimeType || "audio/webm";
          audio = { blob: new Blob(chunks, { type }), name: "feedback." + (type.includes("mp4") ? "mp4" : "webm") };
          q(".fb-mic").classList.remove("fb-rec");
          q(".fb-mic").textContent = "🎤 Diktat aufgenommen (nochmal: ersetzen)";
        });
        rec.start();
        timer = setTimeout(stopRec, 120000);
        q(".fb-mic").classList.add("fb-rec");
        q(".fb-mic").textContent = "⏹ Diktat beenden";
      } finally { starting = false; }
    };

    q(".fb-send").onclick = async () => {
      await stopRec();
      const fd = new FormData();
      fd.append("text", q("textarea").value);
      fd.append("page", location.pathname);
      fd.append("context", JSON.stringify(q(".fb-screen").checked ? full : context(false)));
      if (audio) fd.append("audio", audio.blob, audio.name);
      q(".fb-send").disabled = true;
      q(".fb-msg").textContent = audio ? "Senden und Diktat erkennen …" : "Senden …";
      try {
        const res = await fetch("/api/feedback", { method: "POST", body: fd });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || res.statusText);
        dlg.innerHTML = "<h2>Danke!</h2><p>Das Feedback ist gespeichert.</p>";
        setTimeout(close, 1200);
      } catch (e) {
        q(".fb-send").disabled = false;
        q(".fb-msg").textContent = "Fehler: " + e.message; // the recording is kept: just send again
      }
    };
    q("textarea").focus();
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
