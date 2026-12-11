#!/usr/bin/env node
import { main } from "../src/cli.mjs";

main(process.argv.slice(2)).catch((err) => {
  console.error(`\n✗ ${err?.message || err}`);
  if (process.env.DEVAGENT_DEBUG) console.error(err);
  process.exit(1);
});
