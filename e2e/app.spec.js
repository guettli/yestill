const { test, expect } = require("@playwright/test");

// addVirtualAuthenticator gives the page a platform passkey authenticator that auto-confirms.
async function addVirtualAuthenticator(page) {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2",
      transport: "internal",
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });
  return cdp;
}

test.describe.configure({ mode: "serial" });

test("admin registers, child waits for approval, then talks", async ({ browser }) => {
  test.setTimeout(300_000); // includes the speech-detection scenarios
  // Admin: first registered user is approved automatically.
  const adminCtx = await browser.newContext();
  const admin = await adminCtx.newPage();
  await addVirtualAuthenticator(admin);
  await admin.goto("/");
  await admin.fill("#name", "Papa");
  await admin.click("text=Einrichtungs-Code");
  await admin.fill("#setupToken", "e2e-token");
  await admin.click("#register");
  await expect(admin).toHaveURL(/games\.html/); // the games are the start page
  await expect(admin.locator("#adminLink")).not.toHaveAttribute("hidden");

  // Setup page: the self-test checks voice, speech recognition and AI.
  await admin.goto("/setup.html");
  await admin.click("#selftest");
  await expect(admin.locator("#selftestOut .ok")).toHaveCount(3, { timeout: 15_000 });
  await admin.goto("/talk.html");

  // Child: registers in a separate browser profile and has to wait.
  const kidCtx = await browser.newContext();
  const kid = await kidCtx.newPage();
  await addVirtualAuthenticator(kid);
  await kid.goto("/");
  await kid.fill("#name", "Till");
  await kid.click("#register");
  await expect(kid.locator("#pending")).toBeVisible();

  // Admin approves the child and writes a profile.
  await admin.goto("/admin.html");
  const card = admin.locator(".card", { hasText: "Till" });
  await card.locator("[data-act=approve]").click();
  await expect(admin.locator(".card", { hasText: "Till" })).toContainText("freigeschaltet");
  const card2 = admin.locator(".card", { hasText: "Till" });
  await card2.locator("[name=todayNote]").fill("Zoo mit Oma.");
  await card2.locator("[data-act=saveNote]").click();
  await expect(card2.locator(".noteSaved")).toHaveText("gespeichert");
  await card2.locator("[name=profile]").fill("Hund: Bello");
  await card2.locator("[name=targetWords]").fill("Ball\nBanane");
  await card2.locator("[name=tempo]").selectOption("sehr langsam");
  await card2.locator("[data-act=save]").click();
  await expect(card2.locator(".saved")).toHaveText("gespeichert");

  // The start page: the games, in three tabs. Sprechen first, with 💬 Erzählen (the conversation).
  await kid.reload();
  await expect(kid).toHaveURL(/games\.html/);
  await expect(kid.locator(".tabs [aria-selected=true]")).toContainText("Sprechen");
  await expect(kid.locator("#skills .topic").first()).toContainText("Erzählen");
  if (process.env.SCREENSHOTS) {
    await kid.setViewportSize({ width: 1024, height: 768 });
    await kid.screenshot({ path: `${process.env.SCREENSHOTS}/start-tablet.png` });
    await kid.setViewportSize({ width: 390, height: 844 });
    await kid.screenshot({ path: `${process.env.SCREENSHOTS}/start-phone.png` });
    await kid.setViewportSize({ width: 1280, height: 720 });
  }
  await kid.locator(".topic", { hasText: "Erzählen" }).click();
  await expect(kid).toHaveURL(/talk\.html/);
  await expect(kid.locator("#topics .topic")).toHaveCount(1); // one start card: the app greets the child
  await kid.locator(".topic", { hasText: "Hallo" }).click();
  await expect(kid.locator(".bubble.assistant")).toContainText("Magst du Hunde oder Katzen?");
  await expect(kid.locator("#pictureWord")).toHaveText("Hallo");
  await expect(kid.locator("#topics")).toBeHidden();
  await expect(kid.locator("#status")).toHaveText("Du bist dran!", { timeout: 15_000 });

  // The either-or question comes with two picture choices; tapping one answers.
  await expect(kid.locator(".choice")).toHaveCount(2);
  await kid.locator(".choice", { hasText: "Hunde" }).click();
  await expect(kid.locator(".bubble.user").last()).toHaveText("Hunde");
  // The echo of the tapped word is a cue, not part of the answer.
  await expect(kid.locator(".bubble.assistant").last()).toHaveText("Ja, Hunde! Ein Hund macht wau.");
  await expect(kid.locator("#pictureWord")).toHaveText("Hund");
  await expect(kid.locator("#choices")).toBeHidden();
  await expect(kid.locator("#status")).toHaveText("Du bist dran!", { timeout: 15_000 });

  // Flaky Wi-Fi: the first send fails, the page retries by itself.
  let failures = 1;
  await kid.route("**/api/turn", (route) => (failures-- > 0 ? route.abort("failed") : route.continue()));

  // Child talks: tap to start, tap to stop.
  await kid.click("#mic");
  await expect(kid.locator("#mic")).toHaveClass(/listening/);
  await kid.waitForTimeout(800);
  await kid.click("#mic");
  await expect(kid.locator(".bubble.user").last()).toHaveText("Ich hab einen Dall.");
  await expect(kid.locator(".bubble.assistant").last()).toContainText("Oh, Dall!");
  await expect(kid.locator("#pictureEmoji")).toHaveText("⚽");
  await expect(kid.locator("#pictureWord")).toHaveText("Ball");
  if (process.env.SCREENSHOTS) {
    await kid.screenshot({ path: `${process.env.SCREENSHOTS}/talk-phone.png` });
    await kid.setViewportSize({ width: 1024, height: 768 });
    await kid.screenshot({ path: `${process.env.SCREENSHOTS}/talk-tablet.png` });
    await kid.setViewportSize({ width: 390, height: 844 });
    await kid.screenshot({ path: `${process.env.SCREENSHOTS}/talk-phone-portrait.png` });
    await kid.setViewportSize({ width: 768, height: 1024 });
    await kid.screenshot({ path: `${process.env.SCREENSHOTS}/talk-tablet-portrait.png` });
    await kid.setViewportSize({ width: 1280, height: 720 });
  }
  await expect(kid.locator("#status")).toHaveText("Du bist dran!", { timeout: 15_000 });

  await kid.unroute("**/api/turn");

  // No connection at all: after two tries a big button sends the same recording again.
  await kid.route("**/api/turn", (route) => route.abort("failed"));
  await kid.click("#mic");
  await expect(kid.locator("#mic")).toHaveClass(/listening/);
  await kid.waitForTimeout(800);
  await kid.click("#mic");
  await expect(kid.locator("#resend")).toBeVisible({ timeout: 15_000 });
  await kid.unroute("**/api/turn");
  await kid.click("#resend");
  await expect(kid.locator(".bubble.user").last()).toHaveText("Der Hund heißt Bello.");
  await expect(kid.locator("#resend")).toBeHidden();
  await expect(kid.locator("#status")).toHaveText("Du bist dran!", { timeout: 15_000 });

  // Goodbye: a calm end with today's pictures.
  await expect(kid.locator("#bye")).toBeVisible();
  await kid.click("#bye");
  await expect(kid.locator("#byeScreen")).toBeVisible({ timeout: 15_000 });
  await expect(kid.locator("#byePictures .choice")).not.toHaveCount(0);
  await expect(kid.locator("#byePictures")).toContainText("Ball");
  await expect(kid.locator("#log")).toBeHidden();
  const before = Number(await kid.locator("#mic").getAttribute("data-plays"));
  await kid.locator("#byePictures .choice", { hasText: "Ball" }).click();
  await expect(kid.locator("#mic")).toHaveAttribute("data-plays", String(before + 1));
  // "Nochmal spielen" only appears after a while; a parent can start a new conversation at once.
  await expect(kid.locator("#again")).toBeHidden();
  await kid.locator("#gear").click({ delay: 1200 });
  await kid.click("#restart");
  await expect(kid.locator("#topics")).toBeVisible();
  await expect(kid.locator("#byeScreen")).toBeHidden();

  // Talk once more so the next checks have an answer to replay.
  await kid.click("#mic");
  await expect(kid.locator("#mic")).toHaveClass(/listening/);
  await kid.waitForTimeout(800);
  await kid.click("#mic");
  await expect(kid.locator("#status")).toHaveText("Du bist dran!", { timeout: 15_000 });

  // 🔁 plays the last answer again.
  await expect(kid.locator("#replay")).toBeVisible();
  const plays = Number(await kid.locator("#mic").getAttribute("data-plays"));
  expect(plays).toBeGreaterThan(0);
  await kid.click("#replay");
  // The last answer has three sentences: "Oh, Dall!", "Das ist toll.", "Erzählst du mir mehr?"
  await expect(kid.locator("#mic")).toHaveAttribute("data-plays", String(plays + 3));
  await expect(kid.locator("#status")).toHaveText("Du bist dran!", { timeout: 15_000 });

  // The conversation shows up for the admin.
  await admin.reload();
  const tillCard = admin.locator(".card", { hasText: "Till" });
  await tillCard.locator("[data-act=transcript]").click();
  await expect(tillCard.locator(".transcript .bubble.user")).toHaveText(["Ich hab einen Dall.", "Der Hund heißt Bello.", "Ich war im Schwimmbad."]);
  await expect(tillCard.locator(".transcript .bubble.tap")).toHaveText(["👋 Hallo", "Hunde", "👋 Tschüss"]);

  // Game progress per area.
  await tillCard.locator("[data-act=games]").click();
  await expect(tillCard.locator(".games table")).toContainText("Uhr");

  // Usage and speed per day.
  await tillCard.locator("[data-act=usage]").click();
  await expect(tillCard.locator(".usage table tr")).toHaveCount(2);

  // The report for parents and the speech therapist.
  const report = await adminCtx.newPage();
  await report.goto("/report.html?user=2");
  await expect(report.locator("#title")).toContainText("Bericht für Till");
  await expect(report.locator("table tr")).toHaveCount(8); // header + every day of the week
  await expect(report.locator(".quote").first()).toBeVisible();
  await report.close();

  // About a second after the conversation the summary for the parents appears.
  await expect(async () => {
    await tillCard.locator("[data-act=memories]").click();
    await expect(tillCard.locator(".memories")).toContainText("Lieblingsspiel", { timeout: 1000 });
  }).toPass({ timeout: 15_000 });
  await expect(tillCard.locator(".memories")).toContainText("Hat von einem Ball erzählt.");
  await expect(tillCard.locator("[name=targetWords]")).toHaveValue("Ball\nBanane");
  await expect(tillCard.locator("[name=tempo]")).toHaveValue("sehr langsam");
  await expect(tillCard.locator("[name=todayNote]")).toHaveValue("Zoo mit Oma.");

  // Games: a round of eight tasks, always ending with stars.
  await fakeMic(kid);
  await kid.goto("/games.html");
  await kid.evaluate(() => { window.__clip = { seconds: 4, parts: [["speech", 0, 1, 0.35]] }; }); // until the next page load
  // 🔊 reads the question and every game's name while its button glows.
  await expect(kid.locator(".topic").first()).toBeVisible();
  await kid.evaluate(() => {
    window.__glowed = new Set();
    new MutationObserver((ms) => ms.forEach((m) => m.target.classList.contains("hint") && window.__glowed.add(m.target.dataset.skill)))
      .observe(document.getElementById("pick"), { subtree: true, attributes: true, attributeFilter: ["class"] });
  });
  await kid.click("#readPick");
  await expect(async () => {
    expect(await kid.evaluate(() => window.__glowed.size)).toBe(await kid.locator(".topic").count());
  }).toPass({ timeout: 15_000 });
  // Loading the task fails: a button to try again, not only red text.
  await kid.route("**/api/game/next**", (r) => r.fulfill({ status: 503, body: "Server nicht erreichbar" }));
  await kid.locator(".topic", { hasText: "Uhr" }).click();
  await expect(kid.locator("#retry")).toBeVisible();
  await kid.unroute("**/api/game/next**");
  await kid.click("#retry");
  await expect(kid.locator("svg.clock")).toBeVisible();
  await expect(kid.locator("#retry")).toBeHidden();
  // Every game says what to do, the first time it comes up: written, spoken, ❓ repeats it.
  await expect(kid.locator("#howto")).toHaveText("Schau auf die Uhr. Dann tipp auf die richtige Antwort. Oder tipp auf 🎤 und sag es.");
  await expect(kid.locator("#explain")).toBeVisible();
  // Saying something that is not one of the answers: a gentle hint, the pictures stay.
  await expect(kid.locator("#choices")).not.toHaveClass(/locked/, { timeout: 10_000 });
  await kid.click("#say");
  await expect(kid.locator("#heard")).toContainText("Dall", { timeout: 15_000 });
  await expect(kid.locator("#choices")).not.toHaveClass(/locked/, { timeout: 10_000 });
  // Tap the first picture; after a miss, tap the highlighted right one (errorless learning).
  for (let i = 0; i < 8 && !(await kid.locator("#end").isVisible()); i++) {
    await expect(kid.locator("#choices")).not.toHaveClass(/locked/, { timeout: 10_000 });
    const first = kid.locator(".gchoice").first();
    await first.click();
    await expect(kid.locator(".gchoice.right")).toHaveCount(1);
    if (!(await first.evaluate((el) => el.classList.contains("right")))) {
      await expect(kid.locator(".gchoice.right")).toHaveClass(/hint/, { timeout: 10_000 }); // "Tipp drauf!": it glows
      await expect(kid.locator("#choices")).not.toHaveClass(/locked/, { timeout: 10_000 });
      await kid.locator(".gchoice.right").click();
    }
    await expect(kid.locator(".gchoice.right")).toHaveCount(0, { timeout: 10_000 }).catch(() => {});
  }
  await expect(kid.locator("#end")).toBeVisible({ timeout: 15_000 });
  await expect(kid.locator("#stars")).toContainText("⭐");
  await expect(kid.locator("#more")).toHaveClass(/hint/); // what to tap next glows
  await expect(kid.locator("#words")).toBeHidden(); // a clock round has no picture words
  // The end screen shows the round's picture words (listening, naming): a tap says the word.
  await kid.goto("/games.html");
  await kid.route("**/api/game/next**", (r) => r.fulfill({ json: { done: true, words: [
    { word: "Ball", emoji: "⚽", audio: "QkFMTA==" }, { word: "Pferd", emoji: "🐴", audio: "UEZFUkQ=" }] } }));
  await kid.locator(".topic", { hasText: "Zuhören" }).click();
  await expect(kid.locator("#words button")).toHaveText(["⚽Ball", "🐴Pferd"]);
  await kid.evaluate(() => { window.played = []; const p = window.play; window.play = (a) => { window.played.push(a); return p(a); }; });
  await kid.locator("#words button", { hasText: "Pferd" }).click();
  await expect.poll(() => kid.evaluate(() => window.played)).toContain("UEZFUkQ="); // Pferd's clip
  await kid.unroute("**/api/game/next**");

  // 👂 Nur hören: the games answered by tapping, no speaking games, no microphone button.
  await kid.goto("/games.html");
  await tab(kid, "Nur hören");
  await expect(kid.locator("#skills .topic", { hasText: "Uhr" })).toBeVisible(); // the tab is filled
  await expect(kid.locator("#skills .topic", { hasText: "Was ist das?" })).toHaveCount(0);
  await expect(kid.locator("#skills .topic", { hasText: "Erzählen" })).toHaveCount(0);
  await expect(kid.locator("#skills .topic", { hasText: "Schatten" })).toHaveCount(0);
  await kid.locator(".topic", { hasText: "Uhr" }).click();
  await expect(kid.locator("svg.clock")).toBeVisible();
  await expect(kid.locator("#say")).toBeHidden();
  await expect(kid.locator("#howto")).toHaveText("Schau auf die Uhr. Dann tipp auf die richtige Antwort.");
  // 🔇 Leise: games without sound, nothing spoken, no microphone button. The tab is remembered.
  await kid.goto("/games.html");
  await expect(kid.locator(".tabs [aria-selected=true]")).toContainText("Nur hören");
  await tab(kid, "Leise");
  await expect(kid.locator("#skills .topic", { hasText: "Schatten" })).toBeVisible();
  await expect(kid.locator("#skills .topic", { hasText: "Uhr" })).toHaveCount(0);
  await expect(kid.locator("#readPick")).toBeHidden(); // Leise: nothing speaks
  // The parent menu (Admin, Abmelden) opens only on a long press.
  await kid.locator("#gear").click();
  await expect(kid.locator("#logoutBtn")).toBeHidden();
  await kid.locator("#gear").click({ delay: 1200 });
  await expect(kid.locator("#logoutBtn")).toBeVisible();
  await kid.click("#closeMenu");
  await expect(kid.locator("#parentMenu")).toBeHidden();
  await kid.locator(".topic", { hasText: "Schatten" }).click();
  await expect(kid.locator(".big.shadow")).toBeVisible();
  await expect(kid.locator("#say")).toBeHidden();
  await expect(kid.locator("#again")).toBeHidden();
  await expect(kid.locator("#prompt")).toBeHidden();
  // The first time, the answer glows (a demo); tapping it colors the shadow.
  await kid.locator(".gchoice.hint").click();
  await expect(kid.locator("#silentBig")).not.toHaveClass(/shadow/);
  await expect(kid.locator(".gchoice.right")).toHaveCount(0, { timeout: 10_000 });
  for (let i = 0; i < 9 && !(await kid.locator("#end").isVisible()); i++) {
    await expect(kid.locator("#choices")).not.toHaveClass(/locked/, { timeout: 10_000 });
    const first = kid.locator(".gchoice").first();
    await first.click();
    await expect(kid.locator(".gchoice.right")).toHaveCount(1);
    if (!(await first.evaluate((el) => el.classList.contains("right")))) {
      await expect(kid.locator(".gchoice.right")).toHaveClass(/hint/, { timeout: 10_000 }); // no sound: it only glows
      await expect(kid.locator("#choices")).not.toHaveClass(/locked/, { timeout: 10_000 });
      await kid.locator(".gchoice.right").click();
    }
    await kid.waitForFunction(() => !document.getElementById("end").hidden || !document.querySelector(".gchoice.right"), null, { timeout: 10_000 });
  }
  await expect(kid.locator("#end")).toBeVisible({ timeout: 15_000 });
  await expect(kid.locator("#again")).toBeHidden();
  // "Muster": a row of pictures, the frame for the next one, the answer glows the first time.
  await kid.goto("/games.html");
  await tab(kid, "Leise");
  await kid.locator(".topic", { hasText: "Muster" }).click();
  await expect(kid.locator(".pattern .frame")).toBeVisible();
  await expect(kid.locator("#choices")).not.toHaveClass(/locked/, { timeout: 10_000 }); // after the beat
  await kid.locator(".gchoice.hint").click();
  await expect(kid.locator(".pattern .frame.filled")).toBeVisible();
  // "Paare finden": the cards are face up for a moment, then face down. The first time the page
  // turns up one pair itself. Two different cards turn back, a pair stays up. Three boards.
  await kid.goto("/games.html");
  await tab(kid, "Leise");
  await kid.locator(".topic", { hasText: "Paare finden" }).click();
  await expect(kid.locator(".mcard")).toHaveCount(6);
  await expect(kid.locator(".mcard.up")).toHaveCount(6); // the peek
  await expect(kid.locator("#choices")).toBeHidden();
  await expect(kid.locator(".dot")).toHaveCount(3);
  // While the page shows the first pair, a tap does nothing.
  await expect(kid.locator(".mcard.hint")).toHaveCount(1, { timeout: 10_000 }); // a card of the pair glows
  const first = await kid.locator(".mcard").evaluateAll((bs) => bs.map((b) => b.dataset.e));
  const notPair = first.findIndex((e) => e !== first[0]);
  await kid.locator(".mcard").nth(notPair).click();
  await expect(kid.locator(".mcard").nth(notPair)).not.toHaveClass(/up/);
  for (let board = 0; board < 3; board++) {
    if (board === 0) await expect(kid.locator(".mcard.found")).toHaveCount(2, { timeout: 15_000 }); // the shown pair
    else await expect(kid.locator(".mcard.up")).toHaveCount(0, { timeout: 15_000 });
    const es = await kid.locator(".mcard").evaluateAll((bs) => bs.map((b) => b.dataset.e));
    const found = await kid.locator(".mcard").evaluateAll((bs) => bs.map((b) => b.classList.contains("found")));
    if (board === 0) { // two different cards turn back; a third tap meanwhile does nothing
      const open = es.map((e, i) => i).filter((i) => !found[i]);
      const a = open[0], b = open.find((i) => es[i] !== es[a]), c = open.find((i) => i !== a && i !== b);
      await kid.locator(".mcard").nth(a).click();
      await kid.locator(".mcard").nth(b).click();
      await kid.locator(".mcard").nth(c).click();
      await expect(kid.locator(".mcard").nth(c)).not.toHaveClass(/up/);
      await expect(kid.locator(".mcard.up:not(.found)")).toHaveCount(2);
      await expect(kid.locator(".mcard.up:not(.found)")).toHaveCount(0, { timeout: 5_000 });
    }
    const done = new Set(es.map((e, i) => i).filter((i) => found[i]));
    for (let i = 0; i < es.length; i++) {
      if (done.has(i)) continue;
      const j = es.findIndex((e, k) => k > i && e === es[i]);
      done.add(i); done.add(j);
      await kid.locator(".mcard").nth(i).click();
      await kid.locator(".mcard").nth(j).click();
      await expect(kid.locator(".mcard").nth(j)).toHaveClass(/found/);
    }
    if (board < 2) await expect(kid.locator(".mcard.found")).toHaveCount(0, { timeout: 10_000 }); // the next board
  }
  await expect(kid.locator("#end")).toBeVisible({ timeout: 15_000 });

  // Naming: say the word; the written words are a help.
  await kid.goto("/games.html");
  await tab(kid, "Sprechen");
  // A question that is still being read can be cut short with "Sag es!": it listens at once.
  await kid.evaluate(() => {
    window.play = () => new Promise((resolve) => { currentSource = { stop: () => { window.__stopped = true; resolve(); } }; }); // a question that never ends
  });
  await kid.locator(".topic", { hasText: "Was ist das?" }).click();
  await expect(kid.locator("#say")).toBeVisible();
  await kid.click("#say"); // during the instruction: skips it, the question follows
  await expect.poll(() => kid.evaluate(() => window.__stopped)).toBe(true);
  await expect(kid.locator("#say")).not.toHaveClass(/listening/);
  await kid.evaluate(() => { window.__stopped = false; });
  await kid.waitForTimeout(500);
  await kid.click("#say"); // during the question: stops it and listens
  await expect(kid.locator("#say")).toHaveClass(/listening/);
  expect(await kid.evaluate(() => window.__stopped)).toBe(true);
  await kid.reload();
  await kid.locator(".topic", { hasText: "Was ist das?" }).click();
  await expect(kid.locator("#help")).toBeVisible();
  await expect(kid.locator("#choices")).toBeHidden();
  await kid.click("#help");
  await expect(kid.locator(".gchoice")).toHaveCount(2);
  await kid.goto("/talk.html");

  // Feedback from any page, with what was on screen.
  await kid.locator("#feedbackBtn").click();
  await kid.locator(".fb-dlg textarea").fill("Die Antwort war zu lang.");
  await kid.locator(".fb-send").click();
  await expect(kid.locator(".fb-dlg")).toContainText("Danke!");
  await admin.goto("/admin.html");
  await expect(admin.locator("#feedback")).toContainText("Die Antwort war zu lang.");
  await expect(admin.locator("#feedback")).toContainText("/talk.html");
  if (process.env.SCREENSHOTS) await kid.screenshot({ path: `${process.env.SCREENSHOTS}/feedback-talk.png` });

  // Photo of the day: the parent adds a photo, it becomes the first topic card and stays big.
  await admin.goto("/admin.html");
  const photoCard = admin.locator(".card", { hasText: "Till" });
  await photoCard.locator("[name=photo]").setInputFiles({ name: "zoo.png", mimeType: "image/png", buffer: Buffer.from(
    "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAFklEQVR4nGP8z8DAwMDAxMDAwMDAAAANHQEDasKb6QAAAABJRU5ErkJggg==", "base64") });
  await expect(admin.locator('.card img[src*="day-photo"]')).toBeVisible();
  await kid.goto("/talk.html");
  await expect(kid.locator(".topic").first()).toContainText("Foto");
  await expect(kid.locator(".topic .topic-photo")).toBeVisible();
  await kid.locator(".topic", { hasText: "Foto" }).click();
  await expect(kid.locator("#photo")).toBeVisible();
  await expect(kid.locator("#status")).toHaveText("Du bist dran!", { timeout: 15_000 });
  await admin.locator(".card", { hasText: "Till" }).locator("[data-act=deletePhoto]").click();
  await expect(admin.locator('.card img[src*="day-photo"]')).toHaveCount(0);
  await kid.goto("/talk.html");
  await expect(kid.locator(".topic").first()).toBeVisible();
  await expect(kid.locator(".topic", { hasText: "Foto" })).toHaveCount(0);

  await speechDetection(kid);
  await gameSpeechDetection(kid);
  await kid.goto("/talk.html");

  // Passkey login works after logout.
  // Logout sits in the parent menu, which opens only on a long press.
  await kid.locator("#gear").click({ delay: 1200 });
  await kid.click("#logoutBtn");
  await expect(kid.locator("#anon")).toBeVisible();
  await kid.click("#login");
  await expect(kid).toHaveURL(/games\.html/);

  // The parents download all data of the child, then delete the child (the name confirms it).
  await admin.goto("/admin.html");
  const tillData = admin.locator("#users .card", { hasText: "Till" });
  const [download] = await Promise.all([admin.waitForEvent("download"), tillData.locator("text=Herunterladen (JSON)").click()]);
  expect(download.suggestedFilename()).toMatch(/^yestill-Till-.*\.json$/);
  const exported = JSON.parse(require("fs").readFileSync(await download.path(), "utf8"));
  expect(exported.user.name).toBe("Till");
  expect(exported.transcript.map((l) => l.text)).toContain("Ich hab einen Dall.");
  await expect(admin.locator("#users .card", { hasText: "Papa" }).locator("[data-act=deleteUser]")).toHaveCount(0); // admins: no delete
  admin.once("dialog", (d) => d.accept("Tim")); // wrong name: nothing happens
  await tillData.locator("[data-act=deleteUser]").click();
  await expect(admin.locator("#err")).toContainText("Name stimmt nicht");
  admin.once("dialog", (d) => d.accept("Till"));
  await tillData.locator("[data-act=deleteUser]").click();
  await expect(admin.locator("#users .card", { hasText: "Till" })).toHaveCount(0);
  await expect(admin.locator("#feedback")).not.toContainText("Die Antwort war zu lang.");
  await expect(admin.locator("#err")).toBeEmpty();
  await kid.goto("/talk.html");
  await expect(kid).not.toHaveURL(/talk\.html/);
});

