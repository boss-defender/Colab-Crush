# Node

Use for npm/pnpm/yarn, build, and lint tasks.

Detect the package manager from the lockfile. Use the scripts in package.json (`npm run <script>`) before guessing commands. Run type checking (`tsc --noEmit`) and the linter/formatter the project already uses. Do not delete lockfiles or node_modules unless asked.
