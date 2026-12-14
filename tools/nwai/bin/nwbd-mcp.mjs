#!/usr/bin/env node
import { main } from "../src/mcp/server.mjs";

try {
  main(process.argv.slice(2));
} catch (err) {
  process.stderr.write(`\n✗ ${err?.message || err}\n`);
  if (process.env.NWAI_DEBUG) process.stderr.write(`${err?.stack || err}\n`);
  process.exit(1);
}