// tab switches the start page's tab (Leise, Nur hören, Sprechen).
async function tab(page, name) {
  await expect(page.locator("#skills .topic").first()).toBeVisible(); // the games are loaded
  await page.locator(".tabs button", { hasText: name }).click();
  await expect(page.locator(".tabs [aria-selected=true]")).toContainText(name);
}

// fakeMic replaces the microphone with generated input while window.__clip is set: Chrome's own
// fake microphone only beeps, which the speech detection rightly ignores.
async function fakeMic(page) {
  await page.addInitScript(() => {
    const real = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
    navigator.mediaDevices.getUserMedia = async (c) => {
      if (!window.__clip) return real(c);
      const ac = new AudioContext();
      await ac.resume();
      const sr = ac.sampleRate, seconds = window.__clip.seconds;
      const buf = ac.createBuffer(1, Math.round(sr * seconds), sr);
      const d = buf.getChannelData(0);
      for (let i = 0; i < d.length; i++) d[i] = (Math.random() * 2 - 1) * 0.004; // quiet room
      // Speech-like: syllables of 180 ms with 70 ms gaps, a voice-like tone.
      const speech = (from, to, amp) => {
        for (let i = Math.round(from * sr); i < Math.min(d.length, to * sr); i++) {
          const t = i / sr;
          if ((t - from) % 0.25 < 0.18) d[i] += amp * Math.sin(2 * Math.PI * 220 * t) * (0.6 + 0.4 * Math.sin(2 * Math.PI * 3 * t));
        }
      };
      for (const [kind, from, to, amp] of window.__clip.parts) {
        if (kind === "speech") speech(from, to, amp);
        if (kind === "click") for (let i = Math.round(from * sr); i < (from + 0.02) * sr; i++) d[i] += (Math.random() * 2 - 1) * amp;
        if (kind === "tv") for (let t = from; t < to; t += 2.8) speech(t, Math.min(to, t + 2.5), amp); // talks with short breaks
      }
      const src = ac.createBufferSource();
      src.buffer = buf;
      const dst = ac.createMediaStreamDestination();
      src.connect(dst);
      // Start when the page listens (not at getUserMedia), so set-up time does not eat the clip.
      // (The games page asks for the microphone only once it listens.)
      const go = () => (typeof state === "undefined" || state === "listening" ? src.start() : setTimeout(go, 1));
      go();
      for (const tr of dst.stream.getTracks()) {
        const stop = tr.stop.bind(tr);
        tr.stop = () => { stop(); ac.close().catch(() => {}); };
      }
      // Note: no echo cancellation, noise suppression or auto gain here, unlike a real microphone.
      return dst.stream;
    };
  });
}

