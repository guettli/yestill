// End-to-end tests: real browser, real server, fake AI providers (FAKE_AI=1),
// virtual passkey authenticator and Chrome's fake microphone.
const fs = require("fs");
const os = require("os");
const path = require("path");
const { defineConfig } = require("@playwright/test");

// A fresh database per run, below TMPDIR, so several users on one machine do not collide.
// Workers load this file too; they inherit E2E_DIR and E2E_PORT and create nothing.
process.env.E2E_DIR ||= fs.mkdtempSync(path.join(os.tmpdir(), "yestill-e2e-"));
process.env.E2E_PORT ||= "18081";
const port = Number(process.env.E2E_PORT);

module.exports = defineConfig({
  testDir: ".",
  timeout: 120_000,
  // No retries: the one big test starts with registering the first admin, and the server (started
  // once) keeps its database, so a retry can never pass.
  retries: 0,
  globalTeardown: "./teardown.js",
  use: {
    baseURL: `http://localhost:${port}`,
    permissions: ["microphone"],
    launchOptions: {
      args: ["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", "--autoplay-policy=no-user-gesture-required"],
    },
    trace: process.env.CI ? "retain-on-failure" : "off",
  },
  webServer: {
    command: "go run .",
    cwd: "..",
    url: `http://localhost:${port}/healthz`,
    reuseExistingServer: false,
    timeout: 120_000,
    env: {
      FAKE_AI: "1",
      ADMIN_SETUP_TOKEN: "e2e-token",
      SUMMARY_IDLE_SECONDS: "1",
      DB_PATH: path.join(process.env.E2E_DIR, "e2e.db"),
      LISTEN_ADDR: `127.0.0.1:${port}`,
      RP_ID: "localhost",
      RP_ORIGIN: `http://localhost:${port}`,
    },
  },
});
