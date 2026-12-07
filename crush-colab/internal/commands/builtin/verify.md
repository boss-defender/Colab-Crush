Use for a non-trivial change where "it compiles" is not enough: a feature, a refactor, a bug fix with edge cases, or anything the user will rely on.

This is a small deterministic pipeline. Each stage has an exit condition; do not skip ahead because the code looks right.

1. Plan

- Read the relevant files and tests. State the goal, the constraints and the files you expect to touch.
- List the verification commands you will run (build, vet, unit tests, a manual reproduction).
- If the user asked for a plan first, stop and wait for approval.

2. Build

- Make the smallest change that satisfies the plan. Keep unrelated cleanup out.
- Run the verification commands as you go; fix failures at the root cause.
- Add or update a test for the new behavior when the project has tests.

3. Verify adversarially

- Re-read the diff as a reviewer, not as the author. For each change ask: what input breaks this, what did I not update, what did I silently change?
- When the task is substantial, delegate a **read-only** review subagent (`agent` with `access: "read"`) and brief it to find failure scenarios, not to praise the change. Its independence is the point.
- Run the full suite, not only the tests near the change.
- Check the user-visible path end to end when one exists.

4. Report

State what changed, the exact commands run and their results, and any remaining limitation. Never claim a check you did not run.

Rules:

- A passing build is not verification.
- Do not weaken or delete a test to make it pass.
- If verification finds a real problem, go back to step 2; do not explain it away in the report.