// speechDetection plays generated "microphone" input into the talk page and checks which recordings
// are sent: a child who talks at once or after a while must be heard; a click, a TV or silence not.
async function speechDetection(page) {
  await page.goto("/talk.html");
  await expect(page.locator("#mic")).toBeVisible();
  let turns = 0;
  page.on("request", (r) => { if (r.url().includes("/api/turn") && r.method() === "POST") turns++; });
  // minSecs: the TV must be stopped by the 20 s "never pauses" rule, not by the 15 s wait for speech.
  for (const [name, clip, sent, minSecs] of [
    ["speech at once", { seconds: 9, parts: [["speech", 0, 2.5, 0.35]] }, true, 0],
    ["one word at once", { seconds: 9, parts: [["speech", 0.05, 0.55, 0.35]] }, true, 0],
    ["soft speech after a while", { seconds: 11, parts: [["speech", 2, 4.5, 0.12]] }, true, 0],
    ["a click at the start", { seconds: 20, parts: [["click", 0.05, 0, 0.9]] }, false, 0],
    ["a TV in the room", { seconds: 40, parts: [["tv", 0, 40, 0.2]] }, false, 18],
  ]) {
    await page.evaluate((c) => { window.__clip = c; }, clip);
    const before = turns;
    await page.click("#mic");
    await page.waitForFunction(() => state === "listening");
    const t0 = Date.now();
    await page.waitForFunction(() => state !== "listening", null, { timeout: 60_000 });
    const secs = (Date.now() - t0) / 1000;
    await page.waitForFunction(() => state === "idle", null, { timeout: 30_000 });
    expect(turns > before, `${name}: sent`).toBe(sent);
    expect(secs, `${name}: listened ${secs}s`).toBeGreaterThanOrEqual(minSecs);
  }
  await page.evaluate(() => { window.__clip = null; });
}

