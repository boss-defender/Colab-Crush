Use when several subagents must edit the same repository at the same time, or when an experimental change should not touch the user's working tree.

Crush's `agent` and `agent_dispatch` tools run subagents with the workspace's tools, so two writers editing the same files will collide. A git worktree gives each writer its own checkout, its own index and its own branch, while sharing the repository's object store.

Procedure:

1. Confirm the workspace is a git repository and the tree is clean enough to branch from: `git status --short`, `git rev-parse --show-toplevel`.
2. Create one worktree per writer **inside the workspace** so the file tools can reach it:

   mkdir -p .crush/worktrees
   git worktree add .crush/worktrees/<label> -b <label>

3. Brief each write subagent with the absolute path of its worktree and tell it to treat that directory as the project root. Keep the scopes disjoint even with isolation; it makes the merge reviewable.
4. When the writers finish, inspect each branch: `git -C .crush/worktrees/<label> status --short` and `git diff <base>...<label>`.
5. Merge or cherry-pick the branches one at a time, running the project's tests after each. Resolve conflicts in the main worktree, never inside a subagent's checkout.
6. Clean up only after the changes are merged: `git worktree remove .crush/worktrees/<label>` and delete the branch if it is no longer needed.

Rules:

- Never create a worktree outside the workspace root; the file tools are confined to it.
- One branch per writer, named after the subagent's label.
- Do not let two writers share a worktree.
- If the repository is dirty, ask before branching: uncommitted work belongs to the user.
- On a single-slot Colab server parallel writers queue on the GPU anyway; use isolation only when the work genuinely splits, not to look busy.
