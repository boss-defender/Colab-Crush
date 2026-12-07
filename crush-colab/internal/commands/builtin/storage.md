Use when the user asks where crush-colab keeps its work, or asks to keep the agent's files, context, prompts or sessions somewhere else.

## Default: everything stays in the project

When the user starts crush-colab from a terminal in `/path/to/project`, the
project directory is the workspace. Per-project state lives in:

    /path/to/project/.crush/
      crush.db        sessions, messages, prompts, context, todo state
      logs/           crush.log
      crush.json      project config (optional)
      .gitignore      ignores the directory in git

That is why `crush-colab -c` and `crush-colab --session <id>` can restore a
previous session: the database is in the project, not in a hidden global
folder. The agent's own files (code, documents, scratch work) go in the
workspace root unless the user names another directory.

## Moving the state

- At startup: `crush-colab --data-dir /path/to/store` (short form `-D`). The
  session database, logs, prompts and context are created there instead.
  `-c` and `--session` then read that directory, so keep using the same one.
- In config: set `options.data_directory` to an absolute path in
  `.crush/crush.json` (project) or the global config. Relative paths are
  resolved against the workspace.
- The workspace itself can be chosen with `--cwd /path/to/project`.

Do not move the database while crush-colab is running; the process already has
it open. Change the setting and restart.

## Writing outside the workspace

The file tools (`view`, `write`, `edit`, `glob`, `grep`) are confined to the
workspace root on purpose. When the user asks for work in another directory,
use `bash` with its `working_dir` parameter set to that directory, or create
the files there with absolute paths in a shell command. Ask before writing
outside the workspace if the user did not name the directory themselves.
