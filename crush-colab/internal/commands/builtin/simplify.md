# Simplify

Use when the user asks to simplify, clean up, or deduplicate code.

Steps:
1. Inspect `git diff` or the target files with `view`.
2. Remove duplicated logic by extracting small shared helpers, flatten deep nesting with early returns, and eliminate dead code.
3. Preserve all external behavior, edge-case guards, and public interfaces.
4. Run the relevant tests after editing and report exact results.
