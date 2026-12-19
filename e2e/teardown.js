// Removes the run's database directory (see playwright.config.js). It runs before the server is
// stopped; on Linux deleting the open database files is harmless. Only a directory this config
// created (yestill-e2e-…) is removed, never one that happened to be set in the shell.
const fs = require("fs");
const path = require("path");

module.exports = async () => {
  const dir = process.env.E2E_DIR;
  if (dir && path.basename(dir).startsWith("yestill-e2e-")) fs.rmSync(dir, { recursive: true, force: true });
};
