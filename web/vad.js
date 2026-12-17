"use strict";
// Speech detection shared by the talk page and the games. It copes with a child who talks the
// moment the button is pressed, with a click or the app's chime at the start, and with a TV in
// the room:
// - the first 350 ms are not judged (mic pop, tap, the end of the chime);
// - background = the quietest *smoothed* level so far, rising slowly (time based), so short gaps
//   between a TV's words do not pull it down;
// - speech = about 100 ms above the background, never a single loud frame; speech in the first
//   moments counts as soon as a quieter moment shows it was louder than the room;
// - 20 s of "speech" without any pause is noise, not a child (noise = true).
// Feed it one level per frame or timer tick; it does not care which.

// micLevel returns the RMS of the analyser's current samples (0 … 128).
function micLevel(analyser, data) {
  analyser.getByteTimeDomainData(data);
  let sum = 0;
  for (const v of data) sum += (v - 128) * (v - 128);
  return Math.sqrt(sum / data.length);
}

// speechDetector starts at time `started` (performance.now()). After each feed():
// heard (speech so far), quietSince (last speech, or the start), anyLoud (any loud moment at all:
// enough when the child stops the recording himself), noise (never paused: discard),
// speechStart (when the speech began).
function speechDetector(started) {
  const GRACE = 350, HOLD = 100, NOISE_MS = 20000;
  let last = started, level = 0, noiseFloor = Infinity;
  let loudSince = 0, peak = 0, peakAt = started;
  const recent = []; // raw levels of the last HOLD ms: their minimum is a level that held
  const d = { heard: false, quietSince: started, anyLoud: false, noise: false, speechStart: 0 };
  d.feed = (rms, t) => {
    const dt = Math.min(200, t - last);
    last = t;
    level += (rms - level) * (1 - Math.exp(-dt / 150));
    if (t - started > 100 && rms > 6) d.anyLoud = true;
    if (t - started < GRACE || rms < 0.5) return;
    noiseFloor = level < noiseFloor ? level : noiseFloor + (level - noiseFloor) * (1 - Math.exp(-dt / 3000));
    const threshold = Math.max(6, noiseFloor * 2.5 + 2);
    if (rms > threshold) {
      if (!loudSince) loudSince = t;
      if (d.heard) d.quietSince = t; // still talking
      if (t - loudSince >= HOLD) {
        if (!d.heard) d.speechStart = t;
        d.heard = true;
        d.quietSince = t;
      }
    } else {
      loudSince = 0;
    }
    recent.push([t, rms]);
    while (recent.length > 1 && t - recent[1][0] >= HOLD) recent.shift(); // keep one sample at or before t-HOLD
    // Time based, so slow devices (few frames) still see a held level.
    const held = recent.length >= 2 && t - recent[0][0] >= HOLD * 0.8 ? Math.min(...recent.map((x) => x[1])) : 0;
    if (!d.heard && held > peak) { peak = held; peakAt = t; }
    if (!d.heard && peak > threshold && peak > noiseFloor * 3) { // spoke right away
      d.heard = true;
      d.speechStart = d.quietSince = peakAt;
    }
    if (d.heard && t - d.quietSince < 100 && t - d.speechStart > NOISE_MS) {
      d.heard = false;
      d.noise = true;
    }
  };
  return d;
}
