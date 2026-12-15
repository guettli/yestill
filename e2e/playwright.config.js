// End-to-end tests: real browser, real server, fake AI providers (FAKE_AI=1),
// virtual passkey authenticator and Chrome's fake microphone.
const { defineConfig } = require("@playwright/test");

const port = 18081;

module.exports = defineConfig({
  testDir: ".",
  timeout: 120_000,
  retries: process.env.CI ? 1 : 0,
  use: {
    baseURL: `http://localhost:${port}`,
    permissions: ["microphone"],
    launchOptions: {
      args: ["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", "--autoplay-policy=no-user-gesture-required"],
    },
    trace: process.env.CI ? "retain-on-failure" : "off",
  },
  webServer: {
    command: `rm -f /tmp/yestill-e2e.db* && cd .. && go run .`,
    url: `http://localhost:${port}/healthz`,
    reuseExistingServer: false,
    timeout: 120_000,
    env: {
      FAKE_AI: "1",
      ADMIN_SETUP_TOKEN: "e2e-token",
      SUMMARY_IDLE_SECONDS: "1",
      DB_PATH: "/tmp/yestill-e2e.db",
      LISTEN_ADDR: `127.0.0.1:${port}`,
      RP_ID: "localhost",
      RP_ORIGIN: `http://localhost:${port}`,
    },
  },
});
