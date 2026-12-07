# Commit

Use when the user asks to commit, save work, or write a commit message.

Steps:
1. Run `git status` and `git diff` (and `git diff --staged`) to see exactly what changed.
2. Stage only the intended files; never `git add -A` blindly if there are stray files.
3. Write a concise conventional message: `type(scope): summary` and a short body.
4. Commit. Do not push unless the user explicitly asks.
5. Report the commit hash and the files included.
