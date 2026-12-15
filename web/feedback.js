// Feedback button for testing parents, on every page. A page may define window.feedbackContext()
// returning what is on screen (last utterances, the current game task …); recent errors and the
// device are added automatically.
(() => {
  const errors = [];
  window.addEventListener("error", (e) => errors.push(String(e.message).slice(0, 300)));
  window.addEventListener("unhandledrejection", (e) => errors.push(String(e.reason).slice(0, 300)));
  const origError = console.error;
  console.error = (...args) => { errors.push(args.map(String).join(" ").slice(0, 300)); origError.apply(console, args); };

  const css = `
  .fb-btn { position: fixed; right: 12px; bottom: 12px; z-index: 1000; width: 44px; height: 44px; border-radius: 50%;
    border: 1px solid var(--border); background: var(--card); font-size: 1.3rem; opacity: .55; padding: 0; }
  .fb-btn:hover { opacity: 1; }
  .fb-dlg { position: fixed; inset: 0; z-index: 1001; background: rgba(0,0,0,.35); display: flex; align-items: center; justify-content: center; }
  .fb-box { background: var(--card); color: var(--fg); border-radius: 16px; padding: 16px; width: min(520px, 92vw); box-shadow: 0 10px 40px rgba(0,0,0,.3); }
  .fb-box textarea { min-height: 120px; }
  .fb-box .row { margin-top: 10px; justify-content: space-between; }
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

  function context() {
    const c = {
      page: location.pathname + location.search,
      time: new Date().toISOString(),
      viewport: `${innerWidth}x${innerHeight}`,
      userAgent: navigator.userAgent,
      online: navigator.onLine,
      errors: errors.slice(-10),
    };
    try { if (window.feedbackContext) c.screen = window.feedbackContext(); } catch (e) { c.screenError = String(e); }
    return c;
  }

  function open() {
    const ctx = context(); // what was on screen when the button was pressed
    const dlg = document.createElement("div");
    dlg.className = "fb-dlg";
    dlg.innerHTML = `<div class="fb-box">
      <h2 style="margin-top:0">Feedback</h2>
      <p class="muted">Was hat nicht gut funktioniert, was war schön, was fehlt? Die Seite und was gerade zu sehen war, werden mitgeschickt.</p>
      <textarea placeholder="Schreiben oder diktieren …"></textarea>
      <div class="row">
        <button class="fb-mic">🎤 Diktieren</button>
        <span class="row"><button class="fb-cancel">Abbrechen</button><button class="primary fb-send">Senden</button></span>
      </div>
      <p class="fb-msg muted"></p></div>`;
    document.body.appendChild(dlg);
    const q = (s) => dlg.querySelector(s);
    const close = () => { stopRec(); dlg.remove(); };
    q(".fb-cancel").onclick = close;
    dlg.onclick = (e) => { if (e.target === dlg) close(); };

    let rec = null, stream = null, chunks = [], audio = null;
    function stopRec() {
      if (rec && rec.state === "recording") rec.stop();
      if (stream) stream.getTracks().forEach((t) => t.stop());
      stream = null;
    }
    q(".fb-mic").onclick = async () => {
      if (rec && rec.state === "recording") { stopRec(); return; }
      try { stream = await navigator.mediaDevices.getUserMedia({ audio: true }); }
      catch { q(".fb-msg").textContent = "Kein Zugriff auf das Mikrofon."; return; }
      const mime = ["audio/webm;codecs=opus", "audio/webm", "audio/mp4"].find((m) => window.MediaRecorder && MediaRecorder.isTypeSupported(m)) || "";
      chunks = [];
      rec = new MediaRecorder(stream, mime ? { mimeType: mime } : undefined);
      rec.ondataavailable = (e) => e.data.size && chunks.push(e.data);
      rec.onstop = () => {
        const type = rec.mimeType || "audio/webm";
        audio = { blob: new Blob(chunks, { type }), name: "feedback." + (type.includes("mp4") ? "mp4" : "webm") };
        q(".fb-mic").classList.remove("fb-rec");
        q(".fb-mic").textContent = "🎤 Diktat aufgenommen (nochmal: ersetzen)";
      };
      rec.start();
      setTimeout(stopRec, 120000);
      q(".fb-mic").classList.add("fb-rec");
      q(".fb-mic").textContent = "⏹ Diktat beenden";
    };
    q(".fb-send").onclick = async () => {
      stopRec();
      await new Promise((r) => setTimeout(r, 200)); // let the recorder flush
      const fd = new FormData();
      fd.append("text", q("textarea").value);
      fd.append("page", location.pathname);
      fd.append("context", JSON.stringify(ctx));
      if (audio) fd.append("audio", audio.blob, audio.name);
      q(".fb-send").disabled = true;
      q(".fb-msg").textContent = audio ? "Senden und Diktat erkennen …" : "Senden …";
      try {
        const res = await fetch("/api/feedback", { method: "POST", body: fd });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || res.statusText);
        q(".fb-box").innerHTML = "<h2>Danke!</h2><p>Das Feedback ist gespeichert.</p>";
        setTimeout(() => dlg.remove(), 1200);
      } catch (e) {
        q(".fb-send").disabled = false;
        q(".fb-msg").textContent = "Fehler: " + e.message;
      }
    };
    q("textarea").focus();
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
