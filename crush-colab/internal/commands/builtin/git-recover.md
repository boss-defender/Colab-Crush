# Git Recover

Use when work was lost, a commit/reset went wrong, or history needs repair.

1. Never run destructive commands without confirming the current state.
2. Inspect `git status`, `git reflog`, and `git stash list` first.
3. Prefer non-destructive recovery (`git reflog`, `git checkout <sha>`, `git stash`).
4. Explain the plan and exact commands before anything destructive.
5. Show evidence that the recovered state is correct.
