# History of the Rules

Newest first. Each entry: what changed, why, who decided.

## 2026-12-22: the first rule set of this repository

The server left homedeck for a repository of its own, to be rewritten in Go (owner's decision). The rules
were written for it at once, on the owner's instruction, after the pattern of `celeste-pos-dev` (its branch
`main_2` above all), which the owner named as the sample.

- **Universal modules** are those of the sample, with this repository's branch names. Compared with
  homedeck's they add: mechanical formatting, the opening comment of a code file, no magic values, entry
  points of a few lines. homedeck's rule "no comments by default" does not apply here.
- **Project modules** are new. Carried over from homedeck and binding as before: Telegram is read only, the
  privacy rules of the server, the team's models (lead on Opus at `high`, implementers on Sonnet at
  `medium`, owner, 2026-12-21), the merge into `main` on the owner's word, English files and Russian
  reports, the state of the project in the repository (Q73 item 6).
- **Taken from the sample, for the owner to confirm or reverse**: one assistant works alone by default, and
  subagents other than the two reviewers start only on request (homedeck's team mode was the default
  there); the reviewers start without asking; models are named by alias, not by version.
- **New**: the rules of the port (`project/17-go-port.md`).
