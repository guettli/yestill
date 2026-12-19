// Removes the run's database directory (see playwright.config.js).
const fs = require("fs");

module.exports = async () => {
  if (process.env.E2E_DIR) fs.rmSync(process.env.E2E_DIR, { recursive: true, force: true });
};
