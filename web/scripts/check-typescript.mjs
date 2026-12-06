// Fails if the installed TypeScript is not 6.x. TypeScript 7 breaks vue-tsc
// and other tooling, and a bulk dependency update can pull it in silently.
import { createRequire } from 'node:module'
const require = createRequire(import.meta.url)
const { version } = require('typescript/package.json')
if (!version.startsWith('6.')) {
  console.error(`TypeScript ${version} is installed. This project requires 6.x (never 7). Run: pnpm add -D typescript@~6.0.3`)
  process.exit(1)
}