// gameSpeechDetection: the same clips for "Sag es!" in the games.
async function gameSpeechDetection(page) {
  await page.goto("/games.html");
  await tab(page, "Sprechen"); // with 🎤
  await page.locator(".topic", { hasText: "Uhr" }).click();
  await expect(page.locator("#say")).toBeVisible();
  let sent = 0;
  page.on("request", (r) => { if (r.url().includes("/api/game/spoken")) sent++; });
  for (const [name, clip, want] of [
    ["speech at once", { seconds: 9, parts: [["speech", 0, 1.5, 0.35]] }, true],
    ["a click at the start", { seconds: 9, parts: [["click", 0.05, 0, 0.9]] }, false],
    // Talking through the 8 s cap without a pause (the TV's 0.3 s breaks would make the end timing-sensitive).
    ["a TV in the room", { seconds: 12, parts: [["speech", 0, 12, 0.2]] }, false],
    ["soft speech after a while", { seconds: 9, parts: [["speech", 1.5, 3, 0.12]] }, true],
  ]) {
    await page.evaluate((c) => { window.__clip = c; }, clip);
    const before = sent;
    await expect(page.locator("#choices")).not.toHaveClass(/locked/, { timeout: 15_000 });
    await page.click("#say");
    await expect(page.locator("#say")).toHaveClass(/listening/);
    await expect(page.locator("#say")).not.toHaveClass(/listening/, { timeout: 15_000 });
    await expect(page.locator("#choices")).not.toHaveClass(/locked/, { timeout: 15_000 });
    expect(sent > before, `game: ${name}: sent`).toBe(want);
  }
  await page.evaluate(() => { window.__clip = null; });
}
