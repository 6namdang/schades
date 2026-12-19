#!/usr/bin/env node
import { main } from '../src/cli.mjs';

try {
  main(process.argv.slice(2));
} catch (error) {
  console.error(`schades: ${error.message}`);
  process.exitCode = error.status ?? 1;
}
