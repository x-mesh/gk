# Changelog

All notable changes to gk will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

- For an SSH alias in the remote URL, gk runs `ssh -G` in the top directory of the worktree and with the variables set before the command, such as `ROLE=work ssh`, as git does. Before, a `Match exec` block of the SSH config could give gk another host than git.
- gk reads the options after an empty variable in `GIT_SSH_COMMAND` or `core.sshCommand`, such as `ssh $OPTIONAL -F file`.
- When an SSH command takes longer than 5 seconds, gk also stops the processes that the command started. This does not apply to Windows.

## [0.173.9] - 2027-01-03

### Fixed

- For an SSH alias in the remote URL, gk uses the SSH command of git from `GIT_SSH_COMMAND` or `core.sshCommand`. The options that can change the host apply, such as `-F` and `-o HostName`. If the command needs a shell, for example for `$(...)` or `;`, gk runs it with `sh` and adds `-G`, in the same way as git runs it for a fetch. Before, gk read only the default SSH config files.
- gk gives `ssh -G` the user and the port of the remote URL, so a `Match` block for them applies.
- An SSH alias with `github` in its name is not taken as GitHub when the SSH config gives it another host. Before, `git@github-lab:owner/repo.git` showed the GitHub repository of the same name, also when `github-lab` was `gitlab.com`.

## [0.173.8] - 2027-01-03

### Fixed

- The commands that read GitHub for the current repository, such as `gk pr`, `gk issue`, `gk dash` and `gk follow`, accept a remote whose host is an SSH alias without `github` in its name, such as `git@work:owner/repo.git`. gk asks `ssh -G` for the real host and opens no connection. A remote without a user, such as `work:owner/repo.git`, works too. Before, gk refused both.

## [0.173.7] - 2027-01-03

### Fixed

- The `gk dash` screen keeps the PRs when only their query fails, and the issues when only theirs fails. It shows the error and the time of the last good read above the rows, and reads again at the plain interval. Before, the rows vanished, and with the live checks on, the next read was a minute later.
- Rows that the `gk dash` screen kept from the last run, because the first read failed for the PRs or the issues, follow the live checks and have the conflict forecast. The saved result of an older gk is not used, so the first start after the update opens with `loading…`.

## [0.173.6] - 2027-01-02

### Fixed

- `gk rebase --plan` removes its `gk-rebase-*` temporary directory in every case. Before, it left the directory in the temporary directory of the system after a `--dry-run` with `--json`, a conflict, or an error.
- `gk sync` stops with the git error when it cannot catch up with `origin/<self>`, because git cannot compare the two or because an untracked file is in the way. Before, it skipped that step without a message, integrated the base without the commits on `origin/<self>`, and reported success. A branch that has diverged from `origin/<self>` is still skipped.
- `gk dash` stops waiting for the PRs and issues after 30 seconds. Before, a connection that stopped answering left `--json` waiting and the screen at `loading…` or at its last rows, where neither auto-refresh nor `r` read again. The screen also drops a connection that the network cut, for example during sleep, so the next refreshes work again.
- `gk dash` reports a repository that does not exist or that the token cannot see as an error. Before, it showed `none` for the PRs and issues, with the reason only in a note at the end, and `--json` had no `error`.
- gk finds the token of `gh auth login` when `gh` keeps it in the credential store of the system, which is the default of `gh`: it runs `gh auth token`, and shows the reason if that fails. It also finds the login in `$XDG_CONFIG_HOME/gh`. Before, gk read only `hosts.yml` in `$GH_CONFIG_DIR` or `~/.config/gh`, and `gk dash` and other GitHub commands reported that no token was set.
- `gk dash` in a repository lists your open PR that the search of GitHub does not have yet, for example right after you opened it. Before, the PR was in no list.

## [0.173.5] - 2027-01-02

### Fixed

- gk no longer leaves a worktree with staged deletions, or with a rebase that cannot finish, when that worktree takes a branch at the moment gk moves it. `gk merge --into`, `gk ship`, `gk refresh`, `gk pull --with-base`, `gk sync --fetch`, and the tracking repair of `gk doctor --fix` check the worktrees again after the move. If one took the old commit, they move the branch back and name the worktree. A `git checkout` that is still writing files in an existing worktree is not visible to gk, so that case remains.
- `gk refresh`, `gk sync --fetch`, and `gk doctor --fix` stop when a local branch gets a new commit while they update it. Before, they could overwrite that commit.

## [0.173.4] - 2027-01-02

### Fixed

- gk no longer reports that histories diverged when git cannot compare them, for example because an object is missing. `gk merge --into`, `gk ship`, `gk refresh`, `gk pull --with-base`, and `gk sync --upstream-only` now show the error of git. Before, they advised steps such as `gk sync` or `gk pull`, which do not fix it.
- `gk sync --fetch` and `gk sync --fetch-only` stop when git cannot compare the local base with `<remote>/<base>`. Before, they left the local base where it was without the reason, and `--fetch` integrated it without the fetched commits.

## [0.173.3] - 2027-01-02

### Fixed

- `gk init` writes the right `base_branch` when a local branch or a tag is called `origin/<branch>`. Before, it wrote `remotes/origin/<branch>`.
- `gk init` reads the name of a branch that another worktree has checked out. Before, it read `develop` as `+ develop`. Without `origin/HEAD` it then chose `main` as the base branch, it did not add `develop` to the protected branches, and a name such as `topic/x` put `+ topic` in the branch pattern.
- `gk worktree list` uses the default branch as the parent of a branch when a local branch or a tag is called `origin/<branch>`. Before, it named `origin/<branch>` as the parent.

## [0.173.2] - 2027-01-02

### Fixed

- `gk merge --into <branch>` no longer moves a branch that an unfinished rebase or bisect in another worktree uses. Before, it moved the branch, and `git rebase --continue` in that worktree then failed to update it. gk now refuses and names the worktree, as `git branch -f` does. `gk promote`, `gk land --to`, and the base branch of `gk ship` have the same check. If gk cannot read the worktrees, it stops instead of moving the branch.
- `gk sync --fetch` and `gk sync --fetch-only` no longer move the local base while another worktree uses it. Before, a worktree that had the base checked out then showed the fetched changes as staged changes that undo them, and a commit there reverted them. gk now leaves the local base where it is and names the worktree, and `--fetch` integrates `<remote>/<base>`. If gk cannot read the worktrees or update the base, both commands stop with an error.
- `gk sync --fetch` takes the fetched commits from the remote-tracking ref when a local branch or a tag is also called `<remote>/<base>`. Before, it took them from that branch or tag.
- `gk pull` and `gk refresh` use the remote-tracking ref when a local branch or a tag is also called `<remote>/<branch>`. Before, `gk refresh`, `gk pull --from`, and `gk pull` without a tracking branch took the commits of that branch or tag, and `gk pull` on a branch with an upstream failed to fetch.
- `gk sync` integrates the local base branch when a tag has the same name. Before, it integrated the tag, and could report that the branch was up to date. The stale-base warning also compares with the remote-tracking ref when a local branch or a tag is called `<remote>/<base>`.
- `gk sync` and `gk pull` find the upstream when local branches or tags are called both `origin/main` and `remotes/origin/main`. Before, `gk sync` skipped the upstream without a message, and `gk pull` said that the remote-tracking ref was missing.
- `gk refresh` skips a branch that another worktree has checked out, rebases, or bisects, and names the worktree. Before, it moved the branch, with the same damage as `gk sync --fetch`. The branch-tracking fix of `gk doctor --fix` also leaves such a branch where it is, and only sets its upstream.
- `gk pull --with-base` skips a base that an unfinished rebase or bisect in another worktree uses. Before, it moved the base, and that rebase could not finish.
- Two runs that move a branch in the same second no longer share one backup ref. Before, the run that lost the race deleted the backup of the run that won, and a move of `feat-a` overwrote the backup of `feat/a`.
- `gk timemachine` and `gk doctor` list every backup that gk writes. Before, they left out the backups of `gk merge --into`, `gk ship`, `gk follow`, `gk do`, and `gk commit --abort`.

## [0.173.1] - 2026-12-30

### Changed

- The screen of `gk dash` in a repository is live, as with `--org`: it asks GitHub for changes every second with conditional requests, and shows a changed PR or issue without waiting for the next refresh. After a PR changed, the screen also reads the merge forecast and the unreleased PRs again; as before, they use the commits that you fetched. The full read runs every minute while these requests cover every PR on the screen, and every 15 s if not, for example with more than 7 open PRs. With no change that is at most 180 GraphQL points an hour, where it was at most 720. In a repository that changes all the time it is at most 1090. The local branches, the worktrees, and the forecast are still read every 15 s, with no request to GitHub. A repository with issues turned off refreshes as before, because GitHub lists no changes for it. `--probe 0` turns the live checks off.

## [0.173.0] - 2026-12-30

### Added

- `gk ship` continues after a failed push. Run it again, and it publishes the release commit that it made: it creates the tag again if the tag is gone, and does the same pushes as a first run, without a second preflight. Before, the second run did not know about the first. It ran the full preflight again, and it wrote a second section for the same version in `CHANGELOG.md`. The plan shows a `Resume:` line, and the `--json` plan has `"resume": true`. ship continues only while HEAD is that commit. A run on another branch, or with another version or bump, stops with the error code `ship-release-pending`.

### Changed

- The screen of `gk dash --org` is live: it asks GitHub for changes every second, and shows a change without waiting for the next refresh. Each second it asks whether a PR or an issue of the org changed, and on every second check whether the checks of one PR on the screen changed. These are conditional requests: while nothing changed, GitHub answers `304`, and the request costs no rate-limit points. The screen then reads what changed directly, for 1 GraphQL point, and does not wait for the search. Before, the screen read everything every 15 s. In 29 minutes on the x-mesh org, with the old and the new screen side by side, the new screen showed each of 9 changes first: 8 of them from 0.5 s to 13.7 s earlier (median 8.5 s), and one that the old screen never showed. The full read now runs every minute while these requests cover every PR on the screen: at most 180 GraphQL points an hour with no change in the org, where it was at most 720. It runs every 15 s as before while checks are in progress on some PRs and not on others, with more than 7 open PRs on the screen, and after a change that only the search can place, such as a mention that an issue gets or loses. In an org that changes all the time, the screen so uses at most 1090 points an hour. With `--interval`, the full read keeps that period. `--probe <d>` sets how often the screen asks, and `--probe 0` turns the live checks off. A repository and an account that is not an org refresh as before.

### Fixed

- `gk ship` accepts its own `release: vX.Y.Z` commit in the `commit-lint` preflight step. Before, when you added a commit after a failed push, that commit failed the lint because `release` is not a default type, and ship tried to squash the commits of the release. A `release:` commit that you wrote yourself still has to pass the lint.
- After a failed push, `gk ship` no longer writes a second section for a version that `CHANGELOG.md` already has, also when commits were added in between.

## [0.172.1] - 2026-12-29

### Changed

- `gk watch` runs git only for the worktrees that changed. Before, each refresh read the branch and worktree lists of every repository and ran `git status` in every worktree. On a folder with 18 worktrees, a refresh with no change took 154 ms and 47 git processes, and takes 2.5 ms and no git process now. A refresh that scans every worktree took 156 ms and takes 89 ms. A worktree without a file watcher is scanned on the 12s heartbeat, or on `--interval` when that is longer, and no longer on the event of another worktree. A change that a watcher misses can take about a minute to show, and before it took 12 s. `r` reads everything again.
- The dashboard of `gk watch` draws before the first GitHub Actions reply, and the CI marks fill in when it arrives. Before, it waited up to 3 s for that reply.
- The screen of `gk dash` opens with the result of the last run in the same repository, marked `saved` with its time, until GitHub answers. Before, it stayed empty until then: on x-mesh/gk the PRs showed after about 1.3 s and show after 0.06 s now. A result older than 24 hours is not used, and `--json` and piped output never show a saved result. The result is in `gk-github-cache` in the git dir, in a file that only you can read.
- `gk dash` runs its local git reads next to the GitHub queries, and an auto-refresh reuses them while the refs and the git config are unchanged, for at most a minute. In a repository with no change, a refresh runs one `git status` for each worktree that has a branch checked out, where it ran about 25 git commands on x-mesh/gk before. `r` reads everything again.

### Fixed

- The live feed of a single worktree (`gk watch` and `gk status --watch`) shows an edit that lands within `--interval` of the last refresh as soon as the interval ends. Before, it dropped that edit, which then showed on the next 12s heartbeat: in one run a second edit showed after 11.7 s, and shows after 1.7 s now.

## [0.172.0] - 2026-12-23

### Added

- New config key `worktree.cleanup.delete_branches` (default `false`). When it is `true`, `gk worktree cleanup` deletes the branch of each worktree it removes, as if `--delete-branches` were passed. Before, cleanup left the branches, so merged branches piled up after each sweep. Under `-g` each repository reads its own `.gk.yaml`. `--keep-branches` keeps the branches for one run and cannot be combined with `--delete-branches`. gk still checks the branch against its merge target again before `git branch -D`.
- `gk branch clean` also checks a branch that is not merged into the base against its `gk-parent` and the base of its merged PRs. Before, it judged only against the base branch, so a repository that merges into `develop` needed `--base develop`, and `git branch -d` refused a stacked branch whose upstream is its parent branch. `--dry-run` prints `would delete: <branch> (merged into <ref>)`. Without a GitHub remote only `gk-parent` is used, and a failed PR lookup prints one warning.

### Fixed

- `gk worktree add -b <branch> --from <remote>/<base>` no longer sets the base as the upstream of the new branch. Before, a branch cut from `origin/develop` tracked `origin/develop`, so a plain `git push` or `git pull` in that worktree targeted `develop`. The first `gk push` now sets the upstream to the branch's own remote branch. A start point that is the same branch name on a remote (`-b fix/x --from origin/fix/x`) still tracks it. `gk worktree run` and the interactive `gk worktree add` create branches the same way.
- The raw-git hint for `git log A..B` stays quiet when the command has a flag that `gk log` lacks, such as `--no-merges`, `--merges` or `--stat`. Before, the PreToolUse hook answered `git log A..B --no-merges` with "use git-kit log A..B", which returns the merge commits too.
- `gk branch clean` checks a squash-merged branch again right before it deletes it. Before, it force-deleted the branch with the result of the earlier check. A commit added to the branch after that check, for example while the selection list was open, was lost. Now gk force-deletes the branch only when its merge target, or the base when it has none, still contains all of its work. Otherwise gk uses `git branch -d`, which keeps a branch with unmerged work, as for a merged branch.

## [0.171.1] - 2026-12-21

### Fixed

- `--help` no longer shows a value after a flag that takes none. A word in backticks in the help text of 13 on/off flags made the help print it as a value: `--create-remote gh` for `gk push`, and `--ahead gk push`, `--fetch git fetch`, and three more in `gk log`. Users and agents who copied `gk push --create-remote gh` got the error "'gh' does not appear to be a git repository", because git read `gh` as the remote. The affected flags are in `gk push`, `gk log`, `gk pull`, `gk ship`, `gk worktree`, `gk worktree rename`, `gk config setup`, and `gk agents hook`. A test now fails when an on/off flag gets a value name in its help again.

## [0.171.0] - 2026-12-17

### Added

- `gk worktree cleanup --detached` removes a detached worktree when a local branch, a tag, or a remote-tracking ref contains its HEAD commit, so no commit is lost. Before, cleanup kept every detached worktree, and only `-i` could remove them, one repository at a time. A detached worktree whose HEAD no ref contains is kept with the reason `detached-unreachable`, and one with a git operation in progress, such as a paused `gk bisect`, with the reason `in-progress`. The dirty and lock checks still apply, and with `--stale` the age is the last time HEAD moved in the worktree, not the age of the commit. The flag works with `-g`. The report now names a detached row `detached <commit>` instead of an empty `()`, and `--json` adds `head`. ([docs/commands.md](docs/commands.md#gk-worktree-cleanup))

## [0.170.1] - 2026-12-17

### Fixed

- `gk worktree cleanup -g` and `-i` no longer keep a worktree as unmerged when its branch was merged by a pull request into a branch other than the one gk compared it with. After the usual checks against the recorded parent or the default branch fail, gk reads the merged pull requests of the branch from GitHub and runs the same ancestor check and `git merge-tree` check against the base of each one. A row that passes shows `pr-base` in its reasons, and `--delete-branches` checks it against that base again before it deletes the branch. If the token is missing, the lookup fails, or the repository is not on github.com, the row stays unmerged with `pr-unchecked` and the line "merged pull requests not checked". If a merged pull request exists but the local refs do not hold the work, the row stays unmerged with `pr-unverified` and the line "a merged pull request exists but local refs do not hold it — fetch and run again". This also covers a base that is only a remote ref: gk uses `<remote>/<base>` first and the local branch next, and it does not fetch. `gk worktree list` does not read pull requests. ([docs/commands.md](docs/commands.md))
- `gk worktree add` records `gk-parent` when the base is a remote-tracking ref such as `origin/develop` and a local branch of the same name exists. Before, it recorded nothing for such a base, so `cleanup` compared the branch with `main`. A remote ref with no local branch of that name still records nothing, and `--dry-run` and the JSON preview follow the same rule. A worktree that was made before this change keeps no parent: set it with `gk branch set-parent`.
- `gk worktree cleanup` outside a repository reports the gk-managed worktrees of every project, as `-g` does, also when the working directory is on another file system than `/`, such as a tmpfs `/tmp`. Before, git stopped its search at that file system and named the mount point in its message, which gk did not read as "outside a repository", so the command failed with "not a git repository".

## [0.170.0] - 2026-12-01

### Added

- `gk status -v` tells how many local commits the upstream already holds by content when the branch has diverged from it, the state a squash-merged PR leaves: `↑25 all in origin/develop by content → gk reset` when the local side can be dropped, or `↑25: oldest 22 in origin/develop by content, 3 not → gk log --ahead` when a rebase would replay 22 of them. The line is in the DIVERGENCE section. gk checks the commits from the newest back, because the commits of one squash can each fail the check alone when they change the same lines. The check is the one that `gk branch clean` uses for a squash-merged branch, so it also finds a squash after which the upstream changed the same lines again, as a release commit does to a changelog. It costs one `git merge-tree` when the upstream holds everything, and one more for each commit made after those, up to 32, so a plain `gk status` does not run it, also with `status.density: rich`. ([docs/commands.md](docs/commands.md#divergence-section-rich-mode))
- `gk guard check` finds short and simple passwords with four new gk rules: `gk-url-credential` (`postgres://app:pw@host`), `gk-connection-string-password` (`Password=…;` and `?password=` in a JDBC URL), `gk-cli-password` (`sshpass -p`, `--password`, `PGPASSWORD=`, `mysql -p…`, `.netrc`, JAAS), and `gk-generic-password` (a key named only `password` in a configuration file). `gk-service-password` also knows Kafka, Elasticsearch, SQL Server, Cassandra, ClickHouse, Keycloak, Grafana, key stores, and admin and root keys. A value such as `changeme`, `${DB_PASSWORD}`, `{password}`, an environment variable name, or `process.env.X` is not reported. Of 51 test forms of a short password, the scan found 6 before and finds 41 now. On 143 local repositories, 90% or more of the findings of each rule had the form of a real credential. The rules apply to `gk commit` with AI too. ([docs/commands.md](docs/commands.md#gk-rules))
- `gk guard check` opens `.tar`, `.tar.gz`, and `.tgz` files, and the zip formats `.apk`, `.aar`, `.whl`, `.egg`, `.nupkg`, `.ipa`, and `.vsix`. It also opens an archive in an archive, such as a war in an ear, two levels deep, and it reports a finding there as `app.ear!web.war!WEB-INF/classes/app.properties`. It does not open the dependencies in the `lib` directories of a jar, war, or ear.
- `gk guard check` reads a file with a UTF-16 byte order mark as text, such as a PowerShell script. Git calls such a file binary, so the scan read none of it before.
- `gk guard check` scans the untracked files that are not ignored, and `--history` scans every stash entry, not only the newest one. For a stash that `--include-untracked` made, it also scans the unstaged edits.
- The config key `secrets.disable_rules` turns off secret rules by ID, such as `gk-generic-password`, in `gk guard check`, `gk push`, `gk ship`, and the AI commit gate. A notice counts the findings that it drops. The key `secrets.scan_beside_gitleaks` (default `true`, env `GK_SECRETS_SCAN_BESIDE_GITLEAKS`) turns off the gk scan next to the gitleaks binary. ([docs/config.md](docs/config.md#secretsdisable_rules))
- The config key `secrets.skip_paths` leaves out the secret findings in matching files, such as `public/vendor/**`, in `gk guard check`, `gk push`, `gk ship`, and the AI commit gate. A notice counts the findings that it drops. ([docs/config.md](docs/config.md#secretsskip_paths))

### Changed

- `gk dash` runs the merges of its conflict forecast at the same time, up to 8. With 20 open PRs on one base, the forecast before the first screen took 3.1 s and takes 0.6 s now, and each refresh after it takes 0.08 s instead of 0.36 s. The PR query reads the repository's merged PRs without their checks, which the dashboard does not show for a merged PR: on x-mesh/gk the query took 1.49 s and takes 0.96 s (median of 7).
- `gk push` and `gk ship` scan with the ruleset of `gk guard check`. Before, they used eight patterns of their own, and they pushed a Stripe key, a Slack webhook, a `DB_PASS` value, and a GitHub token on a line with the word "your" that `gk guard check` reported. They still skip test files. A push can now stop on a value that it let through before: add a `gitleaks:allow` comment on the line, or use `--no-verify`. The scan takes longer: on a first push of a history of 179 commits with many images, 7.5 s became 9.7 s.
- When a repo has `.gitleaks.toml` or `.gitleaksignore`, `gk guard check` still runs gitleaks, and now it also scans with the gk rules and opens the archives, which gitleaks does not do. Before, an empty `.gitleaksignore` dropped those findings with no notice. A notice says that gk added the scan, and `secrets.scan_beside_gitleaks: false` turns it off. A fingerprint in `.gitleaksignore` drops a gk finding too. The allowlists of `.gitleaks.toml` do not apply to the gk findings.
- With `--staged` and `--history`, `gk-service-password` reads the parent keys of a YAML password that are above the changed lines from the full file. Before, a `password:` line added under an existing `spring.datasource:` block was found only in the default scope. A file larger than 4 MiB is scanned by its changed lines alone, and a notice gives the count.
- `gk push` and `gk ship` skip the test modules of a Rust file, from the `#[cfg(test)]` that opens each one to the brace that closes it, as they skip a `_test.go` file. `gk-url-credential` skips a URL whose host is reserved for examples (`example.com`, `*.test`, `*.invalid`), and the gk password rules skip the stock test values `hunter2` and `s3cr3t`. On the commits of the last 90 days in 143 local repositories, a push stopped on 34 commits before and on 23 now. Each of the 11 commits that pass had its findings in a Rust test module or in a URL at an example host.

### Fixed

- `gk push` and `gk ship` read `push.secret_patterns`. The config key existed, but the scan never applied the patterns. A pattern that is not a valid regular expression now stops the push and names it.
- `gk guard check --staged` and `--history`, `gk push`, and `gk ship` skipped every line of a file after an added line that starts with `++ ` (it reads `+++ ` in the patch), such as `++ /dev/null`, because they read the line as a file header. The diff reader now counts the lines of each hunk from its header.

## [0.169.0] - 2026-12-01

### Changed

- The diff pane of `gk status --watch` and of the zoom of `gk watch` (`d`) shows the changed files as blocks. A block has the file and the function (`⏺ Update(path) › function`), a summary (`⎿  2 changed · 4 added`), and the diff with line numbers and a background on each added and deleted line. Before, the pane showed the hunks of one file. The `now` zone holds the block of the newest changed file and follows the feed. The `earlier` zone lists the other changed files, one row for each file. While the pane is open, the feed has a cursor: ↑ and ↓ move it, and the file under it opens as a second block. The newest change stays on screen while you read an older one. `tab` and `shift`+`tab` move the cursor to the nearest row that opens a different block, and `end` follows the feed again. An edited line shows one time, as it is now, with the new words marked. The row above it shows only the deleted words, each above the word that replaced it, as an editor shows a change in a line. If the line is longer than the pane, the start that did not change shows as `…`, so a change at the end of a long line is on screen. `v` shows the full old line (`┌-`) above the full new line (`└+`), and the config key `status.watch_diff_lines` (`compact` or `pair`) sets the form at the start. gk pairs the lines from the words that they share, which is a heuristic, and keeps the order of `git diff` if the lines share too little. gk reads the diff of the two open blocks at most, so the cost of the feed does not change. The key `f` (pin) is removed, because the cursor keeps a file on show. `tab` and `shift`+`tab` no longer pin the next file in path order. ([docs/commands.md](docs/commands.md#gk-status))
- The change feed of `gk status --watch` and of `gk watch` leaves out the untracked files that an editor keeps next to the file on edit: Vim swap files (`.name.swp`), backup copies (`name~`), Emacs lock and autosave files (`.#name`, `#name#`), and JetBrains safe-write files. Before, a repository that does not ignore them showed them as changes, and a swap file was the newest change with each key that you typed. The `LAST CHANGE` column, the file counts, the `file-changed` events of `--events`, and the `now` block of the diff pane leave them out too. The dirty counts of `gk watch` still include them, as `git status` does. A tracked file with such a name stays in the feed.
- The diff pane of `gk status --watch` and of the zoom of `gk watch` is open at the start if the terminal has 140 columns or more. Before, the pane was closed until you pressed `d`. On a narrower terminal the pane stays closed at the start, because below the feed it takes rows from the feed. `d` opens and closes the pane as before, and after you press `d` the width of the terminal does not change your choice. The new config key `status.watch_diff` sets the start: `auto` (the default), `always`, or `never`. `on` and `off` are the same as `always` and `never`, and a value that is none of these shows a warning in the header. While the pane is open, ↑ and ↓ move the feed cursor and do not scroll the feed, so on a wide terminal this is the default now. The pane adds one `git diff` of one file to a refresh that finds a change, and nothing to a refresh that finds none.

## [0.168.0] - 2026-11-25

### Added

- `gk local` checks many repos. Outside a git repo, it finds the repos below the current directory (depth 2) and checks each one with the `--all` rules: uncommitted files, commits on no remote, the stash, and every branch and worktree. `--scan DIR` and `--repos PATH` select the repos, and `--depth` sets the depth. The text view starts with the counts, such as `121 repos · 81 need action · 40 clean`, and lists only the repos with stranded work, in path order. A repo with one stranded row uses one line, and the color of its `●` marker gives the worst item: red for work that can be lost, yellow for uncommitted files only, grey for a repo that gk could not verify. A spinner on stderr shows the progress. On a directory with 121 repos, the check takes approximately 2.5 seconds: gk counts the unpushed commits of all branches with two git calls for each repo, not one call for each branch. gk checks each repo for at most 10 seconds, and a repo that it cannot check counts as not clean. `--json` gives `scope: "multi"`, `repos[]`, and `counts`. In agent mode (`GK_AGENT=1`), gk does not scan automatically: outside a repo it returns `not-a-repo` with the remedy `gk local --scan .`.
- `gk local --exit-code` exits 1 when the result is not clean, for a script or a handoff hook. Without the flag, the exit code does not change.
- `gk local` shows a paused rebase, merge, cherry-pick, revert, or bisect, such as `rebase 2/5 → gk continue`, and the paused operation makes the result not clean. `--json` adds `operation` and `resume`.

### Fixed

- `gk local --all` checks detached worktrees. Before, it walked only the branches, so it did not see a rebase in progress, which is detached: the edits in that worktree and the commits that only its HEAD reaches did not show, and the result could be clean. A detached row now shows them, with the label `N on no branch` for the commits.
- `gk local --all` marks the branches unknown when it cannot read their unpushed commits. Before, a failed read counted as 0 unpushed commits, and the branch could show as clean.

## [0.167.0] - 2026-11-24

### Added

- `gk guard check` colors its report in a terminal: the severity (`error` red, `warn` yellow, `info` faint), the file and line, the commit, the `verify:` status (`valid` red, `rejected` green, `unknown` yellow), and the hint. `--no-color` and output that is not a terminal stay plain. While it fetches and scans, a spinner on stderr names the step; it shows only when stderr is a terminal and not in agent mode.
- `gk guard check --reveal` prints the full value of each secret found below its finding, and adds it to `--json` as `secret`. Before, a finding showed only the first 4 characters. A value that spans lines, such as a private key, prints as an indented block, and a value with a control character prints quoted. The command warns on stderr that the values stay in the terminal or log. Agent mode (`GK_AGENT=1`) refuses `--reveal` before the scan, because its output goes to a model.
- `gk find` shows the evidence for each row: the added and removed lines that contain the query, the line of the message body that matches, and the path that matches. Before, a row showed only the tag, such as `[content]`, and the changed lines needed a `git show` on each commit. A commit shows at most three lines of each kind, two in agent mode, and `(+N more)` counts the remainder. On a terminal, added lines are green, removed lines are red, and the match is bold. gk reads the evidence only for the rows that it prints, after the ranking and `--limit`: on the gk repository, 20 rows add approximately 0.08 seconds. `--oneline` prints the rows only. The JSON output adds `evidence` and `evidence_more` to each match.
- `gk find` masks the secrets in the evidence, because a removed line can contain a key that is no longer in the tree. The mask uses the built-in `gk guard` ruleset without its path allowlists, so a value that the ruleset does not detect prints as it is. When gk masks a line, the output ends with the count, such as `2 lines masked · --reveal prints the values`, so a result with no secret and a result with a masked secret do not look the same. `--reveal` prints the lines without the mask and gives a warning on stderr with the count of those lines. If no line contains a secret, gk says that the output is the same. Agent mode (`GK_AGENT`) refuses `--reveal`, because its output goes to a model.
- The PRs section of `gk dash` shows `others`: the open PRs of other authors with no review requested from you, below your PRs and the review requests. Before, the section showed only `mine`, `review`, and `cleanup`, so a PR that a bot account opened did not show anywhere. In a repository the rows come from the open PRs that gk dash already read, at no cost. With `--org` one more search reads them, and one refresh costs 3 GraphQL points instead of 2, the same as in a repository.
- `gk status --watch` and the zoom of `gk watch` (`w`) have a diff pane. Press `d` to show the uncommitted diff of the newest changed file next to the feed: on the right if the terminal has 140 columns or more, and below the feed if the terminal is narrower. `f` pins the file on show, `tab` and `shift`+`tab` step through the changed files, and `Ctrl-D` and `Ctrl-U` scroll the diff. While the pane follows the feed, a new change in the file on show moves the pane to the hunk that changed. gk reads the diff of that one file only while the pane is open, and only when the file or HEAD changes, so the cost of the feed does not change.

### Changed

- Every spinner of gk also stays off when `CI` is true (a CI job can give gk a terminal with `docker run -t` or `script`, and the frames then fill the log), when `TERM=dumb`, in agent mode (`GK_AGENT=1`), and with `--debug`. Before, only a stderr that is not a terminal turned a spinner off, and only some AI commands checked `--debug`. `CI` reads `0`, `false`, `no`, and `off` as false, as the interactive prompts do. `NO_COLOR` still removes only the color.
- The `content` search of `gk find` uses `git log -G` with the query as a literal string. Before, it used `git log -S`, which counts the query in each file, so it did not find a commit that changed the remainder of a line and kept the query. A commit that changed `API_KEY=` to `API_KEY=<value>`, or removed that value, did not show, because the name was in the file one time before the commit and one time after it. Now each commit that adds or removes a line with the query shows. That set includes all the commits that the search found before in text files. `-G` does not search binary files. One `git log -G` call makes the diff of each commit on one core and is slower than `-S` when the query is rare: on the gk repository (1,197 commits), approximately 0.6 seconds against 0.2 seconds. gk thus reads the list of commits from `git rev-list` and gives the commits in chunks to `git log --no-walk -G` processes that run at the same time, one for each core. It starts with the newest commits and stops when it has sufficient matches. The result is the same as that of one call.

## [0.166.0] - 2026-11-23

### Changed

- The `gk dash` screen refreshes every 15 s by default, and `--interval` accepts 15 s as the minimum. Before, both were 30 s. One refresh costs 3 GraphQL points in a repository and 2 with `--org`, so the default uses at most 720 of the 5000 points that a token has for each hour. The documentation said that one refresh costs up to 7 points, which was more than the queries cost.
- `gk context --include=release` leaves `unreleased_count` out of the JSON when it did not compare HEAD with the release branch: HEAD is on the base branch, or the remote-tracking base ref does not exist. Before, the field was `0` in that case, and a reader could take it for "nothing unreleased" while `commit_count` showed commits after the tag. When the comparison runs, `unreleased_count` is present as before, also when it is `0`.
- The `Unreleased` summary of `gk dash --org` does not show a repository whose commits after the tag, on each branch, are all `docs`, `chore`, `ci`, `test` or `style` commits without a breaking change or a dependency update (scope `deps` or `deps-dev`). The header shows the count of these repositories as `<n> repos docs/chore only`, and the commit and PR totals do not include them. `--json` keeps them in `items` with `no_release_changes`, and counts them in `no_release_repos`. If GitHub returned fewer commits than the branch has after the tag, or a commit subject is not in Conventional Commits form (a merge commit, for example), the repository shows as before.

## [0.165.0] - 2026-11-23

### Added

- `gk branch list --merged --base <branch>` and `--unmerged --base <branch>` judge against that branch, like `gk branch clean --base`. Before, the listing always used `base_branch` or the remote's default branch, so it disagreed with `gk branch clean --base develop` about which branches were merged. `--base` without `--merged` or `--unmerged` fails.
- `gk dash` shows an `Unreleased` section: the PRs that are merged but are not in a release. For the release branch and for each base branch of the merged PRs, it lists the PRs merged into `<remote>/<branch>` after the latest tag on that branch. It reads the first-parent commit subjects that GitHub writes, so it does not depend on the branch that is checked out. A PR that GitHub merged after the last fetch shows as not in the local repository, with `gk dash --fetch` as the next step. `--json` has the same data in `unreleased`.
- `gk dash --org` shows an `Unreleased` summary: one row for each of the 20 most recently pushed repositories that has commits after its latest tag, with the range, the count of commits, and the count of merged PRs. It compares the default branch and `develop` with the tag in one more GraphQL query, and uses no local repository. The query took 1.6 to 2.6 s on an account with 40 repositories, and 3.6 to 8.7 s on three large orgs. On the screen the PRs and issues show first and the summary fills in when its query ends. Auto-refresh repeats that query only every 5 minutes, because it costs 13 GraphQL points. `--json` has the data in `unreleased_repos`.
- `gk dash` shows an `Activity` line: the PRs opened, the PRs merged, and the commits of each of the last 7 days, with the total and one block for each day. A day is a day in the local time zone. One GraphQL query of 1 point reads the PR counts. A repository counts its commits from the local repository, on the branches that PRs merge into. `--org` counts the commits on the default branches with the commit search of GitHub, one search for each day at the same time, which took 0.5 to 0.75 s on accounts of 40 to 174 repositories. If the search is rate-limited, it counts the 30 most recently pushed repositories with one query of 1 point, which took 3.2 to 4.2 s. On the screen these counts fill in after the PRs and issues, and auto-refresh repeats their queries only every 5 minutes. `--json` has the data in `activity`.
- The `Unreleased` header of `gk dash` shows totals. In a repository it adds the count of all commits after the tag. With `--org` it shows the count of repositories and the totals of their commits and PRs, with a `+` when the PR total is a minimum.
- `gk context --include=release` returns `pr_count` and `prs`: the pull requests merged in the unreleased range, with the number, the title, and the commit of each. Before, the section listed commits only, and a squash-merged PR had no merge commit to count.

### Changed

- The `gk dash` screen starts with auto-refresh on. Before, it read one time and waited for `w` or `--watch`. `w` still turns it off or on, and `--watch=false` starts with it off. With the default 30 s interval, a screen that stays open uses at most 840 of the 5000 GraphQL points that a token has for each hour.
- `gk branch list --merged`, `--unmerged`, and `gk branch clean --squash-merged` read the base history once for all branches whose merge with the base conflicts, instead of once per branch. A test repository with 30 such branches and 600 later base commits took 2.1 to 2.6 s instead of 5.2 to 5.8 s for `gk branch list --merged`, and 5.2 s instead of 8.7 s for `gk branch clean --squash-merged --dry-run`, with the same branches listed. With the heads of 15 merged PRs of this repository checked out as branches, `gk branch list --merged --base main` took 0.8 s instead of 1.4 s and listed the same 15. A squash commit that also changes another conflicting branch's paths is hashed again with the branch's own paths, so it matches as it did before.
- `gk dash` reads the unassigned issues of the repository from its issue list, not from a `no:assignee` search. The issue query took a median of 1.2 s instead of 2.0 to 2.2 s on `cli/cli` and `golang/go`. `gk dash` in this repository took a median of 1.4 s instead of 1.7 s. When more than 20 issues have no assignee, the screen shows the 20 most recently updated.

### Fixed

- `gk worktree add <path> <branch>` checks out a branch that exists only as a remote-tracking ref, such as `origin/<branch>` after a fetch. It creates the local branch to track that ref, as `git worktree add` does. Before, gk stopped with `worktree-ref-not-found`, although the help says a remote-tracking branch is accepted. If the branch is on several remotes, `checkout.defaultRemote` picks one. Without it, the add stops and names the candidates.
- `gk branch clean --remote` prunes the configured remote. Before, the bool flag replaced the `remote` config value with `1`, so clean ran `git remote prune 1` and stopped with an error before it cleaned any branch. A bool flag no longer overrides the `remote` or `base_branch` config value. A string flag such as `gk reset --remote <name>` still overrides it.
- `gk branch clean --dry-run` shows `skip: <name>` for a candidate that `--yes` does not delete, such as a remote-only branch from `--include-remote`. Before, the dry run showed `would delete` for these branches, but `--yes` kept them.

## [0.164.0] - 2026-11-17

### Added

- `gk branch clean --base <branch>` judges merged branches against that branch instead of `base_branch` or the remote's default branch. Without `base_branch`, the base was always the remote's default branch (`main`), so a branch merged into `develop` was not cleaned up until the next release.

### Fixed

- `gk branch clean --squash-merged` and `gk branch list --merged` find a squash-merged branch when a later commit on the base changed the same lines, for example a release commit that edits `CHANGELOG.md`. The merge-tree content check reported such a branch as a conflict, so it stayed listed as unmerged. When the merge conflicts, gk now compares the patch-id of the whole branch change with the base commits that touch the same paths, without writing objects. On this repository it found 8 of 9 leftover branches, each matching a merged PR whose head is the branch tip; the ninth had commits past its merged PR. `gk branch list --merged` took 1.4 s instead of 0.4 s there, for the 9 branches that conflict.

## [0.163.0] - 2026-11-17

### Added

- `gk dash` shows the open PRs and issues that involve you in the current repository, or in an org with `--org`. Each PR row has the review verdict, the CI state, the local branch and its worktree, and the next action with the gk command to run. A forecast shows which open PRs conflict with their base or with each other, from `git merge-tree` on the remote branches of the last fetch. In a terminal it opens a screen that reads once; `w` turns auto-refresh on or off, and `--watch` starts with it on. Piped, in agent mode, or with `--json` it prints one snapshot. `github.dash.review_context` names a commit status to use as the review verdict when a repository has no review rule. gk dash only reads: it sends two GraphQL queries of about 7 points and changes no ref, index, or worktree, except that `--fetch` runs `git fetch` and so updates the remote-tracking branches.

### Changed

- `gk guard check` reads the committed `.jar`, `.war`, `.ear`, and `.zip` archives with a 512 MiB delta base cache in each git process, instead of the 96 MiB git default. The versions of a jar are stored as deltas of each other, and with the small cache git rebuilt the same bases again. `--history` on a repository with 192 jars of 14 GB took 16.1 s instead of 21.8 s, and it used up to 1.0 GB more memory. On three other repositories the time and the memory did not change, and on all four the output did not change. If your git config sets `core.deltaBaseCacheLimit`, gk uses your value.

### Fixed

- `gk guard check --history` scans what a merge commit adds while it resolves a conflict. A plain `git log -p` shows no patch for a merge commit, so a secret added only in the resolution was not found. The scan now passes `--remerge-diff`. On a repository with 625 merge commits, `--history` took 5.1 s to 5.7 s instead of 4.7 s to 4.9 s, and the output did not change.
- `gk guard init` writes `.gk.yaml` in the repository root when you run it in a subdirectory. It used the current directory, so it created `pkg/foo/.gk.yaml`.
- `gk guard init --force` copies the old `.gk.yaml` to `.gk.yaml.bak.<unix time>` before it writes the scaffold. `.gk.yaml` is the shared project config, and `--force` replaced it without a copy. If a backup with that name exists, the command fails and changes no file.
- `gk guard init --force` writes the scaffold to a temporary file and renames it over `.gk.yaml`. It truncated the file in place, so a failed write left the project config empty or half written. The docs now give the backup path with `--out` as `<file>.bak.<unix time>`.
- `gk guard init` writes through a symlinked `.gk.yaml` whose target does not exist yet, and creates the target. After the scaffold write became a rename, it replaced such a link with a regular file. A chain of up to 40 symlinks resolves, and a longer chain or a loop at `.gk.yaml` fails and the link stays.
- If the repository has `.gitleaks.toml` or `.gitleaksignore`, or `GITLEAKS_CONFIG` or `GITLEAKS_CONFIG_TOML` is set, but gitleaks is not installed, the notice of `gk guard check` says that this config was not applied. It said only that gitleaks was not installed.
- In the default scope, `gk guard check` scans a tracked text file at an archive path, such as a `notes.zip` that is not a zip file, as text and does not report it as an archive. It also reported `archive not scanned: zip: not a valid zip file`, which is a `warn`, so the check exited 1. `--staged` and `--history` already scanned such a file as text only.
- In the default scope, `gk guard check` no longer reads a tracked archive over 512 MiB, and it reads only the first 8000 bytes of a binary file that is not an archive. It read each file whole. The peak memory of a scan of the tracked files was 90 MiB to 99 MiB instead of 109 MiB to 135 MiB on one repository, and 63 MiB to 66 MiB instead of 80 MiB to 85 MiB on another, with the same output. A text file is still read and scanned whole.
- In the default scope, `gk guard check` scans a tracked text file over 512 MiB at an archive path, such as a large `notes.zip` that is not a zip file, whole as text. After the change that stopped reading large archives, it scanned no content of such a file and reported only `archive not scanned`. It still reports that notice, and it still does not read a binary archive over 512 MiB.
- `gk guard init` and `gk init` no longer scaffold a `policies:` block or `.gk/allow.yaml` examples; config loading does not read those keys yet. The template documents `gitleaks:allow` for intentional findings. Secret finding hints point at the same marker instead of a non-existent allow list.
- An archive that the built-in `secret_patterns` scan does not open, because it is over 512 MiB or is not a valid zip, is a `warn` violation in the default scope and `--staged`, and an `info` violation in `--history`, so a corrupt jar deep in the history does not fail every check. An archive with only some files unread stays `info`.
- `gk guard check --history` now reports the introducing commit on each finding in human output (short SHA) and in JSON (`commit`), for both the built-in scanner and gitleaks.

### Removed

- Dead `policy.Default` registry, unused `Input.PushRange` handling in `secret_patterns` (never set outside tests on develop; push still scans unpushed commits via `scanCommitsToPush` in `gk push`), and v0.9 MVP wording in guard help and docs.

## [0.162.0] - 2026-11-16

### Changed

- The secret scan of `gk push` and `gk ship` is faster on large pushes. A first push of a history with a 1.47 GB patch took 31 s instead of 253 s, and one with a 380 MB patch took 10 s instead of 76 s. The scan tries each built-in pattern only where its literal, such as `AKIA` or `token`, occurs. It also leaves the `.jar`, `.war`, `.ear`, and `.zip` files out of the patches, as `gk guard check` does, because git decompressed each archive only to print `Binary files differ`. On a history with many committed jars, the scan took 0.01 s instead of 67 s. On 16 repositories the findings did not change. A text file with one of these extensions, which is not an archive, is no longer scanned.
- `gk guard check` is faster on large histories. A rule such as `generic-api-key` has no limit on the length of a match, so gk searched the whole text of a hunk with it whenever the hunk had one of its keywords. When the part of the rule before its keyword has a limit, gk now searches only from that many bytes before each keyword. `--history` on the repository with the 21.9 GB patch took 56 minutes instead of 83 minutes, and on two other repositories it took 125 s instead of 259 s and 62 s instead of 90 s. On 12 repositories the output did not change.

## [0.161.0] - 2026-11-15

### Fixed

- `gk guard check` reports a rule that cannot run once, as the `rule_error` entry. It also printed the failure as a `rule error: ...` text line on stderr, so the human output showed it twice, and under `GK_AGENT=1` stderr had text that is not an envelope.

## [0.160.0] - 2026-11-15

### Fixed

- With `GK_AGENT=1`, `gk guard check` reports a warning or an error in one envelope with `state: "blocked"`. The result on stdout had `state: "ok"`, and a second envelope with `state: "error"` and the code `unknown` followed it on stderr. The exit codes do not change.

## [0.159.0] - 2026-11-15

### Fixed

- `gk guard check --history` no longer runs out of memory on a history that adds large generated files, such as committed source maps and JavaScript bundles. gk read the whole patch of each group of commits before it scanned the patch. On a repository with 255 commits and a 21.9 GB patch, `--history` stopped at a 16 GB memory limit after 24 seconds. gk now reads the patch in batches that end between files, and the batches that are read at the same time share 1 GiB. A finding now keeps a copy of its file path and values, so a batch is freed after its scan. The same repository finished with a peak of 5.9 GB. `--staged` and the push range read their patches the same way. On 11 other repositories the output did not change, and the time changed by 1.5% or less.
- `gk guard check` exits with code 2 when it reports an error, as its help and `docs/commands.md` say. It exited with code 1 for an error and for a warning, so a script could not tell them apart. A warning still exits with code 1. The output does not change.

## [0.158.0] - 2026-11-14

### Added

- `gk guard check` and the secret gate of `gk commit` find a password whose key names a database or another service, with the new rule `gk-service-password`. Examples are `ENV DB_PASS='...'` in a Dockerfile, `MYSQL_ROOT_PASSWORD=` in an env file, `REDIS_PASSWORD`, and `spring.datasource.password` in a properties file inside a jar. `generic-api-key` did not report these passwords when they were shorter than 10 characters, had an entropy of 3.5 or less, or had a key with `pass` and no `password`. gitleaks does not have this rule, so gk can report findings that gitleaks does not. The rule does not run when a gitleaks config makes gitleaks scan instead.
- In a YAML file, `gk-service-password` also reads a password key with the keys of its parents in front, so `password` under `spring:` and `datasource:` counts as `spring.datasource.password`. This finds the database passwords in `application.yml` files, also inside committed jars. A patch shows only the changed lines, so in `--staged`, the push range, and `--history` the rule sees only the parents that the same hunk adds. The gitleaks rules do not read these lines.

## [0.157.0] - 2026-11-14

### Changed

- `gk guard check` leaves the `.jar`, `.war`, `.ear`, and `.zip` files out of the patches of `--staged`, the push range, and `--history`, because the archive scan reads them. Git decompressed each archive in full only to print `Binary files differ`. On seven repositories with many committed jars, `--history` took 8.5s to 36.9s instead of 18.1s to 58.0s, with the same output.
- In `--staged`, the push range, and `--history`, a file at an archive path that is text and that does not open as a zip file, such as a Git LFS pointer, is now scanned as one text file. Before, gk scanned the added lines of its patch, and the archive scan reported it as an archive that is not a valid zip or skipped it as an LFS pointer. A secret in such a file is now reported for each version of the file that has it.

## [0.156.0] - 2026-11-14

### Added

- `gk guard check --verify` also checks Slack tokens with `auth.test` and GCP API keys with the Discovery API. These are bearer values, so gk sends the token or key to `slack.com` or `googleapis.com`. gk sends them only in headers and does not follow redirects. AWS keys are still signed and not sent. Slack findings show the workspace ID, name, and URL, and the user ID and name. A GCP key that exists but whose restrictions block the call is `valid`, and the code names the restriction. gk reports `rejected` only when the issuer says that the credential is invalid, revoked, or expired, and for Slack only for bot (`xoxb-`) and user (`xoxp-`) tokens. gk does not check Slack webhook URLs or refresh tokens, because the checks for them post a message or rotate the token. Some Slack rules match only the start of a long token, so gk now checks the full token on the line.
- `gk guard check --verify` also checks OCI API signing keys. gk checks a `private-key` finding if an OCI profile in the scanned content (a config file, Terraform variables, or `OCI_CLI_*` variables) has the fingerprint of the key. gk calculates the fingerprint from the key, so the profile and the key can be in different files or commits. gk sends an Identity `ListApiKeys` request for the user of the profile. The key signs the request and is not sent. A response that lists the fingerprint is `valid`, with the tenancy OCID and the user OCID. A 401 response with the OCI code `NotAuthenticated` is `rejected` if exactly one profile names the key. OCI sends the same 401 if the tenancy is not subscribed to the region of the profile, so `rejected` does not prove that the key is deleted. The status is `unknown` if several profiles name the key, or if the response shows that the client clock is wrong. gk checks only the commercial realm (`oc1`) and does not read a key that has a passphrase. A private key that no profile names gets no `verify:` line.
- The `--json` `verification` object has new fields: `provider` (`aws`, `slack`, `gcp`, or `oci`), and for Slack `identity` (the user ID), `identity_name` (the user name), `account_name` (the workspace name), and `url` (the workspace URL).
- `gk guard check` opens the `.jar`, `.war`, `.ear`, and `.zip` files in its scope and scans the files in them, in the default scope, `--staged`, the push range, and `--history`. A finding in an archive has the path `app.jar!BOOT-INF/classes/application.yml`, as gitleaks reports it. An archive over 512 MiB, an archive that is not a valid zip, and an archive with files that could not be read get one `info` violation each and do not fail the check. A Git LFS pointer is skipped. gk does not open an archive inside an archive, tar or gzip files, or any archive when a gitleaks config makes gitleaks scan instead. On repositories with many committed jars, `--history` takes longer: 36.6s instead of 14.6s on one with 192 jar versions.
- `gk guard check --archive-readers N` sets how many `git cat-file` processes read the committed archives in `--staged`, the push range, and `--history`. The default is 2. Each process holds the archive that it rebuilds in memory, so more processes are faster and use more memory.

### Changed

- An existing `gk guard check --verify` command now also sends the Slack tokens and GCP API keys that it finds to `slack.com` and `googleapis.com`. Before, it checked only AWS keys, and it sent no credential value.
- The `--verify` summary now counts credentials for each provider, for example `verify: checked 3 credential(s): AWS 1 valid; Slack 2 rejected`. Before, it counted only AWS keys.
- The embedded engine also matches the global path allowlist against the path inside an archive, as gitleaks does, so `site.zip!node_modules/...` is skipped.
- The embedded engine is faster. A rule whose regex proves that every match contains one of its keywords now searches only the text around those keywords. The history scan of 38 repositories took 1,132s instead of 2,829s, with the same findings.

### Fixed

- `gk guard check` now fails when a rule cannot run. In a directory that is not a git repository, or in a bare repository without `--history`, the secret scan did not run, but the command printed `no violations` and exited with code 0. Now the report has one `error` violation with the rule ID `rule_error` for each rule that fails, in the human output, in `--json`, and in agent mode. The `pre-commit` hook runs `gk guard check --staged`, so it now stops a commit when the scan cannot run.
- The embedded engine now reports the findings that gitleaks 8.30.1 reports. It dropped every generic finding on a line where a specific rule matched, but gitleaks drops one only when the specific secret contains it. It also did not decode base64, hex, percent, and unicode escapes before matching, so it missed secrets such as an AWS key in the data of a Kubernetes Secret. On 165 repositories gk and gitleaks now report the same 5,725 findings.

## [0.155.0] - 2026-11-13

### Added

- `gk guard check --verify` checks whether the AWS access keys that the scan finds are live. gk pairs each key ID with a secret access key on the same or nearby lines and sends an STS `GetCallerIdentity` request for each distinct key, with at most three requests when several nearby values can be the secret. The secret signs the request but is not sent. Each finding gets a status: `valid` with the account ID and ARN, `rejected`, `unknown`, or `unverifiable` when no secret or session token was found. The status does not remove a finding or change its severity. `--verify` cannot run with `--staged`, so the pre-commit hook makes no network calls.

## [0.154.0] - 2026-11-10

### Fixed

- `gk guard check` no longer reports `no violations` when gitleaks fails. gitleaks 8.30.1 on macOS rejected `--report-path /dev/stdout` and exited 1, and gk read that exit code as "findings" with an empty report. The scan never ran, but the result said the history was clean. gk now gives gitleaks a temp report file and a separate exit code for findings, so a gitleaks failure is an error.
- The `gk commit` secret gate now reads the payload files from the repository root. Before, it read the root-relative paths from the current directory, so a commit run from a subdirectory or with `--repo` passed the gate without any file being scanned. A payload file that the gate cannot read now stops the commit with an error, and a repository path that starts or ends with a space keeps the space. A symlink is scanned as its target path, which is what git commits, so a broken link no longer passes as a deleted file.

### Added

- `gk guard check --history` scans every commit that a local ref (branch, remote-tracking branch, tag, stash) can reach. `gk guard check --staged` scans only the staged changes.
- `gk guard check --fetch` fetches every remote and then scans the history, so one command also covers branches that exist only on a remote. A branch that was never fetched has no local ref, so `--history` alone does not reach it. If a fetch fails, the scan continues on the local refs and reports a warning that names the remote.

### Changed

- `gk guard check` without a flag now scans the current content of the tracked files, uncommitted edits included. Before, it scanned the full history. Use `--history` for the old scope.
- The `pre-commit` hook from `gk hooks install --pre-commit` now runs `gk guard check --staged`. Before, it ran a full scan on each commit, so a secret in an old commit stopped every new commit. Run `gk hooks install --pre-commit` again to update an installed hook.
- `gk guard check` scans with the gitleaks ruleset that is built into gk, also when gitleaks is installed. The history scan now covers all refs with the same `git log` options as `gitleaks git`. On the gk repository (1,091 commits) it reports the same 28 findings as gitleaks 8.30.1 in about 0.6 s on 16 cores and 1.1 s on 4 cores, against 2.7 s for gitleaks. To get there, git diffs the commits in parallel chunks, each chunk is scanned when its diff arrives, large files are split across CPU cores, and the keyword prefilter finds all rule keywords in one pass. If the repository has `.gitleaks.toml` or `.gitleaksignore`, or `GITLEAKS_CONFIG` is set, gk runs gitleaks instead, because the built-in ruleset does not read these files.
- The built-in ruleset now skips a line that contains `gitleaks:allow`, as gitleaks does.
- The `gk commit` secret gate counts only findings in the commit payload. Before, it ran `gitleaks dir` on the whole working directory. After the fix above, that run would stop every commit when a file outside the commit, such as a test fixture, contained a secret pattern. The gate scans the payload with the built-in gitleaks ruleset. If the repo has a gitleaks config, `gitleaks dir` scans a temp copy of the payload files with the repo's config and `.gitleaksignore`.

## [0.153.0] - 2026-11-09

### Changed

- `gk worktree cleanup` outside a repository now works on every project under `worktree.base`, as with `--global`, for the report and for `-y`. Before, it failed with `git 저장소가 아닙니다` unless you passed `-g`. A note on stderr names the scope before the scan starts, and `--json` reports `global_fallback: true`. `-i` still needs a repository. If `--repo` or `GIT_DIR` names a path that is not a repository, cleanup still fails.
- `gk worktree cleanup` shows a spinner while it checks the worktrees. In `--global` mode it shows the checked count and the current project. Before, a cold first run printed nothing for several seconds. With `-g -y`, cleanup now checks every repository before it removes anything.
- The `gk worktree cleanup` report colors each row by its state: candidates in green, `dirty` and `locked-stale` in yellow, `unmerged` in cyan, failures in red, and rows kept by design (`current`, `protected`, `unstarted`, …) faint. Output to a pipe has no color.
- When a command refuses `--dry-run`, the hint now names `gk worktree cleanup` among the commands with a real preview. `gk worktree prune --dry-run` was the common case: prune has no preview, and cleanup is the report of finished worktrees.

## [0.152.4] - 2026-11-09

### Fixed

- `gk sync` in a repository with no remote now falls back to the local `main` or `master` branch as the base. Before, it failed with `could not determine default branch` even when a local `main` existed.

## [0.152.3] - 2026-11-07

### Fixed

- `gk switch` with `--json` or `GK_AGENT=1` now writes a result envelope (`branch`, `created`, `detached`, `tracking`) to stdout. Before, it wrote only the human line `✓ switched to <branch>`, so a caller that parsed stdout as JSON got nothing and had to branch on the exit code. The `--take` detach notice now goes to stderr in this mode, so stdout stays one JSON value.

## [0.152.2] - 2026-11-07

### Fixed

- `gk session audit --metric=turns` no longer counts the same command run twice in the same directory as a collapsible run, and the agent hook no longer nudges on it. The first call already answered the question, so one git-kit call would not have saved the second turn. v0.152.1 handled the retry that only added `cd <dir> &&`; this covers the plain repeat. On the newest 2339 session files, all 12 remaining saved turns were repeats: `estimated_turns_saved` went from 12 to 0 (`rate` 0.09% to 0%), and the git-kit re-probe count went from 7 to 2. Compare turn numbers only between audits on the same side of this change.

## [0.152.1] - 2026-11-07

### Fixed

- `gk session audit --metric=turns` no longer counts a command that was re-run with only a `cd <dir> &&` prefix as a collapsible run, and the agent hook no longer nudges on it. The first attempt has no known directory, so the repo guard let the pair through as two probes that one git-kit call would replace. On the newest 2339 session files, 69 of the 80 saved turns had this shape and none came from distinct probes: `estimated_turns_saved` went from 80 to 12 (`rate` 0.59% to 0.09%), and the git-kit re-probe count went from 36 to 7. Compare turn numbers only between audits on the same side of this change.

## [0.152.0] - 2026-11-07

### Added

- `gk context --fetch` fetches origin, and the remote of the current branch's upstream when that is another remote, before it counts ahead/behind and base drift. Before, the counts were as of the last fetch, so agents ran `git fetch` and then compared refs by hand. The `fetch` field reports each remote with `ok` and the error. A failed fetch, for example offline or a 15 s timeout, does not fail the call, and the counts stay as of the last fetch. Credential prompts are disabled. `--include=all` does not fetch.
- `base.ahead_remote` in `gk context` counts local base commits that the remote base does not have. The text output shows them as `↑N unpushed`.

### Changed

- When the `gitleaks` binary is not installed, `gk guard` scans with the gitleaks default ruleset that is built into gk (gitleaks v8.30.1, 222 rules). Before, the `secret_patterns` rule did nothing without gitleaks. The built-in scan does not read `.gitleaks.toml` or `.gitleaksignore`. A repository with a secret in its history can now fail `gk guard` where it passed before. If gitleaks is installed, `gk guard` still runs it.
- `make gen-rules` regenerates the built-in ruleset from a gitleaks release. Set `GITLEAKS_RULES_VERSION` to change the release.
- `gk session audit` and the agent hook report `git fetch`, `git fetch origin` and `git fetch origin <branch>` (with `-q`, `-v` or `--no-tags`) as `raw-remote-refresh`, covered by `gk context --fetch`. Other fetch forms, such as another remote, `--all`, `--prune`, `--tags` or a refspec, stay in `uncovered-raw-git`. On the newest 2339 session files, uncovered raw git went from 2755 to 721 hits. Adoption and the turn metric did not change. Compare uncovered counts only between audits on the same side of this change. In the turn metric, a refresh no longer ends a `context` probe run, and a run that contains one names `git-kit context --fetch`. On the same files this saved 0 more turns: nearly every refresh fetch shares its turn with other work, so the turn is already one call.
- The agent contract block is v28. It tells agents to add `--fetch` to `git-kit context` instead of running `git fetch` first. Run `gk agents install` to refresh installed blocks.
- When `gk worktree remove` or `gk worktree rename` refuses a locked worktree, the agent output reports `state: "blocked"` with error code `worktree-locked` (the lock holder is running) or `worktree-lock-stale` (the holder is gone). Before, the state was `error` with code `unknown`. The exit code is still 1.

### Fixed

- `gk snapshot` and `gk discard` store the current content of a file that was rewritten to the same size in the same second as the last `git add`. Before, the snapshot could store the old content of that file, because its throwaway index got a newer timestamp than the real index and git did not rehash the file.
- `gk worktree remove --force-locked` removes a worktree that you give by a relative path or by its name, such as `.claude/worktrees/agent-x` or `agent-x`. Before, gk did not find the lock for these arguments and ran a plain `git worktree remove`, which failed with `cannot remove a locked working tree`. `--force` on a stale lock had the same problem. An absolute path worked before.

## [0.151.4] - 2026-10-27

### Fixed

- `gk actions watch` makes one conditional request per poll, for the runs of the commit or for the `--run` run. A poll with no change gets a 304, which does not count against the GitHub rate limit. Before, each poll fetched every unfinished run without a condition, so a watch of three runs over eight minutes used about 480 requests. A rate-limited poll now waits until the reset time and says so on stderr. Before, it ended the watch.
- A rate-limited GitHub search names the time when you can retry. With a token, the error says that the 30 requests per minute are shared by every tool that uses the token. Before, it told you to set `GH_TOKEN` also when a token was set.
- `install.sh` reads the latest release tag from the `github.com/x-mesh/gk/releases/latest` redirect. It asks `api.github.com` only when the redirect gives no tag, and says so on stderr. Before, every install used one request of the anonymous API limit of 60 per hour per IP, so installs from a shared CI or office IP failed with `could not determine latest release tag`. `gk update` already used this order.

## [0.151.3] - 2026-10-27

### Changed

- The default `branch.patterns` accept `release/` and `hotfix/` branches. `gk ship` releases from a release branch, so `branch-check` rejected that branch at preflight before. `gk init` writes the same pattern. A configured `branch.patterns` is not changed.
- `gk ship --preflight --json` reports a failed step as `state: "blocked"` with error code `preflight-failed`, and exits non-zero. Before, it reported `state: "ok"` and exited 0, so an agent that read `state` took a failed check as a pass.
- In `gk pr`, `gk issue`, and `gk inbox` lists, a closed pull request shows its outcome: `merged#5` when it was merged, `closed#5` when it was closed without a merge. Before, both showed `PR#5`. The interactive picker also dims closed items, as the static table does. Before, the picker showed open and closed items the same way. The `--json` items get a `merged` field. `state` stays `closed`.
- `gk pr`, `gk issue`, and `gk inbox` do not list items from archived repositories in an organization, user, or inbox scope. An archived repository is read-only, so its open pull requests stay open and you cannot close them. A `repo:` scope still lists them. To list them in other scopes, add `-q archived:true`.

### Fixed

- `gk ship` from a non-base branch does not push that branch when the branch has no upstream. Base carries the release after the fast-forward. Before, each release from a one-off branch left a remote branch to delete by hand. A branch with an upstream, such as `develop`, is still pushed.
- In the `gk pr`, `gk issue`, and `gk inbox` picker, `a` (open/all) and `r` (refresh) keep the picker on screen while they search. The picker shows `loading…` and keeps your filter. Before, the picker closed during the search and opened again, so it looked like it had quit. A failed search, for example at the search rate limit, now shows the error in the picker and keeps the old rows. Before, it ended the session.

## [0.151.2] - 2026-10-19

### Changed

- In agent mode (`GK_AGENT=1`), `gk merge` and `gk branch clean` do not call an AI provider unless you add `--ai`. `gk merge` prints the local merge plan, so the diff stays on the machine. An agent reads the result envelope, not the plan text. `gk branch clean` gets the `--ai` flag for this.
- `gk merge --plan-only` reports predicted conflicts in the result instead of failing. The result has `result: "planned"`, `plan_only: true`, and a `conflicts` list. `gk merge --into --plan-only` does the same.

### Fixed

- When the precheck finds conflicts, the `gk merge` error says that the merge did not start and that HEAD did not change. A second remedy, `gk merge <target> --skip-precheck`, starts the merge. Before, the only remedy was `gk precheck`, and an agent read the printed plan as "`gk merge` only plans".
- The merge plan names the real target in its NEXT line. Before, it printed `gk precheck <target>` literally.
- The AI merge plan verdict for predicted conflicts tells you to rerun with `--skip-precheck`. Before, it told you to run `gk resolve`, which has nothing to resolve before the merge starts.
- `gk merge --skip-precheck` shows `precheck skipped` in the merge plan. Before, it showed `clean`, and then the merge stopped at conflicts.
- The merge plan keeps the diff stat column aligned. Before, the first row lost its indentation.
- `gk merge` obeys `ai.enabled=false` and prints the local merge plan. Before, it sent the diff to the AI provider also when AI was disabled.
- `gk merge --plan-only --no-ai` names `--no-ai` as the reason for the local plan. Before, it named a deterministic fast-forward for every merge.

## [0.151.1] - 2026-10-14

### Fixed

- `gk worktree cleanup` keeps a worktree whose `git status` fails, with the reason `status-unreadable` and the error of git, and `gk worktree list` marks it `[status unreadable]` (`status_error` in `--json`). Before, cleanup counted such a worktree as clean, so a merged one became a candidate and got the `[removable]` mark. A worktree on a volume that is not mounted is kept for the same reason.
- The yes/no dialogs wrap a description line that is wider than the terminal and indent every line. Before, the terminal cut the line, and the loss confirmation of `gk worktree cleanup -i` lost the reason behind a long worktree path.
- The loss confirmation of `gk worktree cleanup -i` lists uncommitted changes inside a submodule, also when `submodule.<name>.ignore` or `status.showUntrackedFiles=no` hides them from `git status`. A worktree whose changes cannot be read, for example because a submodule is broken, counts as a loss and is listed. Before, such a worktree passed as clean. The selected worktrees are checked in parallel, eight at a time, and a spinner shows while they are checked.
- `gk worktree remove --deinit-submodules` stops with the code `worktree-status-failed` when `git status` fails in the worktree. Before, it used `worktree-submodule-clean-required` and told you to commit or stash, which cannot fix a broken submodule.
- `gk worktree cleanup --json` reports `locked` for detached and protected worktrees too. Before, the field was missing for them, because cleanup returns before its lock check for such worktrees.

## [0.151.0] - 2026-10-14

### Added

- `gk worktree cleanup -i` opens a checkbox list of the worktrees that you can remove, titled `█ CLEANUP`. Each row shows the branch, the size on disk, the age of the last commit, and a state: the verdict of cleanup with its numbers (`unmerged ↑3`, `unstarted, created 2h ago`), uncommitted changes, and whether the branch is pushed. The box under the list describes the row under the cursor: the path, the last commit message, when the branch was created, and the distance to its parent or base. `s` changes the order: safe first, oldest commit, largest, and name. The candidates of cleanup are checked, and the box shows the total size of the checked rows. You can also check a worktree that cleanup keeps. If it holds uncommitted changes, or a detached HEAD that no branch or tag contains, cleanup shows what is lost and asks again, with No as the default. The current, main, and bare worktrees and worktrees that a running process locked are not in the list. `-i` needs a terminal and cannot be combined with `-y`, `--global`, or `--json`.
- In the `gk wt` picker, `x` (`ctrl+x` while you type a filter) opens the same checkbox list, so you can remove several worktrees at once. It first prints `opening the cleanup list (gk worktree cleanup -i)...`, and a spinner shows while cleanup checks the worktrees and measures their size, so the screen is not blank before the list opens. Enter still opens the worktree.
- `gk shell-init <zsh|bash|fish>` prints a `gk` shell function for your startup file: `eval "$(gk shell-init zsh)"` in `~/.zshrc`, `eval "$(gk shell-init bash)"` in `~/.bashrc`, or `gk shell-init fish | source` in `config.fish`. With it, `gk wt` and `gk switch` change the directory of the shell you typed them in instead of opening a subshell, so there is no `exit` to type; `cd -` returns. The function runs the gk binary for every command and removes an alias named `gk` in zsh and bash, since an alias would take precedence over it. `--name` and `--bin` set other function and binary names. Without the function, `gk wt` opens a subshell as before.

### Changed

- `gk worktree cleanup` keeps a worktree whose branch did not move after it was created, with the reason `unstarted`. Before, the merge check counted such a branch as merged, so `cleanup -y` removed a workspace that an agent had opened a moment before. With `--stale`, cleanup removes an unstarted worktree when its branch was created longer ago than the given age. The `[removable]` marks in `gk worktree list` use the same rule.
- In the `gk wt` picker, enter opens the subshell in the selected worktree at once. Before, it opened a second menu with cd, remove and cancel. Press `d` (`ctrl+d` while you type a filter) to remove the worktree under the cursor, with the same confirmation prompts as before. `d` on the main worktree stops with "cannot remove the main worktree" before the prompt, in `gk wt` and in the `gk switch` picker. Enter on a worktree whose directory is gone keeps the picker open and tells you to press `d`. Enter on the worktree you are in prints `already in <path>` and exits instead of opening a nested subshell. With `--print-path`, enter prints the path at once.
- Inside the subshell that `gk wt` or `gk switch` opens, `gk wt` moves to another worktree by replacing the shell instead of nesting one, and the picker's `[←] back to <dir>` row returns to the shell you started from. `exit` still returns. gk sets this up by starting bash, zsh or fish with a `gk` shell function defined after your own startup files; an alias named `gk` is replaced inside the subshell. Other shells behave as before.
- `gk worktree cleanup` removes the registration of a worktree whose directory is already gone (`[prunable]` in `gk worktree list`), also when its branch is not merged or not old enough. No file or commit is lost. Before, cleanup kept such a registration when the branch was not merged, so `gk switch` to that branch kept failing. Cleanup does this only when the parent directory of the worktree exists, because git also marks a worktree on an unmounted volume as prunable. Cleanup now keeps the branch of such a worktree, even with `--delete-branches`. Before, `--delete-branches` also deleted the branch when it was merged. The report says `would prune record <path> (<branch>; directory is gone, branch kept)`, and `--json` shows the action `prune-record` with the reason `prunable`.
- `gk worktree list` marks each worktree that `gk worktree cleanup -y` removes with `[removable]` and adds `N removable` to the header. The count comes from the same check as cleanup with its default flags, so the two commands agree. If the count is not zero, the list ends with a `NEXT` section that repeats the header summary and shows `gk wt cleanup` and `gk wt cleanup -y`. With many worktrees, the header scrolls off the screen, and the summary stays visible at the bottom. `--json` output does not change. With 30 worktrees on a 16-CPU machine, `gk worktree list` takes about 0.35 s instead of 0.2 s, because of the merge check.
- `gk worktree list` runs at most 8 `git status` commands at a time, and turns off the preload-index threads of git when it scans more than one worktree. Before, it ran one status per CPU, and each status started its own threads, so the threads competed in the kernel. With 57 worktrees on a 16-CPU machine, the list takes about the same time as before (1.5 s), but it uses about half the system CPU time (6 s instead of 13 s).
- `gk worktree cleanup` checks the worktrees in parallel, one per CPU at a time, and reads the lock state of a worktree again only when the worktree is locked. The report keeps the order of `git worktree list`. With 30 worktrees on a 16-CPU machine, cleanup takes about 0.2 s instead of 0.9 s.
- `gk worktree prune --help` says what the command removes: the registrations of worktrees whose directory is gone. It also says that prune deletes no files and no branches, and when to use `gk worktree cleanup` instead.

### Fixed

- `gk worktree remove --deinit-submodules` refuses a worktree with uncommitted changes inside a submodule, also when `submodule.<name>.ignore` or `status.showUntrackedFiles=no` hides them from `git status`. Before, the clean check missed such changes, and `submodule deinit --force` deleted them.
- Checkbox lists scroll when they are taller than the terminal: `gk branch clean`, `gk forget --analyze -i`, `gk commit -i`, `gk config setup`, and `gk worktree cleanup -i`. Before, the title and the top rows went off the screen, and the cursor could move to a row that you could not see. Markers such as `↑ 27 more` show how many rows are hidden. A scrolled list keeps three rows free above its title, because a terminal that pins the header of the running command over the top rows hid the title.
- `gk worktree cleanup -y` removes a worktree that checked out a submodule. Before, git refused the removal, and cleanup reported every such candidate as failed. Cleanup still tries a plain `git worktree remove` first. Only if git refuses it because of submodules, cleanup deinitializes the submodules and removes the worktree with `git worktree remove --force --force`. Before this forced removal, and before it removes a worktree with a stale lock, cleanup checks the worktree with `git status --ignore-submodules=none --untracked-files=normal` and keeps it when the worktree or a submodule has uncommitted changes, also when `submodule.<name>.ignore` or `status.showUntrackedFiles=no` hides them. Cleanup does not check the submodule checkouts for commits that their remote does not have.
- The `kept` list of `gk worktree cleanup` shows why each worktree was kept. Before, it showed a check that the worktree passed: a clean worktree with an unmerged branch was listed as `clean` instead of `unmerged`.

## [0.150.1] - 2026-10-13

### Fixed

- `gk wt` and `gk switch` start your login shell from the passwd entry when `SHELL` is not set. Before, they started `/bin/sh`, so an exported bash `PS1` showed raw escape codes and `__git_ps1: not found` on every prompt. A set `SHELL` still wins. If the passwd shell is not an absolute path to an executable file, gk starts `/bin/sh` instead.
- `gk wt` exits with status 1 when the `cd` subshell cannot start, for example when the shell path does not exist. Before, it printed the error and exited with status 0. `gk switch` already exits with status 1 in this case.

## [0.150.0] - 2026-10-07

### Added

- `gk config set` without a key opens a picker of the settable keys with their current value and source. Type to filter, then enter the value in a prompt that holds the current one. `gk config set <key>` opens only the prompt. Shell completion offers the same keys for the first argument. Outside a terminal, both arguments are still required.

### Fixed

- `gk pr` and `gk issue` use `github.owner` from the config as `--org` when the directory has no remote. Before, they stopped with "no origin remote to read" even when `github.owner` was set. Inside a repository with a remote, they still list that repository.

## [0.149.0] - 2026-10-07

### Added

- `gk actions watch` uses `github.owner` from the config as `--org` when the directory has no remote and `--repo`, `--sha` and `--run` are not set. Before, it stopped with "no origin remote to read". Inside a repository with a remote, it still watches that repository.

### Fixed

- Under a CJK locale (`LANG=ko_KR.UTF-8` and similar), tables, truncation and the tool line no longer drift by a cell per `…`, `▸`, `→` or `◌`. gk counted these East Asian ambiguous runes as two cells while lipgloss and common terminals draw them as one; they are now one cell. Set `RUNEWIDTH_EASTASIAN=1` if your terminal draws them wide.
- `gk worktree init` refuses a `link` or `copy` path that leaves the worktree (such as `../../etc/passwd`). A re-run re-points a link only when it dangles, so a symlink you placed is never replaced, and it completes a directory copy that an earlier run interrupted. `copy` of a symlinked source copies the real content, and each file copy is atomic, so a crash never leaves a truncated file.

## [0.148.0] - 2026-10-07

### Added

- `gk actions watch --org <name>` streams GitHub Actions runs across every repository of an organization or user account. It finds pushes from each repository's `pushed_at` and reports `ci-expecting`, `ci-start`, `ci-end` (with the conclusion), or `ci-none` when no run starts within 90 seconds. Steady-state polls are conditional requests, so a quiet organization costs almost no rate limit. `--json` (or `GK_AGENT`) emits NDJSON, `--workflow` filters by name, and a rate-limit rejection pauses the stream until GitHub's reset time. Scheduled or manually dispatched runs without a push are not reported.
- `gk watch` shows the GitHub Actions state of each worktree branch's remote tip when `GH_TOKEN` or `GITHUB_TOKEN` is set: `◌` while runs wait or run, `✓` when they pass, `✗` when one fails, with each workflow and the failed run's URL in the cursor panel. The tip is read from the remote-tracking reflog, so a push from any tool and a fetch of a commit pushed elsewhere both count, and runs are matched by that exact SHA. Tips that moved within 24 hours of the watch start are tracked. GitHub is polled in the background, never from a dashboard poll. `--json` adds a `ci` object per pushed branch, `--events` adds `ci-expecting`, `ci-start`, `ci-end` and `ci-none`, and `fleet.notify` takes a `ci_failed` key.

### Fixed

- `gk actions watch` no longer stops with "N Actions runs match … pass --workflow or --run" when one commit has several runs, such as the same workflow for push and pull_request. It waits for all of them and exits non-zero when any fails. A `skipped` or `neutral` run is not a failure. `--json` adds a `runs` list and keeps `run` when exactly one run matches.
- Relative ages in `gk pr`, `gk branch clean` and `gk stash` show `now`, `Nm ago` and `Nh ago` within a day instead of `today`. Months are now `mo` (`3mo ago`), so `m` always means minutes, as in `gk undo` and `gk switch`.

## [0.147.1] - 2026-10-06

### Added

- The `gk pr` / `gk issue` / `gk inbox` picker binds `r` to search GitHub again. The picker used to answer a repeated query from its in-process cache, so the list never changed while it stayed open.

### Fixed

- The `gk pr` / `gk issue` / `gk inbox` picker draws on the terminal's alternate screen, so a resize or an `a`/`o` re-open no longer leaves copies of the list in the scrollback. The "not a pull request" message now shows inside the next picker. Every other table picker (`gk sw`, `gk wt`, `gk stash`, `gk diff`, …) clears its frame when it closes, so a loop that re-opens it no longer stacks copies; these stay inline, and a resize while one is open still leaves a copy.
- `gk wt` global mode (`g`) ran remove against the repository gk was started in: removing another project's worktree pruned the wrong repository, printed a false "removed", and offered to delete a same-named branch there. Actions now run in the owning repository's main worktree with that repository's protected list.
- `gk wt` loads faster: fork points are computed only for worktree branches and their anchors instead of every local branch (316 → 16 `merge-base` calls on a 316-branch repo), parent inference for branches without `gk-parent` is memoised with a timeout and skips the trunk, global discovery forks `git worktree list` once per repository instead of once per worktree, and the `g` toggle loads off the UI goroutine. `gk wt list` scans each worktree's status once, in bounded parallel.
- The fork-point fallback to the trunk gets its own timeout, so it still works after the recorded parent's `merge-base` times out.

## [0.147.0] - 2026-10-05

### Added

- `gk prompt-info` marks a shell that gk opened with `gk wt` or the `gk sw` picker: when `GK_WT` is set, plain output adds the token `↩exit` after the `wt` marker and JSON output adds `"subshell":true`, so a prompt can remind the user that `exit` returns to the parent shell. The check reads the environment only and adds no git call.
- `gk switch <branch> --take` moves a branch that another worktree holds into the current worktree without deleting that worktree: it detaches HEAD there and then switches. It acts only when that worktree is unlocked, has no tracked changes, and has no merge/rebase/cherry-pick in progress (any probe failure refuses). The "branch is held by another worktree" error now lists `gk switch <branch> --take` as a `safe` remedy ahead of the `destructive` `gk worktree remove … && gk switch …`.

### Fixed

- `gk merge` now writes a JSON result to stdout on every successful run under `--json` or `GK_AGENT=1`, including the already-up-to-date no-op that used to exit 0 with empty stdout. The result carries `result` (`merged`, `up-to-date`, `staged`, `planned`), `noop`, `receiver`, `source`, `pre`, `post`, `head_oid`, plus the `plan_only`, `no_commit` and `squash` flags; human summaries stay on stderr. Under `--json`, the `--into` WIP-commit notice also moves to stderr so stdout holds a single document.
- The kiro provider reports a failing `kiro-cli` (non-zero exit) with its stderr instead of parsing whatever it printed to stdout, so an expired login no longer surfaces as `invalid character '\x1b'`.

## [0.146.0] - 2026-10-02

### Added

- **internal:** add disposable lockfile cleanup for worktrees

### Fixed

- **cli:** run gofmt checks with the module's selected toolchain

## [0.145.0] - 2026-09-28

### Added

- **`gk worktree cleanup`이 `--global`(`-g`)로 저장소 밖에서도 모든 프로젝트의 워크트리를 한 번에 정리한다.** `worktree.base`(기본 `~/.gk/worktree`) 아래 프로젝트마다 저장소를 찾아 그 저장소의 `.gk.yaml` 정책(보호 브랜치, base 브랜치)을 그대로 적용해 기존 `cleanup`을 실행하므로, 지금 있는 디렉터리가 git 저장소가 아니어도 실행할 수 있다. 삭제 대상은 `worktree.base` 아래 워크트리로만 한정하고, 저장소를 git이 읽지 못하는 워크트리는 지우지 않고 `repo-unreadable` 사유로 보고한다. `--json` 결과의 각 항목에는 `project` 필드가 붙는다.

### Fixed

- **`gk worktree -g`(전역 워크트리 목록)가 이름에 `/`가 든 워크트리를 찾지 못하던 문제.** 워크트리 이름은 `fix/foo`나 `tm/xm/<id>`처럼 `/`를 포함할 수 있어 워크트리 루트가 프로젝트 디렉터리 1단계 아래가 아닌 경우가 있는데, 종전 탐색은 각 프로젝트의 첫 번째 하위 디렉터리 하나만 확인해 그 디렉터리가 중간 디렉터리이거나 원래 저장소 기록이 사라진 고아 디렉터리이면 프로젝트 전체를 목록에서 빠뜨렸다. `.git` 항목이 있는 디렉터리를 찾을 때까지 내려가며 탐색하고 main 워크트리 기준으로 저장소 중복을 제거하는 공용 탐색 함수로 고쳤으며, `gk worktree cleanup --global`도 같은 함수를 쓴다.

## [0.144.0] - 2026-09-23

### Added

- **Jev로 `gk chat`의 명령 제안과 `gk find`의 결과 순서를 정할 수 있다 (옵트인).** `ai.jev.suggest: true`를 켜면 `gk chat`의 `gk_suggest` 도구가 키워드 점수 대신 Jev 점수로 명령을 고른다. 현재 빌드의 Cobra 트리에 있는 명령 전부를 64개씩 나눠 평가하고, 점수 1.5 이상인 명령을 최대 5개 돌려준다. `ai.jev.find_rerank: true`를 켜면 `gk find`가 합친 후보 중 앞쪽 최대 50개를 질의와의 관련도로 다시 정렬한 뒤 `--limit`을 적용한다. 텍스트 출력에는 평가한 후보 수와 모델을, JSON 출력에는 `ranking` 객체를 붙인다. 두 기능 모두 기본값은 꺼져 있다. 보내는 내용은 질의와 명령 요약·커밋 제목 같은 후보 메타데이터뿐이며 diff 본문이나 파일 내용은 보내지 않는다. 요청 본문은 보내기 전에 비밀값 가림 처리를 거친다. 엔드포인트·키·모델은 전역 설정과 `GK_AI_JEV_*` 환경변수에서만 읽는다 — 저장소의 `.gk.yaml`은 이 값을 바꿀 수 없으므로, 클론한 저장소가 요청을 다른 서버로 돌릴 수 없다. HTTPS만 허용하고(루프백 HTTP 제외) 리다이렉트는 따라가지 않는다. 요청이 실패하면 조용히 대체 결과를 내지 않고 명령이 실패한다. 다만 설정 자체를 읽지 못하면 `gk find`는 순위 매기기만 건너뛰고 이유를 `ranking.skipped`에 남긴다 — jev 이전의 `find`는 설정을 읽지 않았으므로, 설정 오류가 검색을 막아서는 안 된다. `gk config set`·`config show`·설정 마법사는 Jev 키를 가려서 보여 준다.

### Fixed

- **`gk session audit`와 PreToolUse 힌트가 대체할 수 없는 명령을 가리키던 분류 네 가지를 고쳤다.** 분류기(`gitSegmentFinding`)는 감사 집계·실시간 힌트·턴 절감 계산이 함께 쓰므로, 틀린 분류는 지표를 부풀리는 동시에 에이전트에게 다른 일을 하는 명령을 안내했다. `git rebase --continue`·`merge --abort`·`cherry-pick --continue`는 새 부류 `raw-op-control`(`git-kit continue`/`abort`)로 옮겼다 — 종전엔 `raw-integration`으로 묶여 해결 중인 통합 위에 `pull`/`sync`/`merge`를 또 권했다. `git cherry-pick <sha>`와 `rebase --skip`은 대체 동사가 없으므로 gap(`uncovered-raw-git`)으로 보낸다. `git branch --contains`는 `git-kit find`로 안내하던 것을 멈췄다: find는 커밋을 찾을 뿐 "어느 브랜치가 이 커밋을 담고 있나"에는 답하지 못한다(읽기 전용이라 gap으로도 세지 않는다). `raw-release-sequence`는 같은 세션에 **태그 생성**과 push가 함께 있을 때만 잡는다 — `git tag --list` 조회도 신호로 세던 탓에 태그 목록 확인과 기능 브랜치 push가 릴리스로 계상됐다. 릴리스가 아닌 push는 어디에도 잡히지 않았는데, 이제 감사에서 `raw-push`(`git-kit push`)로 센다 — PreToolUse 힌트는 종전대로 단독 push를 인라인으로 안내하지 않는다. `git fetch`도 gap으로 옮겼다 — 힌트가 `git-kit pull`을 권해, fetch만 하려던 에이전트가 따르면 upstream이 현재 브랜치에 통합됐다. `git-kit pull --fetch-only`는 현재 브랜치의 upstream 하나만 가져오므로 `git fetch --all`·`git fetch origin`의 대체가 아니다. 같은 이유로 "fetch 후 merge"를 integration 턴 묶음에서 뺐다(`gk merge`와 `gk sync`는 fetch하지 않는다). `batch --plan` 합성도 fetch·op-control·cherry-pick을 다른 명령으로 바꾸지 않고 omitted로 남긴다. 최근 30일 감사 기준으로 `raw-integration`은 112건에서 22건으로, uncovered는 12건에서 98건(fetch 79건 포함)으로 바뀌었으므로, 이 버전 전후의 채택률·gap 추세는 직접 비교할 수 없다.

## [0.143.2] - 2026-09-22

### Changed

- **`gk watch`/`gk switch`/`gk worktree`의 폴 캐시가 시간이 지나도 늘어나지 않는다.** v0.143.1이 도입한 콘텐츠 키 캐시들 — `rev-list`/`merge-base`/`config` 조회 결과를 커밋 tip이나 파일 지문으로 기억하는 방식 — 은 히트가 정확한 대신 tip이 움직일 때마다 옛 키를 남겼다. `gk watch`는 며칠 띄워 두는 명령이라 캐시 여러 개가 단조 증가했고, base 브랜치가 한 번 움직이면 그 저장소의 워크트리 수만큼 항목이 생기는 증폭도 있었다. 새 `scopedMemo`는 워크트리·저장소·ref 쌍 같은 **스코프**를 키로 두고 항목을 하나만 유지하며, 지문이 바뀌면 교체한다 — 밀려난 답은 다시 물어볼 수 없으므로 잃는 것이 없다. 흩어져 있던 세 개의 키 빌더도 하나로 합쳤다.

### Fixed

- **저장소 레이아웃 캐시가 삭제된 뒤 재생성된 워크트리·저장소에 낡은 경로를 계속 서빙하던 문제.** 종전엔 "common dir이 존재하면 유효"로만 판정해, 같은 경로에 다른 저장소가 들어서거나(형제 워크트리가 옛 common dir을 붙들고 있는 경우) 워크트리 제거 후 admin 디렉터리가 다른 워크트리에 재할당되는 경우(`git worktree add`의 이름 재사용)를 놓쳤다 — 후자는 `gitstate.Detect`가 리베이스 중인 워크트리를 엉뚱한 워크트리의 진행 상태로 잘못 보고할 수 있어, 히스토리를 바꾸는 명령의 게이트가 틀린 답을 줄 위험이 있었다. 새 공용 검사가 워크트리→레이아웃 링크(공용 디렉터리와 개별 gitdir 양쪽)를 직접 확인한다.
- **트렁크·헤더 캐시가 일부 환경에서 답을 영영 못 바꾸던 문제 여러 건을 닫았다.** 트렁크 조회가 타임아웃 등으로 실패하면 빈 답이 영구 캐시돼 fork 컬럼과 land-ready 판정이 사라졌고, reftable ref 백엔드에서는 지문이 보는 파일들이 애초에 존재하지 않아 트렁크와 `gk status --watch` 헤더가 첫 값에 얼어붙었으며, `GIT_DIR`/`GIT_COMMON_DIR`이 export된 환경에서는 반대로 레이아웃 캐시가 영구 미스였다. `--repo`를 지정하지 않는 기본 호출(`gk switch`, `gk worktree`, 단일 저장소 `gk watch`)에서는 캐시 스코프가 빈 디렉터리를 "알 수 없음"으로 오인해 관련 캐시가 통째로 꺼져 있기도 했다. 전부 지문·스코프에 빠졌던 입력을 채우거나 실패를 캐시하지 않도록 고쳤다.

## [0.143.1] - 2026-09-22

### Fixed

- **`gk watch --events`가 `--interval`을 아예 무시하고 CPU를 태우던 문제 — v0.121.0의 폴 빈도 제한이 TUI에만 들어가 있었다.** 스트림 루프(`runFleetEvents`)는 타이머든 파일시스템 이벤트든 깨는 즉시 fleet 전체를 다시 수집했고, 폴 **시작 간격**을 재는 상태가 없었다. 에이전트 한 대가 계속 저장하기만 하면 전체 스캔이 연달아 돌았다. 실측(repo 25개·워크트리 59개, `--interval 60`으로 15초): 폴 32회, git 서브프로세스 8,590개, **CPU 605%** — 기대값은 폴 0회다. `sys` 시간이 `user`보다 컸다는 것이 무엇이 비용인지 말해 준다. 대시보드와 달리 스트림은 오케스트레이터가 무인으로 띄우는 경로라 아무도 눈치채지 못한다. 이제 세 갈래(대시보드·스트림·단일 워크트리 피드)가 같은 `fsPollGap` 규칙을 공유한다: 설정한 간격이 비용 예산이고, 파일시스템 이벤트가 사는 것은 "폴을 더 자주"가 아니라 "타이머를 기다리지 않는 즉시성"이다. 이벤트는 버려지지 않고 갭이 끝날 때까지 미뤄지며, 대기 중 도착한 이벤트는 곧 시작할 폴에 합쳐진다. 같은 조건 재측정: 폴 1회(baseline), CPU 30%. `gk status --watch`도 fs 이벤트마다 무제한 refresh하던 것을 같은 규칙으로 묶었다(fleet 줌의 refresh는 종전대로 면제 — 워크트리 하나는 이 제한이 막으려는 폭주가 아니다).

### Changed

- **`gk watch`의 폴 1회 원가를 git 서브프로세스 267개에서 110개로 줄였다 (repo 25개·워크트리 59개 기준, CPU 500% → 16%).** 빈 `git` fork 하나가 약 10ms CPU라 폴 비용은 호출 **횟수**에 선형인데, 폴마다 다시 묻던 것들 중 상당수는 답이 이미 정해져 있었다. 저장소가 이미 쓰던 방식 — 비교 대상의 커밋 tip을 키에 넣으면 tip이 움직이는 순간 다른 키가 되어 stale이 원리적으로 불가능한 콘텐츠 키 메모이제이션(`forkPointCache`) — 을 남은 자리에 마저 적용했다. 워크트리마다 돌던 `rev-list --count <branch>..<parent>`와 `merge-base --is-ancestor`는 둘 다 두 커밋의 순수 함수이고 tip은 브랜치 목록에서 이미 딸려 온다(폴당 20 + 40 → 0). repo마다 돌던 트렁크 조회(`symbolic-ref`)와 `branch.<name>.gk-parent` 배치 읽기(`config --get-regexp`)는 각각 origin/HEAD·packed-refs·refs/heads와 config 파일의 mtime을 키로 삼는다 — fork 하나(약 10ms)를 `stat` 두어 번(수 µs)으로 바꾸는 교환이다(폴당 25 + 24 → 0). 피드의 `+/-` 수치와 함수 이름은 변경 파일의 지문(porcelain XY + mtime + 크기)의 함수인데 그 지문은 스캔이 이미 모으고 있었으므로, 지문이 그대로면 `git diff -U0` 두 번과 untracked 파일 읽기를 건너뛴다(폴당 39 → 6; `git add`만 해도 XY가 바뀌므로 staging 전환은 그대로 잡힌다). 크기를 함께 보는 이유는 타임스탬프 해상도가 편집 간격보다 거친 파일 시스템 때문이다 — 한 tick 안에 들어온 두 번의 저장은 mtime으로 구분되지 않는다. 같은 tick에 길이까지 같은 편집은 여전히 구분되지 않는데, 그걸 막으려면 변경 파일을 매번 읽어야 하고 그게 이 경로가 피하려는 비용이다. 단일 워크트리 피드에서는 **clean 트리인데도** `git diff`를 두 번 돌리던 자리(fleet 쪽 쌍둥이에는 있던 가드가 여기엔 없었다)를 막고, 헤더 5개 호출(브랜치·업스트림·ahead/behind·HEAD 제목)은 HEAD·packed-refs·해당 ref 파일이 하나도 안 움직였으면 통째로 재사용한다 — 편집 중에는 ref가 움직이지 않으므로 정상 상태에서 0이 된다. `worktree list`는 캐시하지 않는다: 에이전트가 `git switch` 한 번으로 바꾸는 값이고, 감독용 대시보드가 낡은 브랜치를 보여주는 대가는 fork 25개보다 크다. 렌더 값과 `--json`/`--events` 계약은 위 지문 한계를 제외하면 그대로다.

## [0.143.0] - 2026-09-15

### Added

- **`gk actions watch`가 현재 커밋의 GitHub Actions 실행을 직접 기다린다.** GitHub Pages와 CI 배포를 확인하려면 `gh run list`, `gh run view`, `gh run watch`를 차례로 실행해야 했고, 같은 SHA에 여러 실행이 있으면 잘못된 실행을 고를 수 있었다. 새 명령은 현재 GitHub remote와 `HEAD`를 기본으로 Actions REST API에서 실행을 찾고 완료까지 대기한다. 후보가 여럿이면 `--workflow` 또는 `--run`을 요구하며, `--repo`, `--sha`, `--interval`도 지원한다. 인증은 `GH_TOKEN`, 다음 `GITHUB_TOKEN`만 사용하므로 `gh` 명령과 저장 설정에 의존하지 않는다. 구현은 `internal/cli/actions.go`와 `internal/github/actions.go`에 있다.

### Fixed

- **Homebrew Cask 설치 뒤 macOS가 unsigned `gk`를 격리해 실행 파일을 휴지통으로 옮기던 문제를 피한다.** `.goreleaser.yaml`은 생성한 Cask의 declarative `postflight_steps`에서 staged `gk` 파일의 `com.apple.quarantine` 확장 속성을 제거한다. GoReleaser가 Cask 템플릿을 다시 렌더하므로 Homebrew의 `{{staged_path}}` 토큰은 이중 이스케이프한다.

## [0.142.0] - 2026-09-14

### Added

- **preflight 단계가 실행 중임을 보여준다.** `gk ship`, `gk ship --preflight`, `gk preflight`는 단계를 끝냈을 때만 결과 줄을 찍었다. 하위 명령의 출력은 캡처되므로 `make test` 같은 느린 단계에서는 화면이 몇 분간 비어 있었고, 실행이 멈춘 것처럼 보였다. 이제 각 단계는 실행하는 동안 경과 시간이 도는 스피너(`slow-test — 1m12s`)를 stderr에 그린다. 150ms 안에 끝나는 단계는 스피너를 그리지 않고, 비TTY stderr에서는 아무것도 출력하지 않으므로 파이프와 에이전트 출력은 바이트가 그대로다.

## [0.141.2] - 2026-09-09

### Fixed

- **`gk session audit`가 세션을 실제 저장소에 귀속하도록 고쳤다.** Codex rollout은 날짜로만 묶여 `codex-sessions` 한 덩어리에 들어갔고, 서브에이전트·워크플로 세션은 상위 디렉터리 이름 탓에 `subagents`나 워크플로 실행 ID가 저장소 이름 자리를 차지했다. 이제 Codex는 여는 `session_meta`의 `cwd`로, 중첩된 Claude 세션은 `.claude/projects/<workspace>` 세그먼트로 귀속하며, 두 클라이언트가 같은 저장소에서 남긴 실적은 한 행으로 합쳐진다. 로컬 세션 파일 4000개에서 raw git의 63.8%를 담고 있던 미귀속 덩어리가 사라지고 43개 저장소로 갈렸다. `by_project` 키가 이 변경을 경계로 달라지므로, 기록된 추세를 볼 때 경계를 넘는 프로젝트 비교는 하지 않는다.

## [0.140.0] - 2026-08-21

### Added

- **Release와 agent workflow에 명시적 안전 계약을 추가했다.** `gk worktree add --detach`는 요청 tag/SHA와 실제 HEAD를 검증하고, submodule worktree는 clean·unlocked 상태에서 `--deinit-submodules`로 회수할 수 있다. `gk context --worktrees=off|current|summary|all`은 대규모 worktree 목록의 token 비용을 제어하며, deterministic fast-forward merge는 명시적 `--ai`가 없으면 원격 AI plan을 생략한다.
- **복잡한 저장소를 위한 `ship.prepare`, `ship.artifact`, `ship.post_release` hook을 추가했다.** `ship`은 자동 감지한 version source가 최신 tag와 어긋나면 임의로 `package.json`을 고르지 않고 `blocked`로 중단하며, custom workflow를 dry-run JSON에 그대로 공개한다.

### Fixed

- **Codex unified `functions.exec` 세션의 Git turn 집계를 복원했다.** nested `exec_command`와 병렬 호출을 실제 model/tool round-trip으로 읽어, command 수는 잡히는데 `git_turns: 0`이던 감사 결과를 바로잡았다.
- **`config doctor`가 실제로 지원하는 `worktree.init.link`, `copy`, `run`을 unknown key로 오판하던 문제를 고쳤다.** 같은 설정을 `worktree init`은 실행하면서 doctor만 거부하던 schema 불일치를 제거했다.
- **같은 크기의 tracked 파일을 빠르게 덮어쓴 직후 snapshot이 이전 blob을 보존할 수 있던 race를 고쳤다.** 임시 index가 현재 파일을 다시 hash하도록 해 `snapshot diff`와 `discard`의 복구 기준을 정확히 유지한다.
- **managed agent contract를 v27로 갱신했다.** gk의 structured remedy를 먼저 따르고, 지원하지 않는 custom release는 raw Git 변형을 반복하지 않고 저장소 절차로 넘기는 기준을 명시했다.

- **`gk commit`에 메시지와 파일을 이미 정한 호출자를 위한 단일 커밋 경로를 추가했다.** 이제 `gk commit -m 'fix(scope): subject' -- file...`가 임시 JSON 파일이나 AI 호출 없이 기존 deterministic plan의 commitlint·secret 검사·backup ref를 그대로 사용한다. `-m`은 본문 문단을 위해 반복할 수 있고, 파일 누락으로 작업 트리 전체를 우발적으로 담지 않도록 명시적 repo-relative 경로를 요구한다. 함께 드러난 `--plan -` 빈 stdin도 일반 JSON EOF 대신 실행 가능한 `--plan-template` remedy가 포함된 오류로 바꿨다.

- **릴리즈 문서와 배포 안전망을 현재 `gk ship` 계약에 맞췄다.** 루트 MIT `LICENSE`를 배포 아카이브에 포함하고, 수동 태그·Formula 기준으로
  남아 있던 릴리스 문서를 dry-run/CI watch/cask 검증 흐름으로 교체했다.
  build-tag 때문에 기본 테스트에서 빠지던 E2E 스위트는 CI와 ship preflight에
  추가했으며, 동시에 사용할 수 없는 Docker `--rm --restart=always` 예제와
  실제로 배포되지 않는 GHCR 이미지 안내도 바로잡았다. 구현이 끝난 뒤에도
  Draft/미릴리스로 남아 있던 설계 문서는 역사적 기록임을 표시하고 현재 명령
  문서로 연결했다. 이 검증에서 드러난 Git 2.38/2.39 `precheck` fallback도
  고쳤다 — 구버전 Git에 없는 `--merge-base`를 재시도하던 대신 legacy
  three-tree 출력에서 실제 충돌 경로를 읽는다.

## [0.139.0] - 2026-08-18

### Added

- **`gk discard` — 경로 단위 discard에 안전망을 내장한 동사.** session audit 실측 미커버 1위(30일 44건)는 `git checkout -- <path>` / `git restore <path>`였고, 미커버 중 유일하게 흔한 **비가역** 명령이라 그동안 caution 한 줄("snapshot 먼저")로만 답해 왔다. 이제 `gk discard <path>...`가 그 자리를 채운다: 실행 전에 워킹트리 전체를 `refs/wip/<branch>`에 자동 snapshot(untracked 포함)하고, 그 다음 경로를 index 기준으로 복원한다 — `git checkout --`와 같은 동작이되, 버린 것은 언제든 `gk snapshot restore`로 돌아온다. staged 변경은 유지되고, untracked는 절대 건드리지 않고 보고만 하며, 충돌 중인 경로는 `blocked`(unmerged-paths)로 멈춰 `gk resolve`를 안내한다. 확인 프롬프트가 없는 이유가 곧 설계다: **snapshot이 실패하면 discard도 중단된다** — 안전망 없이 버리는 일은 없고, 그 abort 경로는 실제 실패 주입(객체 쓰기 차단) 테스트로 고정했다. 로컬 `--dry-run`, agent envelope(`{discarded, untracked_kept, snapshot_ref}`), porcelain `-z`의 rename origin 양측(x/y R·C) 스킵, argv가 ARG_MAX를 넘지 않도록 500개 단위 배치 checkout(`:(top,literal)` 매직으로 cwd-독립·글롭 안전)까지. 분류기에도 `raw-discard` kind가 생겨 `gk hint`와 PreToolUse 훅이 침묵+caution 대신 동사를 답한다 — 단 **index-소스 폼만**이다: `checkout <ref> -- p`·`restore --source`·`--ours/--theirs`는 index가 아닌 곳에서 복원하므로 covered를 주장하지 않고 caution이 남는다(놓친 폼은 caution으로 떨어질 뿐이지만, 과잉 주장은 의미가 다른 동사를 에이전트에 쥐여준다). 지표 불연속: uncovered gap의 checkout/restore 몫이 covered로 이동해 `uncovered_raw_hits`가 내려간다 — `estimated_turns_saved`는 collapse 그룹 밖(1:1 스왑)이라 불변.

- **`git reset --soft`가 답을 얻는다 — `gk undo --soft` (신규 kind `raw-uncommit`).** 분류기는 이 폼을 "gk undo는 인터랙티브 reflog 피커라 스크립트로 못 쓴다"는 이유로 의도적으로 gap에 남겨 뒀는데, 그 전제가 낡았다: undo `--soft`는 비대화 실행에서 `HEAD~1` 기본값을 갖고 `--to <ref>`로 임의 대상에 닿으며 백업 ref까지 기록한다. 이제 covered로 분류되어 hint/훅이 동사를 답한다. `collapseGroupForKind`에는 넣지 않았다 — reset 하나가 undo 하나로 바뀌는 1:1 스왑이라 턴은 줄지 않고, 이 교체가 사는 것은 백업 ref다. 모드 플래그가 충돌하면(`--soft --hard`처럼) git은 **마지막** 플래그를 따르므로 covered를 주장하지 않는다 — target이 있으면 raw-reset-hard의 파괴적 읽기가, 없으면 침묵이 남는다. uncovered reset 몫(실측 12건)이 covered로 이동하는 소폭 지표 불연속 동반.

- **멀티커밋 squash merge를 잡는다 — cherry가 못 보는 것을 merge-tree 콘텐츠 검사가 본다.** `branch clean --squash-merged`의 감지는 `git cherry`(patch-id 동등성)뿐이었는데, GitHub "Squash & Merge"로 **여러 커밋**이 하나로 합쳐지면 합쳐진 커밋의 patch-id가 원본 어느 커밋과도 일치하지 않아 전부 `+` — ambiguous조차 아닌 완전 미감지였다. 가장 흔한 실사용 케이스가 구멍이었던 셈이다. 이제 cherry가 확정하지 못한 브랜치는 콘텐츠 검사로 승격을 시도한다: `git merge-tree --write-tree base branch`의 결과 트리가 base 자신의 트리와 같으면 머지가 no-op — 정의 그대로 "이미 다 반영됨"이다(충돌은 확정적 not-merged). 검증된 squash-merged 후보는 `--force` 없이 `-D`로 지운다 — ancestor가 아니라 `-d`가 거부하는데, `--force`를 요구하면 protected 브랜치까지 후보로 노출되는 잘못된 결합이었다. 같은 검사가 `gk worktree cleanup --merged`에도 들어가 squash-merge된 worktree가 reason `squash-merged`로 후보에 편입되고(`--delete-branches`의 삭제 플래그 재확인 포함), `gk branch list`의 서베이도 거짓말을 멈춘다: `--merged`는 squash-merged 브랜치를 `[squash-merged]` 마커와 함께 편입하고, `--unmerged`는 숨기는 대신 마커만 붙인다(랜딩된 작업을 목록에서 지우는 건 은폐다). list 경로는 cherry 없이 콘텐츠 검사만 쓴다(`EffectivelyMergedSet`, base^{tree} 1회 + 브랜치당 merge-tree 1회) — cherry는 fork point 이후 base 쪽 커밋 전체의 patch-id를 계산해 오래된 base에서 비싸고, 서베이는 기본으로 도는 명령이라서다. 검사 실패는 어디서든 "unmerged" 취급으로 강등된다 — 잘못돼도 지우지 않는 쪽으로만 틀린다. 덤: 실 squash 픽스처 통합 테스트는 cherry가 정말 못 잡는다는 **전제부터 단언**한다 — git이 언젠가 잡게 되면 폴백의 존재 이유가 테스트로 드러난다.

- **`gk --help`가 78개 플랫 나열 대신 9개 워크플로 섹션으로 나온다.** Daily / Branches / Worktrees & watch / Checks & release / Recovery & safety nets / AI / GitHub / Agent & audit / Setup — README의 분류를 help에 이식하되, commit·push는 Daily로(무엇이 구동하든 일상 동사다), 1개짜리 Policies·Continuous 챕터는 이웃에 흡수, 에이전트 동사 5종은 전용 섹션으로 꺼냈다. 배정은 명령 등록 파일 ~70곳이 아니라 중앙 맵 한 곳이고, 테스트가 실제 명령 트리를 걸으며 **미분류 visible 명령이 있으면 실패**한다 — 새 동사가 분류를 빼먹을 수 없다. Easy 한국어 help의 `koUsageTemplate`은 그룹 없는 옛 cobra 기본형이라 그대로면 ko에서 그룹이 안 그려졌는데, cobra 원본 템플릿의 그룹 브랜치를 라벨만 번역해 이식하고 그룹 제목은 기존 swap-and-restore 메커니즘으로 렌더 시점에만 한국어("일상 작업:")가 된다. `snapshot`과 나란히 두 줄을 차지하던 최상위 별칭 `snapshots`는 숨겼다(실행은 그대로).

- **LICENSE 파일(MIT).** README의 MIT 배지는 처음부터 `LICENSE`를 링크했지만 파일이 없었다 — GitHub에서는 깨진 링크, 법적으로는 라이선스 미부여 상태로 Homebrew tap과 install.sh 배포가 돌고 있었다. MIT 전문을 추가한다. goreleaser는 아카이브에 `LICENSE*`를 기본 동봉하므로 이번 릴리스부터 함께 실린다.

### Changed

- **snapshot이 임시 index를 실제 index에서 시드한다 — 전체 트리 재해시 제거.** 종전에는 빈 임시 index에 `git add -A`를 돌려 stat 캐시 없이 저장소의 모든 파일을 다시 해시했다(O(repo bytes)). 한 번씩 부르는 `gk snapshot`에서는 견딜 만했지만, `gk discard`가 경로 하나 버릴 때마다 snapshot을 선행하게 되면서 비용의 자리가 바뀌었다. 실제 index를 복사해 시드하면 변경·untracked 파일만 다시 해시하고, `add -A`가 index를 워킹트리에 맞추는 건 어느 시작점에서든 같으므로 **결과 트리는 동일하다**.

### Fixed

- **전역 `--dry-run`이 그 플래그를 읽지 않는 동사에서 조용히 무시되던 문제 — `gk merge --dry-run`이 실제로 머지를 실행했다.** persistent 플래그라 어느 명령에든 붙지만 소비하는 동사는 일부뿐이었고, 나머지에서는 미리보기라 믿은 호출이 저장소를 그대로 바꿨다 — 안전 플래그의 최악의 읽힘이다. 이제 root의 PersistentPreRunE가 중앙에서 거부한다: 소비 목록에 없는 명령 + `--dry-run`은 실행 전에 `state:"blocked"`(code `dry-run-unsupported`)로 멈춘다. 자체 `--dry-run` 플래그를 가진 명령(ship, reset, discard, branch clean, resolve …)은 cobra가 로컬 플래그에 바인딩하므로 가드에 닿지 않는다. 허용 목록은 처음에 최상위 동사 단위였는데, 리뷰가 정확히 그 결이 구멍임을 잡았다 — `worktree`가 허용이라 `gk worktree remove --dry-run`이 가드를 통과해 **실제로 삭제**했다(bare `gk wip --dry-run`도 실제 커밋). 그래서 leaf 전체 경로 키(`"worktree add"`, `"wip repair"` …)로 재설계해 미등록 leaf는 전부 거부하고, remove/wip에는 진짜 plan-and-stop 미리보기를 넣었다. help/`__complete`는 우회한다(탭 완성 보호). **동작 변화 주의**: 종전에 무시된 채 실행되던 조합이 이제 rc 1로 거부된다 — 그 조합에 의존한 스크립트가 있다면 그것이 정확히 이 수정이 막으려던 사고다. 실패 방향이 핵심이다: 미리보기 거절은 복구 가능하고, 조용한 실행은 불가능하다.

- **`branch clean`/`branch list --merged`가 `base_branch` 설정을 무시하던 문제.** 두 경로 모두 항상 원격의 기본 브랜치를 자동 감지했다 — base가 develop 같은 다른 브랜치로 설정된 저장소에서는 오판이고, 원격이 없는 저장소에서는 치명적 실패다. ship·sync·worktree cleanup이 이미 따르는 규칙대로 설정을 먼저 읽는다. squash 감지 스모크가 원격 없는 저장소에서 즉시 걸려 발견됐고, 회귀 테스트도 원격 없는 저장소에서 돈다.

- **`gk pr create`가 detached HEAD에서 존재하지 않는 명령을 안내하던 문제.** remedy가 `gk branch new <name>`를 지목했는데 그런 동사는 없다 — 에이전트 규약이 remedies 실행을 지시하므로 유령 명령은 루프를 즉시 깬다. 실존 경로 `gk sw -c <name>`로 교정했다.

- **clean 피커의 `[ambiguous]`가 스스로를 설명한다.** cherry가 `+`/`-` 혼합(일부만 반영)이고 콘텐츠 검사도 불일치인 브랜치는 기본 미선택인데, 맨숭한 상태 토큰만으로는 왜 미선택인지 알 수 없었다. `[partially applied — verify before deleting]` 라벨이 이유를 직접 말한다.

## [0.138.0] - 2026-08-13

### Added

- **agents:** default contract install to global scope

### Fixed

- **cli:** clarify occupied worktree recovery

## [0.137.0] - 2026-08-12

### Added

- **`gk agents check`가 훅 배선까지 한 번에 보고한다 — "이 저장소 온보딩됐나"의 나머지 절반.** 계약 블록은 동사를 가르치고, PreToolUse 훅은 raw git이 실행되는 순간에 잡는다. 그런데 `check`는 블록만 보고했다. 그래서 읽는 쪽이 훅을 **설정 파일 모양으로 추론**하게 되는데, 그게 두 번 틀린다: Claude Code는 훅을 스코프별로 **병합**하므로, 프로젝트 `settings.json`의 `PreToolUse`에 `Bash` matcher가 없다는 사실은 글로벌 훅이 뜨는지에 대해 **아무것도 말해주지 않는다.** 실제로 이 세션에서 그 추론으로 "훅이 없다"고 오진했고, 정답은 `gk agents hook status` 한 줄이었다 — 있는 줄 몰라서 안 썼다. 이제 `check` 출력 끝에 `raw-git hook` 섹션이 붙고(JSON은 `hooks[]` + `hook_nudge_active`), 어느 스코프에도 없으면 `gk agents hook install`을 안내한다. 조회는 `hook status`와 **같은 함수**를 쓴다 — 두 번째 구현은 두 명령이 서로 다른 답을 하기 시작하는 지점이다. 부수적으로 온보딩 확인이 2콜에서 1콜로 준다.

### Fixed

- **`gk agents install --dry-run`이 파일을 실제로 고치던 문제.** 명령이 `--dry-run`을 **읽지도 않았다** — 전역 플래그는 받아들이지만 `runAgentsInstall`이 곧장 `installAgentsBlockContent`를 불러 언제나 썼다. 하필 이 명령에서 가장 나쁜 버그다: 이 블록은 사용자가 직접 쓴 지시 파일에, 때로는 **다른 저장소의 `CLAUDE.md`**에 들어간다. "무슨 일이 일어날지만 보자"는 호출이 남의 파일을 말없이 편집했다(실제로 이 세션에서 다른 프로젝트의 `CLAUDE.md`가 v14 → v26으로 바뀌었고, `git checkout --`으로 되돌렸다). 이제 판정과 쓰기를 나눠 dry-run은 쓰기만 건너뛴다 — 판정 코드는 **공유한다.** 별도 코드로 계산한 미리보기는 다른 것의 미리보기이기 때문이고, 회귀 테스트가 미리보기 결과와 실제 실행 결과가 같은지까지 확인한다. 출력도 `would updated … (--dry-run: nothing written)`으로 바뀌어 완료된 쓰기처럼 읽히지 않는다.

- **`gk hint`와 PreToolUse 훅이 `gk context`로는 만들 수 없는 출력을 `gk context`로 안내하던 문제.** `gk context --include=log`는 **현재 브랜치의 최신 N커밋 고정 슬라이스**를 돌려준다 — 다른 ref도, 개수 지정도, 포맷·기간 지정도 없다. 그런데 `isRawContextProbe`는 sha가 안 붙은 `git log`를 전부, 그리고 `--stat`이 붙은 `git show`까지 context probe로 잡고 있었다. 이건 리포트 숫자만의 문제가 아니다 — `gitSegmentFinding`은 감사·`gk hint`·훅의 **단일 소스**라, 훅이 gk의 권위를 달고 "이 명령 대신 `git-kit context`를 쓰라"고 실시간으로 말한다. 실제로 이번 작업 중 `git log --since=2026-07-25 --pretty=%s`를 실행하자 훅이 정확히 그 오답을 띄웠다. 이제 경계는 "gk context가 실제로 답할 수 있는가"다: 다른 ref, 슬라이스보다 많은 개수, 포맷/기간 지정이 붙으면 context probe가 아니다. `HEAD`(와 `@`)는 예외로 남긴다 — 그건 현재 tip이고, 슬라이스가 보여주는 바로 그것이다.

  떨어져 나온 폼은 침묵하지 않고 **`gk log`를 지목한다.** 새 finding kind `raw-log-query`가 그것들을 받는다 — `gk log`는 리비전을 위치 인자로 받고 `-n`·`--since`·`--format`을 가지므로 진짜 답을 준다. 다만 `collapseGroupForKind`에는 **넣지 않았다**: 명령 하나를 명령 하나로 바꾸는 것이라 턴은 하나도 줄지 않는다. `git log A..B`(`raw-range-compare`)에 내렸던 판단과 같다 — 정확도는 얻지만 절감은 주장하지 않는다. 그리고 `gk log`에 스펠링이 아예 없는 `--stat`·`--name-only`·`--until`은 이 kind에서도 빼서 **완전히 침묵시킨다**: 없는 플래그를 쥐여 주는 건 침묵보다 나쁘다(`git rebase <upstream>`을 `gk rebase`가 아니라 `gk sync`로 보낸 이유와 같다). `git show --stat` 역시 침묵으로 돌아간다 — v0.136.0에서 `isRawFullDiff`가 이미 내린 "객체 조회는 빠진 동사가 아니다"라는 판단이 context 경로에만 반영되지 않고 남아 있었다. 경로 지정(`-- <path>`)과 `--grep`은 그대로 `gk find`가 가져간다: 그건 1:1 스왑이 아니라 **측정된 33턴 절감**이라 넘겨주면 손해다.

  **지표 불연속 — 같은 분류기 계열의 세 번째다.** `estimated_turns_saved`, `rate`, `by_group.context`가 한 단 내려간다(`~/.gk/audit-history.jsonl`). 앞선 두 번은 2026-07 턴 추정기 수정과 v0.122.0 분할(5.8% → 3.1%)이었다. **이 경계를 가로질러 비교하면 채택률 하락으로 오독된다** — 줄어든 절감분은 애초에 gk가 전달할 수 없던 몫이다. 함께 출하: 슬라이스 크기가 이름 없는 리터럴이었던 것을 `sessionaudit.ContextLogCommits`로 승격해 분류기·`gk context` 구현·도움말·agents 계약문이 모두 한 곳에서 유도되게 했고(import 방향상 상수는 `sessionaudit`에 있어야 한다), agents 계약문(v25 → v26)의 "arbitrary `git log` forms" 문구를 `gk log`가 표현 못 하는 폼으로 좁혔다 — 그 문장은 예시로 two-ref range를 들고 있었는데 그건 gk가 이미 커버하는 형태였다. `gk` 렌즈(`gkCollapseGroup`)는 의도적으로 대칭화하지 않았다: 그쪽은 "gk 사용자가 턴을 가로질러 재조회했나"를 재는 다른 질문이며, 그 차이를 코드에 명시했다.

### Added

- **`gk session audit --record`가 프로젝트별 내역(`by_project`)도 남긴다 — 채택률이 흔들렸을 때 "왜"를 사후에 물을 수 있도록.** 기록된 한 줄은 그 시점의 집계만 담고 있었다: `adoption_rate`가 36.7% → 15.5%로 떨어져도, 사람들의 습관이 나빠진 것인지 **스캔 창의 구성이 바뀐 것**인지 구분할 방법이 없었다. `--record`는 최신 N개 세션 파일만 훑으므로 조용해진 프로젝트는 창에서 빠지고 새 프로젝트가 들어온다 — raw git을 많이 쓰는 미온보딩 프로젝트 하나가 창의 40%를 차지하면 아무의 습관도 변하지 않은 채로 집계가 몇 포인트씩 움직인다. 실제로 그런 급락이 한 번 있었고, 판정은 "원인 불명"으로 끝날 수밖에 없었다. 이제 항목마다 프로젝트별 `files`/`raw_git`/`git_kit`/`gk_short`가 함께 남아 두 항목을 비교하면 구성 변화가 바로 드러난다(실측 200파일 창 15개 프로젝트 = 약 1.5KB/줄, 주 1회 append).

  전체 코퍼스에 `--since` 창을 겹쳐 보는 것으로는 이 질문에 답할 수 없다 — 그건 다른 표집 축이라, 한쪽으로 다른 쪽의 값을 설명하면 반증 불가능한 이야기가 된다. `HistoryEntry`가 재사용 대신 전용 최소 타입(`ProjectShare`)을 쓰는 것도 같은 이유다: 이 파일은 시간을 가로질러 읽히므로, 리포트의 프로젝트 행에 필드가 하나 붙을 때마다 형식이 따라 흔들리면 안 된다. `rate`는 저장하지 않는다 — 합에서 유도되는 값을 굳이 저장하면 나중에 자기 자신과 어긋날 수 있는 것이 하나 더 생긴다. 이전 항목에는 이 필드가 **없다**(0이 아니라 그때는 재지 않았다는 정직한 신호).

### Fixed

- **`gk session audit --full`이 `uncovered-raw-git`만 subcommand당 1건으로 잘라내던 문제 — 로드맵 판단의 근거가 거기서 끊겼다.** 0.136.0에서 수집 상한을 `--full`과 함께 올릴 때 이 샘플링만 "상한이 아니라 의도된 설계"라며 남겨 뒀다. 의도 자체는 지금도 맞다 — 빈도 높은 subcommand가 슬롯을 독식해 희귀한 것이 예시 없이 출하되는 문제를 막는다. 틀린 것은 그 설계를 `--full`에도 적용한 부분이다. 샘플 하나는 gap이 **있다**는 것까지만 보여주고 **어떤 형태**가 그 gap을 만드는지는 못 보여주는데, 순위를 정하는 건 언제나 형태다: `checkout`은 브랜치 전환과 되돌릴 수 없는 경로 discard로 갈리고, `reset`은 인덱스만 건드리는 `--soft`와 워크트리를 통째로 날리는 bare `--hard`로 갈린다. 앞의 것은 1:1 스왑이라 턴 절감이 0이고 뒤의 것은 안전망 문제다 — 같은 count 안에 있지만 로드맵에서는 다른 항목이다. 이제 `--full`이면 gap도 모든 hit을 남긴다(기본 출력의 subcommand당 1건은 그대로).

  **그리고 이 수정은 곧바로 판정 하나를 뒤집었다.** 직전 로드맵은 "경로 discard가 유일하게 빈발하는 비가역 미커버"라고 주장했고, 교차 검증 패널은 4/4로 "`isRawResetHard`가 `--hard` + 명시적 commit-ish를 요구하니 bare `git reset --hard`도 gap에 남아 있을 것"이라며 근거 부족으로 판정했다. 분류기 동작만 보면 옳은 지적이었고, 당시엔 어느 쪽도 확인할 방법이 없었다 — 정확히 이 상한 때문이다. 이제 세어 보면 gap의 `reset` 27건은 `--soft` 18 · `--mixed` 2 · 기타 7이고 **`--hard`는 0건**이다. `checkout` 27건은 전부 경로 형태, `restore` 19건은 전부 워크트리 덮어쓰기. 즉 비가역 클러스터는 46건 하나로 확정되고, 주장은 결과적으로 옳았지만 그때는 증명할 수 없었다. 덤으로 `remote` 26건도 add 11 · remove 5 · set-url 4 · set-head 3 · prune 3으로 전부 쓰기 작업임이 드러난다 — 읽기 폼이 섞였을 것이라는 가정도 함께 정리된다.

## [0.136.1] - 2026-08-11

### Fixed

- **Stop checkpoint 훅이 rebase/merge 충돌 중 conflict marker를 WIP 커밋으로 만들 수 있던 문제.** Stop 이벤트는 작업 상태와 무관하게 `gk commit --wip`를 실행했기 때문에, 충돌로 멈춘 rebase에서 마커가 남은 문서를 stage하고 HEAD를 전진시켜 Git의 operation state와 실제 히스토리를 어긋나게 만들 수 있었다. 이제 rebase·merge·cherry-pick·revert·bisect 진행 중에는 체크포인트를 조용히 건너뛴다. 함께 고친 `gitstate.Detect`는 linked worktree의 marker를 common git dir이 아니라 worktree별 git dir에서 읽으므로, 별도 worktree에서도 같은 안전 계약이 적용된다.
- **`gk find <query> --path <scope>`가 검색어와 무관한 경로 커밋을 `[path]` 적중으로 반환하던 문제.** `--path`는 query가 있을 때 message/content 검색의 범위를 좁히는 필터인데, path 모드가 query를 버리고 그 경로의 최신 이력을 통째로 후보에 넣었다. 관련 없는 커밋이 결과를 채우고 실제 적중을 `--limit` 밖으로 밀어낼 수 있었다. 이제 query와 함께 쓴 `--path`는 순수 범위 필터이고, query 없는 `--path file`만 파일 이력 검색으로 동작하며 rename 이전까지 따라간다. 모든 적용 가능한 모드를 끈 호출과 Git이 조용히 `now`로 해석하는 잘못된 `--since`도 빈 검색 결과로 위장하지 않고 즉시 실패한다.
- **`gk push`/`gk ship`의 시크릿 스캔이 이미 원격에 올라간 커밋을 다시 위반으로 잡던 문제.** 이력 패스가 `<upstream>..HEAD`를 커밋 단위로 재검사했는데, 그 범위에는 이 브랜치의 upstream에는 없지만 같은 원격의 다른 ref(예: `origin/develop`)에는 이미 있는 커밋이 섞여 들어온다. 결과적으로 이번 push가 게시하지도 않는 과거 이력이 새 유출처럼 보고돼, 손댈 수 없는 발견 위에서 push가 막혔다. 이제 두 패스 모두 `HEAD --not --remotes=<remote>`로 **대상 원격의 어느 tracking ref에서도 닿지 않는** 커밋만 훑는다 — 이는 `git push`가 실제로 게시할 집합과 같고, 한 커밋에서 추가했다가 다음 커밋에서 지워 net diff에서는 상쇄되지만 이력에는 남는 시크릿은 여전히 잡아낸다. 비교점이 없는 첫 push도 같은 제외 규칙을 쓰므로, 매칭되는 tracking ref가 없으면 자연히 전체 이력을 스캔한다.

## [0.136.0] - 2026-08-04

### Added

- **`gk session audit`이 gk 자신의 재조회도 센다 — 채택이 오를수록 지표가 눈멀던 자리.** 기존 턴 지표는 딱 하나를 묻는다: "gk를 **집었다면** 몇 왕복이 줄었나". 그래서 `commandPayloadTrivial`이 git-kit을 부른 턴을 통째로 할인한다 — 설계상 옳지만, `gk context`를 세 턴에 걸쳐 세 번 부른 낭비는 **정의상 0으로 보인다.** 그리고 그 사각지대는 채택률이 오를수록 커진다(13.1% → 36.7%): 남은 낭비가 정확히 지표가 못 보는 쪽으로 이동한다. 이제 같은 탐지기를 렌즈로 나눠 git-kit 세그먼트에도 돌린다 — 간격 허용치·변경 장벽·페이징 가드·주 그룹 귀속까지 전부 공유하고, 어느 바이너리의 세그먼트를 읽는지만 다르다. 결과는 `turns.gk_reprobe`로 **따로** 나간다: 위의 숫자에 절대 더하지 않는다. 합치면 아무 의미도 없는 수가 나올 뿐 아니라, `~/.gk/audit-history.jsonl`이 조용히 세 번째 기준선을 얻는다 — 그 파일은 이미 읽는 사람에게 "경계를 넘어 비교하지 말라"고 경고하는 불연속을 둘이나 갖고 있다. `--record`도 `gk_turns`/`gk_reprobe_saved`를 **덧붙이기만** 한다(이전 항목엔 없음 = 그때는 재지 않았다는 정직한 신호).

  **그리고 이 기능은 자기 자신을 반증했다.** 실측: 최근 7일 **0 / 430 gk 턴**, 30일 **1 / 1465**. 처음엔 1건이 잡혔는데 들여다보니 `gk diff --help` 다음의 `gk diff --digest main...HEAD`였다 — `--help`는 저장소를 읽지도 않으므로 재조회가 아니라 "동사를 익히고 나서 쓴 것"이라, 오탐으로 판정해 제외했다. 즉 이 낭비는 **지금은 없다.** 그래도 계측을 남기는 이유는, 없다는 것을 이제 근거를 갖고 말할 수 있고 채택이 더 오를 때 생기면 잡히기 때문이다. 미지의 verb는 read-only가 아니라 **변경으로 간주**한다 — 잘못 변경으로 보면 절감 하나를 포기할 뿐이지만, 잘못 read-only로 보면 일어나지도 않은 상태 변화를 가로지르는 절감을 주장하게 된다.

- **`git checkout -- <경로>`처럼 되돌릴 수 없는 명령에 힌트가 초록불 대신 경고를 준다.** gk가 못 덮는 명령에는 **침묵**이 정답이다 — 답할 수 없는 질문으로 에이전트를 떠미는 것이 이 분류기 분할이 없애려던 과대주장이니까. 그런데 이 한 형태만은 침묵이 **승인처럼 읽힌다**: `gk hint 'git checkout -- src/a.rs'`가 `ok: no git-kit replacement`라고 답했고, 이건 gk 미커버 명령 중 **커밋 안 된 작업을 되돌릴 수 없이 날리는 유일하게 흔한 명령**이다(실측 30일 18건). 그래서 대체재를 주장하지 않는 별도 축을 뒀다 — `HintResult.Caution`은 `Covered`를 false로 둔 채 "대체 동사는 없다, 다만 `gk snapshot`을 먼저 돌리면 `refs/wip`에 안전망이 남아 되돌릴 수 있다"고만 말한다. 경고는 **절대 차단하지 않는다**: 강제로 보낼 대체재가 없고, 정당한 discard를 막으면 훅을 우회하는 재시도를 부를 뿐이다. 같은 이유로 `hintSeen` 중복 제거도 건너뛴다 — 이건 이미 가르친 교훈이 아니라 **지금 이 명령의 결과**에 대한 경고다. `git checkout <브랜치>`(HEAD 이동)와 `git restore --staged`(인덱스만, `gk unstage`가 덮음)는 제외된다.

### Fixed

- **`gk session audit --full`이 약속만 하고 안 주던 "uncapped evidence"를 실제로 준다.** `--full`의 도움말은 처음부터 "uncapped run commands and evidence"였는데, 상한(`maxEvidence = 5`)이 **수집 시점**에 걸려 있었다 — `--full`은 이미 5건에서 멈춘 데이터의 직렬화만 uncap하고 있었던 것이다. count 425짜리 finding을 5개 샘플로 판단해야 했고, 분포가 필요하면 코퍼스를 다시 grep하는 수밖에 없었다(이번 roadmap 세션에서 실제로 두 번 그랬다). 이제 `--full`이 수집 상한도 함께 올린다: 실측으로 covered finding들이 count와 같은 수의 evidence를 낸다(355/355). `uncovered-raw-git`의 subcommand당 1건 샘플링은 그대로다 — 그건 상한이 아니라 "빈도 높은 subcommand가 슬롯을 독식해 희귀한 것이 예시 없이 출하되는" 문제를 막는 의도된 설계라서다.

- **`gk log --json`이 첫 커밋을 뺀 모든 레코드의 필드를 한 칸씩 밀어서 내보내던 문제.** `sha`는 빈 문자열, `short_sha`에는 40자 전체 SHA, `author`에는 짧은 SHA, `date`에는 이메일, `subject`에는 ISO 날짜가 들어가고 진짜 제목은 `body`로 밀려나 있었다 — `-n 1`만 우연히 멀쩡했다. 원인은 이 호출이 `-z`를 함께 넘긴다는 것이다: 그러면 git이 우리가 넣은 `%x1e` **뒤에** 자기 몫의 NUL을 하나 더 붙이므로, `\x1e`로 자른 두 번째 이후 레코드는 전부 NUL로 시작하고 필드 분리에서 맨 앞에 빈 칸이 하나 생긴다. 이제 레코드마다 선행 구분자를 벗겨낸 뒤 자른다. 잘못된 JSON은 조용해서 더 나쁘다 — 파싱은 성공하고 값만 틀리므로, 이 출력을 믿는 에이전트는 틀렸다는 사실을 알아차리는 데만 왕복을 쓴다. 회귀 테스트의 픽스처가 `-z`가 실제로 쓰는 종료자를 빠뜨리고 있었던 것이 이 버그가 초록불로 출하된 이유라, 픽스처를 진짜 출력 모양으로 바꾸고 두 번째 레코드의 **모든** 필드를 검사하게 했다(제목과 본문만 보면 한 칸 밀림이 그대로 통과한다). 마지막 레코드의 빈 본문 구분자까지 함께 깎으면 필드가 여섯 개로 줄어 그 커밋이 통째로 사라지므로, 그 경우도 픽스처에 넣어 고정했다. 여기서 한 걸음 더 나갔다: 손으로 만든 픽스처는 이 계약을 끝까지 지킬 수 없다 — 픽스처가 틀리면 테스트가 틀린 출력을 정답으로 배운다(이 버그가 정확히 그렇게 출하됐다). 그래서 **골든 왕복 테스트**를 추가했다. 진짜 repo에서 `gk log --json`을 돌리고 **모든 레코드의 모든 필드**를 git 자신에게 물어본 값(`git show -s --format=%H/%h/%an/…`)과 대조한다 — 그 바이트 스트림의 유일한 권위는 git이니까. 실제로 옛 파서를 되돌려 보면 이 테스트가 즉시 잡는다. count와 첫 레코드만 보던 기존 통합 테스트가 놓친 것도 같은 이유로 고정된다: 밀림은 레코드 0은 멀쩡하고 개수도 맞았다.

- **`git show <객체>`를 `gk diff`가 커버한다고 주장하던 문제.** `gk diff`는 두 상태를 **비교**한다. 그런데 `git show <커밋>`은 그 커밋 자신의 패치를, `git show <ref>:<경로>`는 특정 시점의 파일 내용을 출력한다 — 둘 다 비교가 아니고, `gk diff <sha>`는 아예 다른 질문(작업 트리 vs 그 커밋)에 답한다. 실제로 확인해 보면 `git show 7346c8f --stat`은 그 커밋이 바꾼 2개 파일을, `gk diff 7346c8f --stat`은 커밋되지 않은 내 변경 전부를 보여준다. 이 저장소의 자체 계약(CLAUDE.md)도 `git show <object>`를 raw git 영역으로 명시하고 있었다. 이제 `isRawFullDiff`에서 `show`를 빼서 힌트가 침묵한다(`rawGitNonGap`에는 그대로 둔다 — 객체 조회는 빠진 동사가 아니라 원래 git의 일이다). 부수 효과로 최근 7일 턴 절감이 17 → 16으로 줄었는데, **이건 개선이다** — gk가 실제로 줄일 수 없는 턴 하나를 절감분에서 뺐다.

- **`git branch --show-current`를 `gk branch list`로 안내하던 문제.** 이건 브랜치 목록 조사가 아니라 "나 지금 어디 있나"를 묻는 질문이고, 답은 이름 한 줄이다. `gk context`가 가장 먼저 보고하는 것이 바로 그 값이라, 옆에 있는 `git status`·`git log`와 함께 **한 번의 `gk context` 호출로 접힌다** — 반면 `gk branch list`로 보내면 한 줄짜리 질문에 표를 돌려주고 접히지도 않는다(1:1 스왑이라 턴 절감 0). 웃기게도 `raw-branch-list`의 안내 문구 스스로가 "gk context는 현재 브랜치를 보고하지 브랜치 집합을 보고하지 않는다"라고 적고 있었다 — 그 문장이 바로 이 형태를 제외해야 하는 이유였다. 최근 7일 기준 19건이 `raw-branch-list`에서 `raw-context-probes`로 옮겨 갔다.

- **`integration` 그룹이 어떤 런에든 `git-kit pull`을 대체재로 지목하던 문제 — 브랜치 머지에는 틀린 답이었다.** 이 그룹 하나가 pull, fetch+merge, fetch+rebase를 다 덮는데 그룹당 문자열이 하나뿐이라 늘 pull이 나갔다. 실제 세션에서 가장 흔한 모양은 `git fetch origin --prune` 다음 턴에 `git merge --no-ff origin/fix/…`인 fan-in 머지인데, **`gk pull`은 upstream을 합치지 지목한 브랜치를 합치지 않는다** — 안내를 따르면 요청하지 않은 브랜치가 합쳐진다. 훅은 gk의 권위를 달고 나가므로 자신 있는 오답은 침묵보다 비싸다. 이제 런의 마지막 merge/rebase가 동사를 정한다(fetch는 그것을 먹였을 뿐이므로 뒤에 오는 것이 실제로 일어난 통합이다): `git-kit merge origin/fix/169-g5-routing`처럼 ref까지 붙는다. `git rebase <upstream>`은 **`gk sync`로 보낸다 — `gk rebase`가 아니다.** `gk rebase`는 `rebase -i`를 대신하는 히스토리 재작성 플래너라 위치 인자를 아예 받지 않아서, 그걸 지목하면 파싱조차 안 되는 명령을 쥐여 주는 꼴이다. 같은 이유로 `raw-integration`의 커버 목록에서도 `git-kit rebase`를 뺐다. `gk sync`는 base 브랜치 기준이라 ref를 받지 않으므로 ref를 붙이지 않는다 — 없는 문법을 지어내지 않기 위해서다. 세션 요약(reprobe digest)은 그룹 안 런들이 서로 다른 동사로 갈리면 특정 동사를 고르지 않고 그룹 기본값으로 남는다.

- **`gk session audit`과 `gk hint`가 `git log A..B`를 "gk에 대응 명령 없음"으로 답하던 문제.** `gk log`는 리비전을 위치 인자로 받으므로 `gk log main..develop`이 정확히 그 질문의 답인데, 분류기는 이 항목을 capability gap으로 들고 있었다. 두 가지가 동시에 틀어졌다: 감사의 `uncovered_raw_hits`가 몇 배로 부풀어(최근 7일 기준 143 → 20) 진짜 빈 구멍이 허수에 파묻혔고, 더 나쁘게는 `gitSegmentFinding`이 `gk hint`와 같은 소스라서 **PreToolUse 훅이 gk가 처리하는 명령에 대고 raw git을 승인**하고 있었다. 훅은 에이전트가 실제로 읽는 유일한 실시간 지침이므로, 거기 실린 오답은 감사의 숫자보다 비싸다. 다만 이 항목은 `collapseGroupForKind`에 넣지 않았다 — 범위 질의 하나는 질문 하나라서 명령 1:1 교체이고, 턴을 줄이지 않는 교체가 절감을 주장하면 그거야말로 이 지표가 없애려던 허수다.

## [0.135.0] - 2026-08-03

### Added

- **`gk watch`의 변경 피드를 스크롤할 수 있다 — 화면 위로 밀려난 이벤트가 이제 읽을 수 있는 것이 된다.** 피드는 시작부터 화면보다 많은 이벤트를 들고 있었지만 보여주는 것은 언제나 최신 꼬리뿐이었다. 에이전트가 빠르게 편집하는 동안 한 번 눈을 뗀 사이에 한 화면치가 지나가면 **그 사이에 무엇이 바뀌었는지 확인할 방법이 아예 없었다** — 메모리에는 남아 있는데 도달할 수단이 없는 상태였다. pgup/pgdn이 한 페이지씩, shift+↑/↓(또는 J/K)가 한 줄씩 거슬러 올라가고, home은 아직 남아 있는 가장 오래된 이벤트로, end는 라이브 꼬리로 돌아온다. 줌 뷰와 `gk status --watch`에서는 커서가 없으므로 방향키만으로 같은 일을 한다. 스크롤 위치를 **끝에서부터의 거리**로 재는 것이 핵심이다: 그래야 새 이벤트가 도착해도 읽고 있던 줄이 그대로 있는다(앞에서부터 세면 이벤트가 하나 들어올 때마다 화면이 밀려 읽기가 불가능하다). 링 버퍼가 가득 찬 뒤에는 `len(feed)`이 늘지 않으면서 꼬리만 움직이므로, 얼마나 늘었는지는 추가 개수를 직접 세어 알려 준다. 스크롤 중에는 구분선이 **아래에 몇 개가 기다리는지와 돌아가는 키**를 함께 표시한다 — 꼬리를 따라가지 않는 피드와 아무 일도 일어나지 않는 피드는 화면상 구별되지 않고, 라이브 대시보드를 보는 사람이 그것을 추측하게 두면 안 된다. 대시보드 피드의 보관량은 200개에서 1,000개로 올렸다: 화면 밖 이력에 이제 독자가 생겼기 때문이다(단독 피드는 이미 1,000개였다).

## [0.134.0] - 2026-07-25

<!-- review: 아래 Added/Changed 세 항목은 451cb3d·f9cdfc5·3723856의 코드와 주석에서 옮겨 적은 것이다. 의도를 잘못 읽은 곳이 있으면 작성자가 고쳐 주기 바란다. -->

### Added

- **`gk chat`이 gk 명령을 말하기 전에 실제 명령 트리에서 찾아본다 — `gk_suggest`.** chat의 다른 도구는 전부 저장소를 읽으므로 모델의 주장은 구조적으로 근거를 갖는다. 그런데 "다음에 뭘 실행하면 되나"라는 제안만은 본질적으로 앞을 보는 말이라 저장소의 무엇도 그것을 확인해 줄 수 없고, 그대로 두면 모델은 **이 빌드에 없는 하위명령과 플래그를 확신에 차서 지어낸다**. `gk_suggest`는 그 한 걸음을 발명이 아니라 조회로 바꾼다 — 살아 있는 cobra 트리를 걸어 의도에 맞는 명령의 전체 경로·한 줄 요약·주요 플래그·사용 예를 돌려주므로, 명령이 추가·개명·삭제되면 아무도 표를 고치지 않아도 제안 가능한 목록이 따라 바뀐다. 관련성 게이트가 따로 있다: 약 90개 명령의 도움말은 산문이라 어떤 문장이든 **어느 하나와는 단어가 겹친다**("deploy to kubernetes and order pizza"가 `gk batch`의 "an ordered JSON plan" 속 "order"로 걸린다). 점수만으로는 이 우연을 진짜 일치와 가를 수 없으므로, 명령 자신의 이름·별칭에 걸리거나 서로 다른 두 단어가 동시에 맞을 때만 통과시킨다. 못 찾으면 빈 결과가 나가고, 시스템 프롬프트는 그것을 "gk에 그런 명령이 없다"로 읽으라고 못박는다 — **조용한 도구가 자신만만한 오답보다 낫다**. 함께 들어간 프롬프트 규칙은 세 가지다: 답변에 gk 명령을 적기 전에 반드시 조회할 것, 코드를 이해하려고 이 도구를 잡지 말 것(그건 `git_grep`/`file_read`/`git_log`의 일이다), 후속 제안은 정말 쓸모 있을 때 **최대 하나만** 달 것 — 매 턴 붙는 제안은 광고처럼 읽혀 독자가 건너뛰는 법을 배운다.

### Changed

- **도구 호출 줄이 인자와 결과를 사람이 쓸 표현으로 요약하고, 열을 맞춘다.** 이 줄은 흘러가는 대화록을 세로로 훑어 읽는 표다. 그래서 화살표가 매번 같은 칸에 떨어지는 것이 핵심이다 — "git_log를 세 번 불렀는데 전부 빈 결과"가 읽어서 알아내야 하는 것이 아니라 한눈에 보이게 만드는 게 그 정렬이다. `▸ 이름 · 인자 → 결과 · 소요시간` 배치를 80칸(설계할 값어치가 있는 가장 좁은 폭)에 정확히 맞추되, 결과 칸만은 터미널에 남는 폭을 전부 가져간다. 22칸에 고정하면 실제 요약이 단어 중간에서 잘려(`4 changed · 8 untrack…`) 그 칸을 만든 이유인 정보를 정확히 잃기 때문이다. 인자는 그것을 만든 JSON이 아니라 `develop · 5` 같은 구절로 적고, 모르는 도구나 파싱 실패는 압축 JSON으로 물러난다 — 나중에 추가된 도구가 아무것도 안 보여주는 대신 오늘의 동작으로 강등된다. 실패한 줄은 결과 칸을 그대로 재사용하므로 성공한 줄과 폭이 같다.

### Fixed

- **OpenAI 계열 모델이 인자를 자기 내부 봉투에 싸서 보낼 때 첫 라운드를 통째로 버리던 문제.** 이 모델들은 이따금 `{"recipient_name":"functions.git_log","parameters":{...}}`처럼 멀티툴 디스패처의 포장을 그대로 실어 보낸다. **인자는 맞고 포장만 틀린** 상황인데, 이걸 거부하면 모델이 실제로 하지 않은 실수에 왕복 한 번을 쓰고, 그것도 아직 아무 증거도 모으지 않은 **첫 라운드**를 태운다. 이제 `Dispatch`가 봉투를 벗겨 넘긴다 — 어떤 도구가 불렸는지 아는 자리가 거기뿐이라 그 자리여야 하고, 덕분에 모든 핸들러가 따로 손대지 않아도 혜택을 받는다(redaction·capping이 거기 사는 것과 같은 이유다). 봉투가 **명백하지 않은 것은 손대지 않는다** — 오탐으로 진짜 인자를 조용히 버리는 쪽이 진짜 봉투에서 나는 에러보다 훨씬 나쁘다. 다만 `recipient_name`이 실제로 불린 것과 **다른** 도구를 가리키면 벗기지 않고 거부한다: 그건 모델이 A를 지목하고 B를 부른 것이라 인자는 A의 것이고, 그대로 B에 먹이면 헷갈리는 에러를 내거나 더 나쁘게는 엉뚱한 인자로 성공해 버린다. 에러가 양쪽 이름을 다 밝히므로 모델이 한 번에 고칠 수 있다.
- **`gk watch`의 디스크립터가 저장소에 새 파일이 생길 때마다 1:1로 늘어나던 문제 — 앞선 네 번의 fd 수정이 모두 비껴간 경로다.** kqueue에서 감시 중인 디렉터리에 파일이 생기면, 그 파일을 감시하기로 결정하는 것은 gk가 아니라 fsnotify다. 디렉터리에 `NOTE_WRITE`가 뜨면 fsnotify는 `dirChange` → `sendCreateIfNew` → `internalWatch`를 거쳐 **새 파일마다 디스크립터를 하나씩 연다**. 이 일이 fsnotify 안에서 벌어지므로 gk의 회계는 볼 방법이 없었다 — 시작 시점의 트리 걷기는 이미 끝났고, 런타임 승인 경로(`admitRuntimeDir`)는 새 **디렉터리**만 본다. 그래서 `fw.cost`는 시작값에 얼어붙은 채 실제 디스크립터 수만 올라갔다. `WatchList()`로 확인할 수도 없다 — 그건 명시적으로 `Add`한 경로만 돌려주므로(파일 500개를 감시하는 watcher가 3을 보고한다), **관측 가능한 신호가 애초에 없었다**는 것이 이 누수가 네 번 살아남은 이유다. 이제 이벤트 루프가 파일 생성을 예산에 과금하고, 삭제·이름변경은 되돌려준다(kqueue의 `remove()`가 그 fd를 닫으므로, 임시 파일의 생성·삭제 반복이 예산을 한 방향으로 밀어 올리면 안 된다). 예산을 넘기면 EMFILE 때와 같은 경로로 watcher를 통째로 놓아 주고 그 트리를 폴링으로 내린다. 이건 예방이 아니라 탐지다 — fsnotify가 이벤트를 넘기기 전에 이미 fd를 열기 때문에 폭주 구간에서 초과가 먼저 일어난다. 보장하는 것은 **초과 폭이 유계이고 그 뒤 전량 반납된다**는 것이고, 그게 정상 상태를 유한하게 만든다.
- **그리고 예산 자체가 사실상 무한이었다 — 상한을 65,536에서 8,192로 내린다.** 예산은 fd soft limit의 1/3로 잡았는데, 그 soft limit을 올리는 것이 gk 자신이다(`raiseFDLimit`). 셸이 1<<20을 물려주면 나눗셈은 의미를 잃고 `1<<16` 상한이 실제 숫자가 된다 — watcher **하나**가 디스크립터 6만 5천 개를 쥐어도 정당한 셈이다. 실제 트리는 거기 근처에도 못 간다(이 저장소가 약 900개다). watcher의 가치는 트리 크기에 비례해 커지지 않는 반면 비용은 프로세스 전체가 나눠 진다 — 여기서 쥔 디스크립터가 곧 이후 모든 git 서브프로세스에 필요한 그 디스크립터다. 그래서 상한은 "프로세스가 감당 가능한 최대"가 아니라 "watcher가 값어치할 수 있는 최대"를 뜻하게 바꾼다. 그보다 큰 트리는 폴링이 더 나은 거래다.
- **스스로 물러난 watcher가 재시도 쿨다운을 걸지 않아, 다음 동기화가 곧바로 같은 벽에 다시 부딪히던 문제.** watcher가 EMFILE이나 예산 초과로 자신을 해제하면 `forward`는 그 인스턴스를 집합에서 지우기만 했다. 지우기만 하면 다음 라운드가 대체 watcher를 승인하고, 그건 같은 트리를 걸어 같은 벽에 부딪히고, 다시 지워진다 — 디스크립터를 태우며 수렴하지 않는 재생성 루프다. 뒤늦게 발견된 승인 실패도 승인 실패이므로, 이제 같은 쿨다운을 받는다. 그동안 해당 워크트리는 heartbeat 폴링으로 돌아간다. 실측으로는 파일 5,000개까지 예산 안이라 감시가 유지되고(fd 5,015), 10,000개에서 반납이 일어나며(fd 9), 15,000개에서도 9로 고정된다 — 수정 전에는 6,000개 파일이 6,000개 디스크립터였고 상한이 없었다.
- **`gk watch`가 며칠 돌면 "too many open files"로 무너지던 문제 — 원인은 fsnotify의 watcher 해제 누수였다.** macOS/BSD의 kqueue에서는 디렉터리를 하나 감시하면 그 안의 **파일마다** 디스크립터가 하나씩 열린다. 그래서 watcher를 놓아줄 때 전부 반납되는지가 결정적인데, fsnotify 1.9.0의 `Close()`는 자기가 먼저 "닫힘" 표시를 세운 뒤 각 watch를 `Remove`했고, 그 `Remove`는 닫힌 watcher에서 즉시 no-op으로 빠져나갔다(upstream [#732](https://github.com/fsnotify/fsnotify/issues/732)). 결과적으로 kqueue 핸들만 반납되고 파일·디렉터리 디스크립터는 그대로 남았다. `gk watch`는 활성 워크트리 집합이 바뀔 때마다 watcher를 다시 만들기 때문에 이 누수가 계속 쌓인다 — 실측한 프로세스는 fd 상한 10000 중 9989를 붙들고 있었고(같은 파일을 fd 3~4개가 중복 보유), 그 뒤로 모든 git 서브프로세스가 EMFILE로 죽어 대시보드는 "저장소가 전부 unreachable"인 것처럼 보였다. fsnotify를 1.10.1로 올려 해결한다. 회귀는 watcher 생성·해제를 5회 반복한 뒤 반납되지 않은 디스크립터를 세는 테스트로 고정했다 — 1.9.0에서는 627개가 남고 1.10.1에서는 0이다. gk의 fd 예산 로직(soft limit의 1/3, 워크트리별 균등 분배) 자체는 정상이었다.

## [0.133.0] - 2026-07-23

### Added

- **`gk pr create` — PR을 실제로 연다.** 그동안 `gk pr`은 목록을 보여주고 `gk pr new`는 설명문만 만들어줬을 뿐, 정작 PR을 여는 마지막 한 걸음은 GitHub 웹이나 `gh`의 몫이었다. 이제 현재 브랜치에서 base로 가는 PR을 한 명령으로 연다. base는 `--base` > `base_branch` > 원격 기본 브랜치 순으로 정해지고, 제목은 커밋이 하나면 그 subject를, 여럿이면 브랜치 이름을 Conventional Commit 형태로 옮겨 쓴다(`feat/pr-create` → `feat: pr create`). 본문은 기본이 커밋 목록이고, `--ai`를 주면 `gk pr new`와 같은 생성기로 초안을 뽑는다. `--title`/`--body`/`--body-file`(`-`는 stdin)로 언제든 덮어쓸 수 있고, `--draft`·`--web`·`--dry-run`이 따라온다. 토큰은 기존 체인 그대로 — `GH_TOKEN` / `GITHUB_TOKEN` / 이전 `gh auth login`의 저장분을 읽는다.
- **브랜치와 원격이 정확히 같은 커밋일 때만 연다.** GitHub는 자기가 볼 수 있는 브랜치로만 PR을 열 수 있어서, 미push 브랜치는 알아보기 힘든 422로 튕긴다. 그래서 로컬에서 먼저 확인하는데, 양쪽 방향을 다 본다 — PR의 **내용**은 원격에서 오지만 제목과 본문은 **로컬**에서 계산되기 때문이다. 로컬이 앞서면(`branch_ahead_remote`) 방금 쓴 작업이 PR에서 빠지고, 원격이 앞서면(`branch_behind_remote`) 제목·본문이 본 적 없는 커밋이 PR에 딸려 들어간다. 셋 다 — 원격에 아예 없는 경우(`branch_not_pushed`)까지 — `state:"blocked"`로 멈추고 각각 `gk push` / `gk pull`을 remedy로 준다. 대신 push해주지 않는 이유는, 몰래 push해버리면 push 경로에 붙은 비밀정보 스캔과 protected 브랜치 가드가 조용히 사라지기 때문이다. 이미 열린 PR이 있으면 충돌을 보고하는 대신 그 PR을 찾아 번호와 URL을 돌려준다(`created:false`) — 같은 브랜치라도 base가 다르면 다른 PR이므로 head와 base를 함께 걸어 찾는다.

### Changed

- **`gk sw`의 줄 마커가 "이 브랜치가 어디에 있나"를 말한다 — `★ ● ◌ ⊘ ○`.** 종전에는 로컬이면 전부 `●`였고, 로컬-원격 양쪽에 있는지 로컬에만 있는지는 UPSTREAM 컬럼의 `↑ origin/x` / `(local)`을 읽어야만 알 수 있었다. 그런데 그 컬럼은 터미널이 좁아지면 통째로 사라지는 컬럼이라, 정작 화면이 좁을 때 구분이 통째로 없어졌다. 마커는 어떤 폭에서도 살아남으므로 그 자리로 옮겼다: `★` 현재 브랜치, `●` 로컬·원격 양쪽, `◌` 로컬 전용(한 번도 push 안 됨), `⊘` upstream이 원격에서 사라짐, `○` 원격 전용. `●` 판정은 upstream 설정 여부만 보지 않는다 — `git switch -c` 후 `--set-upstream` 없이 push한 브랜치는 upstream이 비어 있어도 원격에 분명히 있으므로, 원격의 동명 ref 존재까지 확인한다(원격 목록은 이미 `r` 토글 카운트를 위해 읽고 있어서 git 호출은 늘지 않는다). gone에 `⊗`가 아니라 `⊘`를 쓴 이유는 `gk wt add` 피커가 `⊗`를 "다른 worktree가 이미 점유"에 쓰고 있어서다. 원 다섯 종류를 외우게 할 수는 없으므로 **부제 아래 흐린 한 줄로 범례**가 늘 붙는다 — 지금 목록에 실제로 있는 마커만 설명하고(원격 행이 숨겨져 있으면 `○` 항목도 없다), 터미널이 좁으면 마지막 항목을 `○ remot…`로 자르는 대신 짧은 표현(`★ here · ● both · ◌ local · ○ remote`)으로 갈아탄다. 상태가 한 종류뿐이면 구분할 게 없으므로 줄 자체가 사라진다.
- **피커 테이블이 색을 폭으로 세지 않는다 — 좁은 터미널에서 컬럼이 부당하게 날아가던 문제.** 컬럼 폭을 `runewidth.StringWidth`로 재고 있었는데, 이 함수는 ANSI 이스케이프를 **눈에 보이는 칸으로 센다**. `● mesh-project-sync ↑32 ↓5` 한 줄이 화면에서는 26칸인데 50칸으로 측정됐고, lipgloss는 그 50칸까지 실제 공백으로 채우니 브랜치 이름과 AGE 사이에 거대한 여백이 생기고, 반응형 컬럼 드롭은 "안 들어간다"고 판단해 UPSTREAM·HASH·WORKTREE를 차례로 버렸다 — 실제로는 전부 들어갈 폭이었는데도. 원인은 bubbles/table의 클리핑(`runewidth.Truncate`)도 ANSI를 모른다는 데 있었다: 폭을 정직하게 재면 이번엔 색 코드 한가운데가 잘려 색이 줄 전체로 번졌기 때문에, 폭을 부풀리는 쪽이 차악이었다. 그래서 테이블 렌더러를 ANSI를 아는 자체 구현으로 바꿨다(`internal/ui/table_render.go`) — 폭은 `lipgloss.Width`로 재고, 클리핑은 이스케이프를 통째로 보존한 채 보이는 칸 수로만 자르며 잘린 자리는 색을 닫는다. 그 결과 할당 폭 = 화면 점유 폭이 되어, 컬럼은 정말로 안 들어갈 때만 드롭된다. 커서 하이라이트·스크롤·`j/k`, `pgup/pgdn`, `g/G` 키는 종전 그대로다. 영향 범위는 `gk sw`뿐 아니라 같은 피커를 쓰는 `gk wt`, `gk branch clean`, PR/이슈 피커 전부다.
- **`gk worktree list`가 "이 worktree 지워도 되나"에 답하도록 컬럼을 다시 짰다.** 기존 `SOURCE`/`DIFF`는 upstream 기준이라 push 여부는 알려줬지만, 정작 판단에 필요한 "이 브랜치가 부모에 없는 걸 들고 있나"는 답하지 못했다. 이제 `BRANCH | HEAD | PARENT | VS PARENT | AGE | PATH`로, 각 worktree의 체크아웃된 커밋(7자, `gk log`·`gk context`와 같은 형식)과 그 브랜치가 측정 기준으로 삼는 부모, 그리고 둘 사이 거리를 나란히 보여준다. `VS PARENT`는 네 가지다 — `● same`(두 tip이 같은 커밋), `● merged`(부모가 이미 다 갖고 부모만 더 나아감), `↑2` / `↑2 ↓66`(여기에만 있는 커밋). 앞의 둘은 초록, 뒤는 노랑이라 스캔 한 번으로 갈린다. 부모는 기록된 `gk-parent`를 우선 쓰고 없으면 히스토리에서 추론하되, 추론된 부모는 흐리게 렌더해 "merged"가 추측 위에 서 있을 때를 구분한다. 부모 ref가 사라졌거나 측정 불가면 `-`로 남긴다 — 조용히 trunk 기준으로 다시 재서 "merged"라고 말하지 않는다. 곁들여 `[dirty +N]` 플래그가 붙는다: 부모와 같아도 커밋되지 않은 작업은 그대로 남아 있고, 그 표시가 없으면 초록 줄이 정확히 잘못된 삭제를 부른다. `--json`에는 `parent_source`/`parent_ahead`/`parent_behind`/`parent_state`가 추가되고 기존 upstream 기준 `ahead`/`behind`는 그대로다.
- **`gk wt` 대화형 화면도 같은 판정을 들고, 삭제 프롬프트가 그걸 말한다.** 목록은 보기만 하고 끝나지만 실제로 worktree를 지우는 건 TUI의 `[d]`라서, 정작 판단 근거가 필요한 자리는 이쪽이었다. `SOURCE` 컬럼을 `PARENT`/`VS PARENT`로 바꿔 커서를 옮기기 전에 각 줄의 상태가 보이고, 삭제 확인 프롬프트는 묻기 전에 그 브랜치의 처지를 한 줄로 말한다 — 부모에 없는 커밋이 있으면 노랑으로 경고하면서 **확인 기본값을 No로 뒤집는다**. 습관적으로 Enter를 눌러 어디에도 없는 작업을 날리는 경우가 정확히 그 한 경우이기 때문이다. 좁은 터미널에서는 `VS PARENT`가 `AGE`보다 먼저 살아남는다(나이는 방치됐다는 힌트일 뿐이고, 부모 대비는 지웠을 때 잃는 게 있는지를 말한다). TUI는 키 입력마다 목록을 다시 그리므로 측정 결과는 비교한 두 커밋으로 키를 만들어 캐시한다 — tip이 움직이면 키가 달라지니 stale 답이 나올 수 없고, 움직이지 않는 동안은 subprocess가 0이다. `--global` 모드는 두 컬럼이 빠진다(다른 프로젝트의 부모는 이 저장소에서 못 잰다).

## [0.132.0] - 2026-07-21

### Added

- **`gk wip repair` — 일반 커밋 경로가 더 이상 손댈 수 없는, 파묻힌 WIP 커밋을 AI 커밋으로 다시 쓴다.** 지금까지 WIP를 되돌리는 길은 HEAD에 있을 때뿐이었다 — `gk commit -f`가 그 체인을 풀어준다. 그 위에 다른 커밋이 여러 개 쌓이면 WIP는 first-parent 히스토리에 파묻혀 더는 손댈 방법이 없었다. `gk wip repair [commit]`은 그 WIP 하나만 골라 임시 worktree에서 diff를 드러내고 `gk commit -f`의 AI 경로로 의미 있는 커밋들로 다시 쓴 뒤, 그 위에 있던 나머지 로컬 커밋들을 `rebase --onto`로 그대로 재생한다. 대상과 그 후손은 전부 로컬(미push)이어야 하고 후손 쪽에 머지 커밋이 있으면 거부한다 — rebase-merges 없이는 안전하게 재생할 수 없기 때문이다. `--yes` 없이는 정확한 재작성 계획만 보여주고, 실행 전 백업 ref를 남겨 실패해도 원래 tip으로 돌아갈 수 있다.

### Fixed

- **`gk commit --abort`가 커밋이 성공한 직후에는 그 작업까지 통째로 지우던 문제.** abort는 `reset --hard` 뒤 dirty 트리만 autostash로 감싸는 방식이었는데, 이 경로가 지우는 대상에는 "다시 하고 싶은 실수"만이 아니라 **이미 성공한 AI 커밋의 내용**까지 들어 있었다. HEAD가 백업 ref를 지나 이미 이동해 있으면 그 사이 생긴 커밋은 하드 리셋으로 그냥 사라졌고, autostash는 워킹트리 변경만 지켰지 커밋된 스냅샷은 지키지 못했다. 이제 리셋은 `--mixed`로 바뀐다 — HEAD와 인덱스만 백업 ref로 되돌리고 워킹트리는 그대로 둔다. 성공한 AI 커밋의 변경분과 그 뒤에 만든 편집 모두 unstaged 상태로 남아 abort 후에도 그대로 보인다. abort의 원래 의도가 "커밋을 취소하고 그룹핑/메시지를 다시 손보고 싶다"였지 "작업을 버리고 싶다"가 아니었으므로, 이쪽이 원래 의도에 맞는 동작이다.
- **`gk rebase --plan`이 `--plan-template`이 내준 `onto` 필드를 무시하던 문제.** 템플릿은 계획을 짤 때 쓴 base를 `onto` 필드에 적어 내보내지만, 그 계획을 다시 먹이는 실행 경로는 이 필드를 읽지 않고 항상 현재 브랜치에서 base를 새로 추론했다. 템플릿을 뜬 시점과 실행 시점 사이에 upstream이 바뀌거나 다른 브랜치에서 실행하면, 계획은 A 위에서 짰지만 실제로는 B 위에서 재생되는 조용한 불일치가 생겼다. 이제 plan의 `onto`가 CLI `--onto`와 같은 권한을 갖는다 — 둘이 다르면 어느 쪽이 맞는지 사용자가 정하게 에러로 막고, plan에만 있으면 그걸 따른다. 곁다리로, 계획은 항상 base 하나 위로만 재생되므로 위치 인자로 range를 넘기는 흔한 습관(`gk rebase --plan main..HEAD`)이 Cobra의 "unknown command" 오류로 흘러가지 않고 `--onto` 사용법을 알려주는 에러로 바로 잡힌다.
- **agents hook의 조언(advisory)이 background 서브에이전트의 git 호출을 막던 문제.** `--mode warn`이 힌트를 보여줄 때 `permissionDecision: "defer"`를 반환했는데, defer는 Claude Code의 정상 권한 플로우로 넘긴다는 뜻이라 상호작용으로 승인/거부를 받을 사람이 없는 background 서브에이전트에서는 그 흐름 자체가 멈췄다. 실제로 막아야 하는 건 `deny`뿐이고, 조언은 명령을 막지 않으면서 `additionalContext`로 안내만 실어야 한다. 이제 `permissionDecision`은 deny일 때만 채워지고(`omitempty`), advisory는 빈 decision + additionalContext만 내보내 정상 흐름을 그대로 통과시킨다.
- **AI commit 그룹핑이 파일 하나를 다른 파일보다 우선할 근거 없이 섞던 두 가지 갭.** 하나는 분류기 프롬프트가 파일마다 상태(added/modified/...)만 보고 크기는 몰랐던 것 — 같은 디렉터리에서 한 줄짜리 사소한 조정 여러 개와 파일 하나를 통째로 갈아엎는 변경이 뒤섞이면, 작은 조정들의 개수에 묻혀 큰 변경이 어느 그룹에 속하는지 신호를 못 받았다. 이제 파일 목록에 `+added/-deleted` 줄 수를 함께 실어 분류기가 "지배적인 변경"을 근거로 판단하게 한다. 다른 하나는 Rust 전용 문제로, 새 모듈 파일과 그걸 참조하는 `pub mod x;` 선언이 서로 다른 커밋 그룹에 떨어지면 중간 커밋이 컴파일되지 않는 히스토리가 생겼다. `PairRustModuleGroups`가 diff에서 새로 추가된 `mod` 선언을 찾아 그게 가리키는 새 모듈 파일을 선언이 있는 그룹으로 옮긴다 — 대상은 추가되거나 untracked인 파일뿐이라 기존 파일이나 무관한 형제 파일은 분류기의 판단을 그대로 따른다.

## [0.131.2] - 2026-07-21

### Fixed

- **`gk commit`의 privacy gate가 문서 예제 키와 같은 값의 반복을 각각 세어, 진짜 자격증명이 0건인데 커밋을 막던 문제.** 임계값은 매치 개수를 셌다. 그래서 AWS가 공식 문서에 쓰라고 공개한 `AKIAIOSFODNN7EXAMPLE` 하나가 픽스처 여섯 군데에 있으면 여섯 건으로 계수됐고, 제보된 실제 사례에서는 그렇게 모인 11건(진짜 자격증명 0건)이 임계 10을 딱 하나 넘겨 abort됐다. **오탐이 임계 예산을 소진하면 진짜 secret이 가려진다** — 그게 이 버그의 실제 비용이다. 게다가 그 상태에서 사용자에게 남는 선택지는 `--skip-privacy`를 습관화하거나 `max_secrets`를 올리는 것뿐인데, 둘 다 앞으로의 모든 커밋에서 게이트를 약화시킨다. 특히 **redaction 기능을 가진 프로젝트일수록 심하다**: 그게 동작하는지 검증하려면 테스트에 secret처럼 생긴 픽스처를 의도적으로 넣어야 하기 때문이다. 이제 임계는 **구별되는 실제 후보의 수**를 센다 — 같은 값이 N번 나오는 건 "N개의 secret"이 아니라 "1개가 N군데"이고, 공개된 예제 키는 애초에 secret이 아니다. 예제·자리표시자 판정은 `gk push`/`gk ship`의 스캐너가 이미 쓰던 것을 그대로 공유하므로(`internal/secrets`에서 export), 같은 값을 한쪽은 통과시키고 다른 쪽은 막던 비대칭도 함께 사라진다. **redaction 자체는 전부 그대로다**: 게이트의 본래 임무는 원문이 원격 provider에 닿지 않게 하는 것이고, 자리표시자 판정은 값 옆의 단어까지 읽는 넓은 휴리스틱이라 "확실히 자격증명이 아님"보다 느슨하다. 공개된 예제 키를 가려서 잃는 건 없지만 "example" 옆에 앉아 있던 진짜 키를 흘리면 잃는 게 크다 — 그래서 **가리되 세지 않는다**. 리포트도 그 차이를 밝힌다: 제외된 항목마다 `(not counted: placeholder | duplicate)`가 붙고, 목록 개수와 임계 숫자가 다른 이유를 한 줄로 설명한다. PEM 블록은 자리표시자 판정에서 면제된다 — 스캐너의 `private-key` 예외와 같은 이유로, 헤더 자체가 모호하지 않은 서명이기 때문이다.

## [0.131.1] - 2026-07-21

### Fixed

- **며칠 띄워 둔 `gk watch`가 파일 디스크립터를 계속 쌓아 프로세스 한도를 잠식하던 문제.** 두 갈래로 샜다. 하나는 **분배** 쪽 — 활성 worktree n개에 예산을 나누면서 최소 64디렉터리 floor를 보장했는데, floor는 정의상 예산을 무시하므로 worktree가 늘어날수록 합계가 프로세스 몫을 넘겼다. 다른 하나는 **회계** 쪽 — watcher는 시작할 때 트리를 걸어 상한을 지켰지만, 시작한 뒤 새로 생긴 디렉터리는 아무 비용도 물지 않고 그대로 등록했다. 빌드 산출물이나 캐시가 계속 만들어지는 저장소에서는 시작 시점엔 상한 안이던 watcher가 실행 중에 조용히 자란다. 두 구멍이 겹쳐 장기 세션 하나가 디스크립터를 만 단위로 물고 있었다. 이제 할당은 예산이 허용하는 수만큼의 worktree만 고른다 — watcher 하나가 최소 1단위를 쓰므로 그보다 많이 선택하는 건 처음부터 지킬 수 없는 약속이다. 런타임에 생긴 서브트리는 **시작 때와 똑같은 상한에 과금되고** 같은 skip 규칙(중첩 `.git`, gitignore)을 적용받는다 — 갓 만들어진 부모는 Create 이벤트가 처리되기도 전에 이미 무시할 자식을 품고 있을 수 있다. 상한을 넘긴 디렉터리는 watcher를 죽이지 않고 그 아래만 heartbeat 폴링에 맡긴다: 부분 커버리지가 커버리지 없음보다 낫다. EMFILE/ENFILE만은 다르게 다룬다 — 그 시점엔 **이미 쥐고 있는 디스크립터가 나머지 전부를 굶기는 원인**이므로, 반쯤 자란 watcher를 붙들지 않고 통째로 놓아 준 뒤 그 트리 전체를 폴링으로 내린다. dashboard 푸터는 그 강등을 눈에 보이게 만든다 — `watch 3/7 · polling fallback · budget …`처럼 감시 중인 수와 자격 있는 수를 함께 적는다. 그전에는 "fs events" 한 줄뿐이라 실제로 몇 개가 감시되는지 알 수 없었고, 조용한 강등은 "이벤트가 안 온다"로만 보였다. 마지막으로 비-TTY `gk status --watch`가 닫힌 fsnotify 채널에서 무한히 수신하며 CPU를 태우던 자리도 함께 막았다 — watcher가 스스로 물러난 직후가 정확히 그 조건이다.
- **에이전트 계약이 `git show`까지 git-kit으로 갈아타라는 뜻으로 읽히던 문제(v25), 그리고 상한 없이 매달릴 수 있던 PreToolUse 훅.** 계약에는 "raw git 대신 git-kit verb를 쓰라"만 적혀 있어서, 대응하는 verb가 애초에 없는 **객체 조회까지** 규칙 적용 대상으로 읽혔다. 그 결과 에이전트가 `git show <sha>`를 `gk context`로 대체하려다 답을 얻지 못하는 일이 생겼다 — `gk context`는 orientation 수집기이지 객체 조회기가 아니다. v25 블록은 대응 verb가 없을 때 raw git이 정답임을 명시하고, `git show <object>`와 임의 `git log` 형태를 그 예로 못박는다. 함께 설치되는 PreToolUse 훅 항목에 5초 `timeout`을 넣었다 — UserPromptSubmit 쪽에만 걸려 있었는데, 정작 도구 호출마다 발화하는 쪽은 상한이 없어서 훅이 멈추면 에이전트도 같이 멈췄다.

## [0.131.0] - 2026-07-20

### Added

- **`gk local --all` — "이 머신에 갇힌 작업이 있나"를 저장소 전체에 묻는다.** 지금까지 `gk local`은 서 있는 브랜치만 봤는데, 정작 위험한 건 **한 번도 push되지 않아 어디서도 보이지 않는 브랜치**다. 그래서 깨끗한 trunk 위에서는 미push 브랜치 두 개와 stash가 옆에 앉아 있어도 "이상 없음"이라고 답했다. `--all`은 모든 로컬 브랜치와 worktree를 훑고 `branches[]` 분해를 덧붙이며, `clean`을 저장소 전체 판정으로 바꾼다. 새 `scope` 필드가 그 `clean`이 어떤 질문에 답한 것인지 밝히는데, 브랜치 하나만 본 clean은 나머지에 대해 아무 말도 하지 않기 때문이다. **확인하지 못한 것은 절대 clean이라 부르지 않는다** — 디스크에서 사라진 worktree나 status 실패는 `unknown`으로 표시되고 clean을 false로 끌어내린다. 같은 이유로 picker용 `loadWorktreeDirtyStates`를 재사용하지 않았다: 그쪽은 200ms에서 끊고 타임아웃을 clean으로 읽으며 untracked를 노이즈로 버리는데, 여기서는 그 untracked 파일이 바로 잃어버릴 작업이다. 미push 판정은 `@{upstream}` 대신 `--not --remotes`로 센다 — upstream이 없는 브랜치도 답을 받아야 하고, "어떤 리모트 ref에서든 닿는가"가 다른 머신이 그 작업을 볼 수 있는지를 결정하는 기준이다.

### Fixed

- **`branch.protected`에 적은 브랜치가 `gk worktree add`의 고아 정리 경로로 지워질 수 있던 문제.** protected 검사가 호출 지점마다 따로 있었고, 나중에 붙은 worktree add 경로는 그 검사를 빠뜨린 채 "지우고 새로 만들기"를 제안했다 — 조건은 worktree가 물고 있는지 하나뿐이었다. 그래서 작업이 develop에서 도는 저장소의 `main`처럼 **아무 데도 체크아웃돼 있지 않은 protected 브랜치**가 `branch -D`로 사라질 수 있었다. 이제 이 패키지의 모든 `git branch -d/-D`가 `deleteBranchGuarded` 한 곳을 지나므로, 앞으로 추가되는 삭제 경로가 정책을 빠뜨리는 식으로 어긋날 수 없다. force는 `-D`를 고를 뿐 **보호를 걷어내지는 않는다** — git의 merged 검사를 무시하는 것과 사용자가 직접 적어 둔 규칙을 무시하는 것은 다른 일이다. 후자는 브랜치 이름을 짚는 확인을 거친 `AllowProtected`만 할 수 있다. 롤백과 `--cleanup`은 `SelfCreated`로 검사를 건너뛰는데, 같은 명령이 방금 만든 브랜치는 지킬 가치가 있는 브랜치일 수 없기 때문이다. base 브랜치는 목록에 없어도 protected로 친다 — 잃으면 ahead/behind와 머지 대상 계산이 전부 무너진다. 고아 프롬프트는 protected 이름에 대해 삭제 항목을 확인으로 감싸는 대신 **아예 보여주지 않는다**: 뜨지 않는 선택지는 잘못 눌릴 수 없고, 실패한 add의 잔해를 치우는 일이 trunk를 삭제 후보로 내놓을 이유는 되지 않는다.
- **`gk merge --into` 뒤 존재하지 않는 명령을 안내하던 힌트.** 완전히 머지된 source에 대해 "also: `gk branch delete <source>`"가 떴는데, `gk branch delete`라는 verb는 애초에 없어서 그대로 따라 하면 실패했다. 이제 실제로 있는 `gk branch clean`을 안내하고, 그 명령은 해당 브랜치를 후보로 집어 올린다. 또 이 권유가 "머지됨"만 보고 발화해서 develop을 main으로 승격하면 develop을 지우라고 말했다 — 사용자가 적어 둔 `branch.protected`와 정면으로 어긋나는 안내였다. 머지 여부는 필요조건이지 충분조건이 아니므로 `mergeSourceCleanable`이 `deleteBranchGuarded`와 같은 정책을 적용한다. 검사가 cli 계층에 있는 이유는 easy 패키지는 힌트 텍스트를 그리는 곳이지 어떤 브랜치를 지워도 되는지에 의견을 갖는 곳이 아니어서다.
- **`gk ship`의 릴리스 후 verify가 이미 갱신된 tap을 옛 버전으로 읽던 오탐.** `raw.githubusercontent.com`은 push 후 몇 분간 캐시된 사본을 내주는데, 그 창이 정확히 릴리스 직후 verify가 도는 구간이다. v0.130.0에서 tap이 이미 넘어간 뒤에도 `tap-cask`와 `cdn-checksums`가 이전 버전을 보고해서 멀쩡한 릴리스가 실패처럼 보였다. contents API는 현재 파일을 돌려준다. `gh` 바이너리도 필요 없어서(공개 저장소에 대한 순수 `curl`) git과 curl만 깔린 곳에서도 검사가 그대로 돈다. 토큰이 있으면 rate limit 때문에 쓰고, 없으면 빈 bearer를 보내는 대신 헤더 자체를 뺀다.
- **v0.128.0부터 `golangci-lint`를 붉게 만들던 죽은 함수 제거(`aiCallContext`).** 모든 `--ai` 표면을 한 질의 파이프라인으로 모으면서 데드라인이 `runAIQuery` 안으로 들어갔고, 이제 모든 호출 지점이 `Timeout: aiCallTimeout(...)`을 넘기므로 호출 지점용 context 헬퍼는 호출자가 남지 않았다. 동작은 바뀌지 않는다 — 이 함수가 걸던 타임아웃은 한 층 아래에서 여전히 걸린다.

### Changed

- **릴리스 preflight가 `lint`와 `test`를 통과해야 태그를 만든다.** v0.128.0부터 v0.130.0까지 세 번의 릴리스 동안 `golangci-lint`가 붉은 채였고 파이프라인의 어느 단계도 그걸 보지 않았다. 내장 `commit-lint`는 커밋 메시지를 볼 뿐 코드를 보지 않고, ship의 watch는 태그가 띄우는 릴리스 워크플로를 따라가는데 그건 브랜치 `ci` 워크플로가 깨진 동안에도 초록이었다. 검사를 앞으로 당기는 이유가 바로 그 비대칭이다: **preflight 실패는 아직 태그가 없으므로 공짜지만, 태그가 공개된 뒤에 발견한 red CI는 수습만 가능하고 되돌릴 수는 없다.** 단계를 명시하면 내장 세트를 대체하므로 기본 세 개를 함께 적어 뒀고, lint를 test보다 먼저 둬서 뻔한 파손이 전체 스위트를 다 돌린 뒤가 아니라 1초 만에 걸리게 했다. 이 저장소 실측으로 lint 1.3초, test 1분 48초, 게이트 전체 1분 50초다.

## [0.130.0] - 2026-07-20

### Added

- **`gk wt`의 add new에서 기존 브랜치를 목록으로 고른다 — 이름을 기억해 타이핑하던 단계 제거.** `[x] existing`을 골라도 브랜치명을 직접 입력해야 해서, "예전에 작업하던 게 뭐였지"에는 답할 수 없는 폼이었다. 이제 브랜치 picker가 열리고 **최근 커밋순**으로 정렬된다 — `gk sw`가 로컬을 알파벳순으로 두는 것과 의도적으로 다르다. sw는 "아는 브랜치로 이동"이라 알파벳 스캔이 맞지만, 이 목록은 "뭘 하고 있었지"에 답해야 하고 그건 시간순으로만 드러난다. 리모트 브랜치는 기본 목록에서 빠져 있다가 `ctrl+r`로 펼치거나 **필터를 입력하는 순간 합류**하므로, 이름으로 찾을 때 스코프를 먼저 넓혀야 한다는 걸 알 필요가 없다. 리모트를 고르면 worktree를 만드는 같은 명령에서 `--track`으로 로컬 브랜치와 upstream이 함께 생긴다(git의 DWIM 대신 명시적 — 여러 리모트가 동명 브랜치를 들고 있으면 모호해진다). 점유 판정에는 **현재 worktree도 포함**된다: 지금 서 있는 브랜치도 두 번째 체크아웃은 git이 거부하므로 다른 worktree가 문 브랜치와 똑같이 쓸 수 없다. 점유된 줄은 숨기지 않고 `⊗` 마커로 어느 worktree가 물고 있는지 밝힌 뒤 선택만 거부하므로, 찾던 브랜치가 목록에서 사라져 당황할 일이 없다. create 토글이 첫 스텝으로 올라갔고(서로 다른 두 흐름을 가르는 선택이라서), worktree 이름은 고른 브랜치에서 제안된다.

### Fixed

- **필터를 입력하는 동안 picker의 액션 단축키가 통째로 먹히지 않던 문제.** `/`로 필터를 켜면 이후 모든 글자가 필터 텍스트로 들어가서, `r`(remotes)·`f`(fetch)·`d`(delete)·`n`(new)이 `esc`를 먼저 누르기 전에는 동작하지 않았다. 사용자 입장에선 "키가 안 먹는다"로 보였고, 필터를 친 뒤 `r`을 누르면 필터가 오염돼 목록이 빈 것처럼 되기까지 했다. 이제 각 액션에 `ctrl` 별칭이 붙어 필터 입력 중에도 발화한다 — `ctrl+r`/`ctrl+f`/`ctrl+d`/`ctrl+n`, `gk wt` picker의 global 토글은 `ctrl+g`. 별칭은 필터 입력창이 키를 보기 전에 가로채므로 같은 조합의 편집용 바인딩(`ctrl+f` 커서 이동 등)보다 우선한다. 평문 글자는 별칭으로 쓸 수 없다 — 그렇게 하면 그 글자를 필터에 입력할 방법이 사라지기 때문이다. 필터 모드의 헬프바도 쓸 수 있는 별칭을 직접 나열하도록 바뀌었다.

### Changed

- **`gk sw` picker의 `D`(force delete) 키 제거 — 확인창에서 승격하는 방식으로 대체.** 터미널은 `ctrl+D`를 `ctrl+d`와 다른 바이트로 인코딩하지 못하므로, 단축키를 `ctrl` 별칭 체계로 옮기면서 대소문자로 갈린 키는 유지할 수 없었다. 이제 `d`로 지우려는 브랜치를 git이 거부하면(미머지·protected·기본 브랜치) 그 자리에서 force 확인창이 뜨고 거부 사유가 그대로 문구에 실린다. 이미 "이걸 지우겠다"고 누른 사용자에게 다른 키를 찾아 다시 누르라고 안내하는 것보다, 결과를 묻는 쪽이 맞다고 판단했다. 현재 브랜치나 리모트 행처럼 git이 어차피 거부할 대상은 승격되지 않는다.

## [0.129.0] - 2026-07-19

### Fixed

- **네트워크 대기 구간에 spinner 추가 — 침묵이 "접속 실패"로 읽히던 문제.** 인자 없는 `gk clone`은 프로필마다 REST 라운드트립을 돌리면서 picker가 뜨기 전까지 아무것도 출력하지 않아, 느린 링크에서 멈춘 것처럼 보였다. 같은 구멍이 난 곳을 함께 메웠다: `gk clone`(프로필별 repo 목록 — 조회 중인 owner를 함께 표시), `gk inbox`, `gk pr`/`gk issue`의 정적 목록과 비-TUI picker 폴백, `gk pr checkout`의 PR fetch, `gk update`의 최신 릴리스 조회(최대 15초)와 아카이브 다운로드. spinner는 stderr에만 그리고 비-TTY에선 no-op이라 `--json`/파이프 출력은 그대로다. 실제 `git clone`은 git이 자체 진행률을 stderr로 내보내므로 손대지 않았고, bubbletea picker가 화면을 잡고 있는 구간(`ghPicker.run`)도 렌더링 충돌을 피해 제외했다. `github_counts`는 캐시 기반 부가 정보라 조용한 동작이 설계 의도이므로 그대로 뒀다.

### Added

- **`gk agents hook install --stop-commit` — 세션 종료 체크포인트 훅.** Claude Code의 Stop 이벤트에 `gk agents hook run --stop`을 등록해, 커밋 안 된 작업을 남긴 채 세션이 끝나면 `gk commit --wip`로 체크포인트 하나를 남긴다. 나머지 두 훅과 달리 **git 히스토리에 쓰기 때문에 opt-in** — 그냥 `install`은 절대 등록하지 않고, 플래그 없이 다시 `install`하면 기존 항목을 제거한다. 핸들러는 끝까지 fail-open이라 repo가 아니거나, provider가 없거나, 타임아웃이거나, 자식이 실패해도 stderr 한 줄만 남기고 exit 0 한다(세션을 실패시키는 훅이 체크포인트를 한 번 거르는 훅보다 나쁘다). `stop_hook_active`가 켜져 있으면 즉시 빠져나와 Stop 연속 실행에서 커밋이 반복 적재되지 않는다. 체크포인트는 자식 프로세스로 돌고(cobra 전역 플래그 상태 격리 + 데드라인 강제) settings 항목의 `timeout`에 그대로 쓰이는 120초 상한이 걸려, 멈춘 provider가 세션을 붙잡지 못한다. 상한에 걸려도 파일은 워킹트리에 그대로라 다음 세션이 다시 체크포인트한다. `uninstall`은 세 훅을 함께 제거하고 `status`는 셋 다 보고한다. `--stop-only`는 체크포인트 훅만 등록하고 기존 PreToolUse/UserPromptSubmit 항목은 손대지 않는다(`--stop-commit` 함축) — Claude는 PreToolUse를 project와 global에서 병합하므로, steering 훅이 이미 다른 스코프에 있는데 repo에 또 설치하면 두 번 발화한다.
- **`gk commit --wip` — 체크포인트 커밋 모드.** `WIP(scope): <요약>` 헤더의 커밋 하나만 만든다. 체크포인트는 정의상 한 덩어리라 classify를 통째로 건너뛰므로 provider 호출이 2회+에서 **1회**로 줄고, 그만큼 세션마다 돌릴 만큼 싸진다. 핵심 계약은 **AI 실패로 작업을 잃지 않는 것** — provider가 없거나, 타임아웃이거나, 응답이 깨져도 `WIP(scope): checkpoint — N files (no AI summary)`로 떨어뜨려 반드시 커밋한다. secret 스캔과 노이즈 가드는 그대로 적용되고, `--force`와 `--no-wip-unwrap`을 함축해 무인 실행에서 리뷰 프롬프트에 멈추거나 자기가 쌓는 체인을 되감지 않는다. 헤더 철자는 `gk commit`이 unwrap하는 WIP 패턴에 일부러 맞춰서, 체크포인트를 쌓다가 나중에 `gk commit` 한 번으로 정식 Conventional Commit으로 접는 왕복이 설정 없이 닫힌다. 에이전트 Stop 훅처럼 사람이 안 보는 자리에서 쓰라고 만든 모드.

## [0.128.0] - 2026-07-19

### Added

- Every `--ai` surface now names the **model that actually answered**, not just
  the provider. Progress lines read `via openai (kiro/claude-haiku-4.5)`, and the
  answer itself carries a credit footer — an OpenAI-compatible endpoint can be
  pointed at any model, so `via openai` alone was true and uninformative.
  - A cache hit is credited `openai · cached` with **no model named**: the cache
    key folds in the provider but not the model, so the stored text may predate a
    model change.
  - After a fallback failover the credit names the provider that actually ran,
    not the head of the chain.
- `--no-cache` on `gk status --ai`, `gk log --ai`, `gk pr new`, `gk review`,
  `gk changelog`, and `gk merge`. Previously only `gk log` could re-ask, and the
  alternative was deleting `.git/gk-ai-cache` by hand. It suppresses the cache
  **read** only — a fresh answer still populates the cache.
- `gk status --ai` sends a **change shape**: per-file added/deleted counts plus
  the declarations git names in its own `@@ … @@` hunk context. Without it the
  assistant saw file *names* only and could do no better than restate the file
  count. It ships no code body, so it stays far cheaper and narrower than
  `include_diff`, which keeps its default of `false`.
  - New config: `ai.assist.include_shape` (default `true`) and
    `ai.assist.recent_commits` (default `5`).
- `gk log --ai` gains a time axis and magnitude: commit dates and a span
  sentence ("20 commits spanning 11 hours"), hotspot files ranked by touch count
  and tagged `code`/`docs`, and a `merge_state` sentence naming both sides.

### Changed

- `gk status --ai` leads with **what the change is**, not which command to run.
  gk already computes the recommended commands with their reasons, so asking the
  model to pick one and justify it produced a translation of a table gk already
  had. The contract is now `WHAT` / `WATCH` (only on a real problem) / `NEXT`.
- `gk log --ai` moves from one dense paragraph to `STORY` / `SHAPE` / `WATCH`,
  where `SHAPE` reads the commit-type mix against the span rather than reciting
  it.
- All six `--ai` surfaces run through one shared query pipeline. They had drifted
  apart — two different privacy/cache orderings, so two different cache-key
  inputs, and a fix made on one surface could not reach the others.
  - Cache keys are now derived from the redacted payload on every surface, so
    existing cached answers miss once and repopulate.

### Fixed

- A fenced plain-text response from a CLI provider (gemini / qwen / kiro /
  anthropic) lost its real subject: the fallback parser ran on the unstripped
  text, so the opening ``` became the commit subject and the actual subject line
  was dropped.
- `gk merge --ai` passed the caller's context straight to the provider, so a slow
  or wedged provider hung the whole merge with no recourse but Ctrl-C. It is now
  bounded by `ai.chat.timeout`, and gained `--show-prompt` support along with the
  rest of the pipeline.
- `gk review` credited its answer to the provider handle rather than the answer,
  so cache hits lost the `· cached` marker and a failover named a provider that
  never ran.
- `gk status --ai` gated its untrusted-data instruction on the change shape, but
  recent commit subjects ship on every run — including with `include_shape` off
  and on a clean tree. The guard is now unconditional.

## [0.127.0] - 2026-07-19

### Changed

- `gk pr` / `gk issue` / `gk inbox` are **interactive by default in a terminal**,
  matching `gk switch` / `gk worktree` / `gk clone`: the listing opens in the
  table picker with type-to-filter, instead of printing a static list.
  - Keys: `enter` open in browser · `c` check out the PR (`gk pr checkout`) ·
    `y` copy the URL · `o` open the **scope layer** · `a` toggle open/all. The
    typed filter is preserved across actions.
  - The scope layer is a second picker listing this repository, your own
    account, every organization you belong to (`/user/orgs`), and the inbox —
    so you can move between owners without leaving the command. Without a token
    it still offers the repo and whatever `github.owner`/origin resolved.

### Fixed

- The interactive picker ignored an explicit `--org <name>`, re-deriving the
  owner from `github.owner`/origin instead (so `gk pr --org jinwoo-j` listed
  origin's org). It now inherits the scope already resolved for the run.
  - Non-interactive runs are unchanged: `--json`, `GK_AGENT=1`, pipes, and CI
    still print the static list. `--list` forces the static list in a terminal;
    `--pick` forces the picker.
  - An empty scope offers a way out inline ("press o to widen the scope")
    rather than just printing nothing.

## [0.126.0] - 2026-07-18

### Added

- `gk pr` / `gk issue` / `gk inbox` filter and output flags:
  - `--review` (PRs awaiting your review, `review-requested:@me`), `--assigned`
    (`assignee:@me`), `--author <user>`, `--assignee <user>`, `--label <name>`
    (repeatable), and `-q/--query` for raw GitHub search qualifiers appended
    verbatim (e.g. `is:draft`). `--sort updated|created|comments` and `--limit N`.
  - `--url` shows the full item URL as a trailing column — a bare `https://` URL
    is auto-linked by virtually every terminal, including ones that don't render
    `--links`' OSC 8 hyperlink (e.g. Warp).
  - `--web` opens the results in the browser as a github.com search; `--pick`
    chooses an item interactively (TUI) and opens it.
- `gk pr checkout <n>` — fetch a pull request's head via `refs/pull/<n>/head`
  (works for fork PRs too) and switch to a local `pr/<n>` branch. git only, no
  API/token.

## [0.125.0] - 2026-07-18

### Added

- `gk follow` gained a GitHub **events engine** alongside the original
  ref (ls-remote) engine, selected by `--engine ref|events|auto` (config
  `follow.engine`, default `auto`):
  - `--on <trigger>` fires the hook on GitHub activity (repeatable, OR):
    `pr:merged`, `pr:opened`, `pr:closed`, `pr:label=<name>`,
    `pr:review[=state]`, `issue:opened`, `issue:closed`, `issue:label=<name>`,
    `issue:comment`. Default trigger is `pr:merged`.
  - Polls the repo Events API with an **ETag** (304s are free), persists a
    cursor so restarts never re-fire, and **baselines** on first run (no
    deploy of the existing backlog).
  - The hook receives event context as env: `GK_EVENT_TYPE`, `GK_EVENT_ACTION`,
    `GK_ACTOR`, `GK_PR_NUMBER/TITLE/BASE/HEAD/MERGED`, `GK_ISSUE_NUMBER/TITLE`,
    `GK_LABEL`, `GK_REVIEW_STATE`, `GK_TRIGGER`.
  - `gk follow <branch> --on pr:merged` composes: mirror `<branch>` (the shared
    destructive-but-recoverable reset), then run the hook — deploy on merge.
  - `auto` picks the engine from token presence: no `--on` → ref; `--on` with a
    token → events; **no token** falls back to the ref engine for merge-only
    triggers (loud warning, PR filters lost) and warns that API-only triggers
    (labels/issues/reviews) need a token or a public repo. ref mode
    authenticates via SSH/credential-helper, so "deploy on merge" works on
    private repos with no GitHub token.

- `gk pr` now **lists open pull requests** via the GitHub search API — the
  current repo by default, a whole org/account with `--org [name]`, or only
  yours with `--mine`. `--state open|closed|all` and `--json` supported. One
  search resolves an org scope server-side, with no per-repo loop.
- `gk issue` — the same listing for issues (`--org`, `--mine`, `--state`, `--json`).
- `gk inbox` — every open PR and issue involving you (`involves:@me`) across
  all repositories in a single search. Requires a token to resolve `@me`.
- GitHub open PR/issue counts across `gk context` and `gk status`, backed by a
  shared on-disk cache (`.git/gk-github-cache`) with a per-surface fetch policy
  (`off` | `cache` | `ttl` | `force`), configurable under `github.counts`:
  - `gk context` (bare) now shows the counts by default — policy `cache`, so it
    stays read-only and offline (shown only when the cache is warm, with an
    `as_of` age).
  - `gk context --include=github` — explicit refresh, policy `ttl` (default
    3-minute freshness window); still excluded from `--include=all`.
  - `gk status --vis github` (opt-in via `--vis`/`status.vis`) — policy `cache`
    by default, so the hot path never fetches or spends the search rate limit.
  - `gk pr` / `gk issue` on the current repo warm the cache for free
    (`warm_on_list`, partial: PR listing refreshes the PR count, issue the
    issue count).
  - Every surface's policy is independently settable, e.g.
    `gk config set github.counts.include force`,
    `gk config set github.counts.ttl_minutes 5`.
  - The list output is colored and column-aligned (runewidth, ANSI-safe): a
    single `PR#4` / `issue#128` token, labels, faint author/age, no emoji.
    `--links` turns the token into a clickable terminal hyperlink (OSC 8) to
    the item's URL.
- `github.owner` config key — the default org/account `gk pr --org` and
  `gk issue --org` use when no name is given (falls back to origin's owner).
  Auth is reused from `GH_TOKEN` / `GITHUB_TOKEN` / `gh auth login`.

### Changed

- **BREAKING:** the AI PR-description generator moved from `gk pr` to
  **`gk pr new`** (same flags: `--output`, `--dry-run`, `--provider`,
  `--lang`). Bare `gk pr` now lists PRs.

## [0.124.0] - 2026-07-17

### Added

- **`gk clone`을 인자 없이 치면 설정된 계정의 원격 저장소를 목록에서 골라 clone한다.** 종전엔 인자가 필수라 `owner/repo`를 알고 있어야 했는데, 어떤 레포가 있는지 자체가 궁금할 때가 많다. 이제 맨 `gk clone`은 `clone.hosts`에 `owner`가 설정된 github 프로필(예: `personal`→JINWOO-J, `x-mesh`→x-mesh)의 저장소를 나열해 필터 가능한 인터랙티브 피커로 보여주고, 고른 것을 clone한다. 목록은 `gh` 바이너리 없이 `api.github.com` REST를 직접 호출해 가져온다 — 토큰은 `GH_TOKEN` → `GITHUB_TOKEN` → `gh`가 저장해 둔 인증(`~/.config/gh/hosts.yml`을 파일로 읽음, `gh` 실행 아님) 순으로 자동 탐지하고, 셋 다 없으면 비인증으로 폴백한다(public 저장소만, 시간당 60회 제한). SSH 키는 clone/push의 git 와이어 프로토콜을 인증할 뿐 이 REST API는 인증하지 못하므로 목록 조회의 토큰 소스가 아니다 — 토큰이 없으면 대상 owner의 private 저장소는 목록에 안 뜬다. 여러 프로필은 동시에 조회하고, 고른 `owner/repo`는 기존 `ResolveURL` 경로로 태워 프로필의 protocol/ssh_host 설정을 그대로 따른다. github.com이 아닌 host의 프로필(gitlab 등)은 이 목록에서 빠진다(REST 클라이언트가 github 전용). ([README.md](README.md))

- **`gk worktree rename` — 링크된 워크트리를 옮기고, 원하면 브랜치까지 개명한다.** 기본은 디렉터리만 이동한다(`git worktree move`) — 브랜치·upstream·gk-parent 메타데이터는 건드리지 않는다. `<new-name>`은 `gk worktree add`와 같은 관리 레이아웃으로 해석돼(맨 이름이면 `<worktree.base>/<project>/<name>`, 절대경로면 그대로), `--with-branch`를 주면 체크아웃된 브랜치도 같은 이름으로 개명한다(`git branch -m`). protected 브랜치(main/master/develop)에 `--with-branch`는 거부하고(디렉터리만 옮기라고 안내), gk-parent가 옛 브랜치 이름을 가리키던 자식 브랜치는 새 이름으로 재작성한다. 잠긴 워크트리는 `gk worktree remove`와 같은 규칙(홀더가 사라졌으면 `--force`, 살아 있으면 `--force-locked`)으로 다루고 새 경로에 잠금을 복원하며, 메인 워크트리는 개명할 수 없다. ([docs/commands.md](docs/commands.md))

- **`gk watch` 헤더의 볼륨 지표를 "안 나간 일"과 "흐름" 두 묶음으로 가른다.** 종전엔 미커밋 diffstat(`4 files +272 −6`)과 세션 Δ(`Δ +130 −6 over 3 files`)가 같은 `+X −Y` 셀에 같은 `·` 구분자로 나열돼, 어느 쪽이 "지금 미커밋"이고 어느 쪽이 "watch 켠 뒤 누적"인지 라벨을 읽어야 구분됐다 — 여기에 미푸시 지표까지 얹으면 서로 구분 안 되는 셀 세 개가 된다. 이제 두 묶음으로 나뉜다: **안 나간 일**은 미커밋 diffstat(`~`, 커밋하면 0으로 리셋)과 미푸시 커밋 수(`↑N unpushed`, 커밋됐지만 안 밀린 것 — 워크트리별 ahead 합산), **흐름**은 `Δ`(커밋해도 안 사라지는 시작 이후 누적, `over N files` 꼬리는 제거). 둘 사이는 dim `│` 하나로 가르는데, 나눌 pending이 있을 때만 그린다. 폭이 좁으면 세그먼트가 오른쪽부터 접히고(흐름 → 미푸시 → 미커밋 순, count는 절대 안 접힘), `│`는 자기가 가르는 pending 세그먼트가 다 살아 있을 때만 그려져 외톨이 구분자가 남지 않는다. ([docs/commands.md](docs/commands.md#gk-watch))

### Fixed

- **`gk ship` preflight과 `gk lint-commit`이 merge 커밋을 검사해 릴리스를 막던 문제.** commit-lint가 릴리스 범위(`<tag>..HEAD`)의 **모든** 커밋을 Conventional Commits로 검사했는데, git이 자동 생성하는 `Merge branch '...'` 헤더는 타입이 없어 항상 `header-invalid`로 걸린다 — merge를 정당하게 쓴 브랜치에서 릴리스가 통째로 막혔고(`gk ship`이 squash/force-push를 권하지만 이미 push된 커밋은 재작성할 수 없다), 대안이 전부 공유 히스토리 재작성이라 막다른 길이었다. 이제 `git log`에 `--no-merges`를 붙여 merge 커밋을 검사에서 제외한다 — 표준 commitlint의 기본 `ignores` 동작과 동일하다. `gk ship`의 preflight와 `gk lint-commit` 양쪽에 적용된다.

- **`gk chat` REPL 입력이 한글/CJK 넓은 글자를 정확히 지운다.** 프롬프트가 `golang.org/x/term`의 라인 에디터를 썼는데, 이 에디터는 룬 하나가 터미널 셀 하나라고 가정한다 — 한글·CJK·와이드 이모지처럼 두 셀을 차지하는 글자를 지우면 반쪽 글자 잔상이 남았다. `x/term`의 `terminal.go`를 `internal/lineedit`로 vendor하고 go-runewidth로 커서 열 계산(`visualLength`/`moveCursorToPos`/`setLine`/`eraseNPreviousChars`)을 셀 단위로 정확히 맞췄다. 하드웨어 커서를 0열에 세워 터미널 IME preedit를 깨뜨리는 bubbletea 인라인 렌더러와 달리, 이 방식은 캐럿을 논리 셀 위치에 둬 한국어 IME가 제자리에서 조합된다. `chatLineReader`를 `lineedit.NewTerminal`에 배선하고 실제 터미널 크기를 넘겨 줄바꿈도 정확해졌다.

## [0.123.0] - 2026-07-16

### Added

- **`gk chat`이 저장소 코드로 답할 수 있는 질문을 사전지식이 아니라 실제 코드에서 찾아 답한다.** chat은 "read-only git·code 탐색 어시스턴트"인데도, "이 저장소에서 원격 변경을 확인하는 커맨드가 뭐야?"처럼 코드에 답이 있는 질문을 파일 한 번 안 열고 일반 git 지식으로 답하곤 했다 — 도구를 쓰라는 규칙이 권고(advisory)라 모델이 "아는 질문"으로 판단하면 조사를 건너뛰었기 때문이다. 두 겹으로 조사를 강제한다: 시스템 프롬프트의 규칙을 "저장소로 답할 수 있는 질문이면 반드시 탐색 도구를 먼저 호출하라"는 명령형으로 바꾸고 few-shot 예시와 저장소-무관 질문 예외를 명시했고, 엔진에는 코드로 답할 수 있는 질문(`IsCodeAnswerable` — 순수·결정적 키워드 휴리스틱, 한글 substring + 영어 whole-word, 애매하면 트리거하지 않는다)에 도구 0회로 답이 나오면 "코드부터 조사하라"는 재프롬프트를 **최대 1회** 주입하고 답을 재생성한다(무한루프 없이 통과). 실측: "원격 변경 확인 커맨드?"가 1라운드 `git fetch`(사전지식)에서 5라운드 `gk follow`(`cmd/follow.go` 인용)로 바뀌었다.

- **`gk context --include=release`가 미출시 커밋을 릴리스 브랜치 기준으로 센다.** release 섹션이 미출시를 `<태그>..HEAD`(2-dot 조상 기준)로 셌는데, squash-merge 워크플로에서는 이미 릴리스 브랜치에 (squash로) 나간 작업의 원본 커밋이 그대로 카운트돼 미출시량이 과대계상됐다 — "태그 이후 38커밋"이 실제로는 6개만 미출시인 식이다. 이제 릴리스 브랜치가 해석되면 `origin/<base>..HEAD`도 함께 계산해 `unreleased_count`/`unreleased_commits`/`base_ref`와, 태그 총계에서 미출시를 뺀 `already_on_base`(착시를 드러내는 값)를 append-only 필드로 추가하고, 텍스트 출력은 미출시 수를 앞세운다(`release: 6 unreleased vs origin/main · 38 since v0.155.0`). 태그가 없어도 릴리스 브랜치가 해석되면 섹션이 나온다. 한계: 2-dot 조상 비교는 merge/rebase/ff로 base에 도달했거나 base가 머지백된 경우만 제외하며, 머지백 없는 순수 squash 원본은 git 구조상 완전히 걸러낼 수 없다(patch-id도 N:1 squash는 못 잡아 채택하지 않았다).

### Changed

- **`gk chat`의 읽기 전용 도구가 미지원 인자를 자기교정 에러로 돌려주고, 손이 먼저 가는 입력을 받는다.** 모든 chat 도구가 unknown 필드를 엄격히 거부하는데, 에러가 "unknown field X"만 말하고 "그럼 뭐가 허용되는지"는 알려주지 않아, 모델이 근접 오타(`start_line` 등)에 갇혀 라운드를 태웠다(`file_read`가 큰 파일을 라인 범위로 페이징하려다 스톨한 게 그 사례다). 이제 `strictUnmarshal`이 unknown-field 에러에 그 도구가 받는 필드 목록을 붙여, 오타·동의어가 1회 재시도로 자가 복구된다. 아울러 실제 공백과 최다 오타를 메웠다: `file_read`에 `start_line`/`end_line`(1-based, inclusive)로 큰 파일 페이징, `git_diff`에 `staged`(스테이징 diff를 볼 방법이 없었다), `git_log`에 `author`/`since`/`until`(값은 `--flag=value`로 넘겨 옵션 인젝션 불가), 그리고 `git_log`/`git_diff`/`git_grep`이 복수 `paths`의 단수 별칭 `path`를 받는다.

## [0.122.3] - 2026-07-15

### Fixed

- **`gk branch clean --gone`가 merged 브랜치와 base 자신까지 후보로 끌어오던 문제.** `--gone`은 "merged 대신 gone인 브랜치를 대상으로"라고 문서화돼 있는데, 수집기가 merged 목록을 조건 없이 항상 긁어와 `--gone --force` 한 번에 현재 브랜치(main/develop)까지 삭제 후보로 노출됐다. `--gone`일 때는 merged 수집을 건너뛰도록 고쳤다 — `--all`은 기존대로 전부 포함한다.
- **`gk branch clean` 삭제 실패 메시지가 git의 raw 조언을 그대로 흘리던 문제.** 미머지 브랜치를 `--force` 없이 지우려 하면 브랜치마다 `hint: run 'git branch -D ...'` / `hint: Disable this message with ...` 두 줄이 그대로 찍혀, 여러 개를 한 번에 지울 때 화면을 도배했다. 이제 첫 줄만 남기고, 미머지로 건너뛴 개수를 모아 `--force` 안내 한 줄로 대체한다.
- **`gk branch list --merged`/`--unmerged`의 컬럼 정렬이 업스트림 유무에 따라 어긋나던 문제.** 브랜치 이름만 고정폭이던 출력을 다른 명령(`gk sw`, `gk worktree list`)과 동일한 동적 컬럼 폭 계산으로 바꿨다. 기준 브랜치(base)가 무엇인지 요약줄에 명시하고, base 자신은 항상 결과에서 제외한다(자기 자신에 "merged"된 건 의미 없는 노이즈였다). DIFF 컬럼은 ahead(초록 ↑)/behind(빨강 ↓)로 색을 입혔다.

## [0.122.2] - 2026-07-15

### Fixed

- **`gk commit --abort`가 커밋 안 된 워킹트리 편집을 영구히 지우던 문제 — autostash 경로로 통일.** `AbortRestore`가 `git reset --hard`를 raw로 직접 호출했는데, `--hard`는 추적 파일의 워킹트리 변경을 그대로 버린다 — 그 변경은 스테이징도 커밋도 된 적이 없어 되돌릴 git 객체가 아예 없다. `gitsafe.Restorer.Restore(WithAutostash(true))`로 위임해 `undo`/`wipe`/`timemachine`과 같은 안전망(stash push → reset --hard → stash pop)을 태우도록 고쳤다. 클린 트리에서는 autostash를 건너뛴다 — 무조건 stash push하면 아무것도 안 쌓이는데 뒤이은 pop만 실패해 존재하지도 않는 충돌을 오보하기 때문이다.
- **`gk commit`을 하위 디렉터리에서 실행하면 경로가 겹쳐 실패하던 문제.** 커밋의 실행기가 `--show-toplevel` 정규화 없이 그대로 cwd를 썼다 — 분류기가 내려주는 저장소-루트-상대 경로(`web/src/x.ts`)가 하위 디렉터리 cwd와 재결합되어 `web/web/src/x.ts`로 깨지고 `git add`가 "could not open directory"로 실패했다. 진입 시점에 실제 루트를 한 번 resolve해 고정하도록 고쳤다 — `status`/`apply`/`ship`/`switch` 등 다른 명령들과 동일한 방식이다.

## [0.122.1] - 2026-07-15

### Fixed

- **`gk merge` AI 플랜이 diverged 브랜치에서 receiver 고유 커밋을 "삭제"로 오표시하던 문제 — 머지 플랜 diff를 3-dot으로 교체.** `buildMergePlanPayload`가 AI에 넘기는 diff를 `git diff --stat HEAD..target`(2-dot, tip 대 tip 비교)로 계산했는데, non-fast-forward 머지에서는 이 방향이 receiver(HEAD)에만 있는 커밋을 "target에서 삭제된 것"으로 뒤집어 보여준다 — 실제로는 머지가 그 커밋을 그대로 유지하고 source 변경만 추가하는데도, 플랜은 "대규모 삭제·런타임 에러 위험"을 경고해 안전한 additive 머지를 사용자가 겁먹고 abort하게 만들었다. `merge-base..target`(3-dot)으로 바꿔 실제 머지 산출물과 일치시켰다 — `git merge-tree --write-tree` 결과 트리와 대조해 검증. incoming 커밋 목록(`log --oneline HEAD..target`)은 원래도 옳았던 2-dot을 그대로 유지한다.

## [0.122.0] - 2026-07-13

### Added

- **`gk find <query>` — 히스토리 검색을 한 번의 호출로.** 세션 감사가 남은 raw git 중 가장 큰 덩어리로 지목한 것이 히스토리 사냥이었다. 핵심은 "`gk log`에 `--grep`이 없다"가 아니다 — 그 플래그를 그냥 추가하는 건 1:1 스왑이라 턴을 하나도 줄이지 못한다. 진짜 비용은 **어떤 질의가 맞을지 모른다는 것**이고, 그래서 에이전트는 추측마다 한 턴씩 낸다: `git log --grep`(빈손) → `git log -S`(빈손) → `git log -- <경로>`(찾음). 실제 세션에 남아 있는 그대로다. 이제 `gk find`가 세 검색을 **동시에** 돌린다 — 커밋 **메시지**(`--grep`), 바뀐 **내용**(`-S` pickaxe), **경로** — 그것도 현재 브랜치가 아니라 **모든 ref**에 대해. 각 결과에는 **무엇이 매치됐는지**가 붙어서, "메시지엔 한마디도 없는데 코드가 여기서 바뀌었다"가 한눈에 보인다(두 번째 질의로 다시 캐낼 필요가 없다). 두 가지 이상으로 매치된 커밋이 최상위로 랭크된다 — 가장 강한 신호이기 때문이다. `--path`/`--since`/`--author`/`--ref`로 좁히고, 큰 저장소에서 가장 느린 pickaxe는 `--no-content`로 끌 수 있다. 실패한 모드는 `failed`에 실려 나머지 결과와 함께 반환된다 — 부분 답이 무답보다 낫지만, 완전한 답인 척해서는 안 된다("못 찾음"을 "히스토리에 없음"으로 읽게 만든다). 감사에 `find` collapse group을 배선해 효과를 실측한다: 로컬 코퍼스(세션 3307개)에서 **33턴 절감**으로 측정됐다. **답하지 않는 것도 명시한다** — `git log A..B`("A에 없고 B에 있는 것")는 검색이 아니라 범위 비교라서 `gk find`가 아니라 `gk log --ahead/--behind --base`의 영역이고, 감사에서도 별도 갭(`raw-range-compare`)으로 남긴다. ([docs/commands.md](docs/commands.md#gk-find-alias-search))

### Fixed

- **`gk session audit`가 `gk context`로 답할 수 없는 턴까지 "context가 절감해줄 턴"으로 계상하던 문제 — 히스토리 검색·브랜치 조사를 분리.** 감사는 `git log`·`git branch`의 **모든** 읽기 전용 형태를 `raw-context-probes`(= "gk context가 커버함")로 찍었다. 하지만 `gk context`는 **"지금 내가 어디 있나"**(현재 브랜치·upstream·ahead/behind·dirty·최근 커밋)에 답하는 명령이지, **"어느 커밋이 X를 넣었나"**(`git log --grep`, `-S` pickaxe, `--follow`, 경로 한정 log, ref 범위 비교)나 **"어떤 브랜치가 main에 합쳐졌나"**(`git branch -a --merged`)에는 답하지 못한다. 그 결과 두 가지가 동시에 망가져 있었다 — turn 지표가 gk가 절대 절감할 수 없는 턴을 절감분으로 계상했고(실측 코퍼스에서 context 그룹 **143턴 중 86턴이 허수**), 인라인 힌트·PreToolUse 훅이 에이전트를 **자기 질문에 답하지 못하는 명령으로** 밀어붙였다. 이제 셋으로 가른다: 진짜 상태 조회만 `raw-context-probes`(3481 → 1757), 브랜치 조사는 **`gk branch list`**가 커버(`--merged/--unmerged/--gone/--stale`, `--json`을 갖췄다 — 신규 `raw-branch-list` 490건), 히스토리 검색은 **`raw-history-search`(gap, 666건)** — gk에 대응 동사가 아예 없기 때문이다(`gk log`에는 `--grep`도 `-S`도 pathspec도 없다). 이건 채택률 문제가 아니라 **기능 공백**이고, 그렇게 읽혀야 한다. 아울러 **대체재가 없는 kind는 힌트가 침묵한다** — 종전엔 gap kind가 `use  instead of raw git`처럼 빈 추천을 뱉었다. 알려진 한계: `origin/main..HEAD` 범위는 사실 `gk log --ahead`로 답할 수 있지만, 그 범위가 마침 그 브랜치의 upstream인지는 저장소 상태 없이 구분할 수 없어(같은 이유로 `isRawUnstage`가 pathspec-only 형태를 세지 않는다) 범위는 전부 gap으로 센다. turn rate가 5.8% → 3.1%로 떨어지는데, 이는 후퇴가 아니라 허수가 걷힌 것이다 — `--record` 이력에서 이 시점의 계단식 하락은 채택률 하락으로 읽지 말 것.

- **`gk session audit`가 `git reset --hard <ref>`와 `git fsck` 복구 탐색을 "gk 동사 없음"으로 오분류하던 문제.** 분류기가 작성된 뒤에 `gk reset --to <ref>`와 `gk restore --lost`가 생겼는데 매핑이 따라가지 못해, 감사는 이미 커버되는 명령을 coverage gap으로 보고했다 — 로드맵이 "만들어야 할 것" 목록에 이미 있는 기능을 올리게 된다. 이제 **대상(target) 기준으로** 매핑한다: `git reset --hard <ref>` → `gk reset --to <ref>`(같은 목적지로 되돌리되, 먼저 target을 fetch하고 확인을 받는다 — `-y`로 건너뛴다. 백업 ref를 쓰지는 않으므로 되돌아갈 길은 reflog뿐이고, 그게 `gk undo`다), `git fsck --lost-found/--unreachable/--dangling` → `gk restore --lost`(그 fsck 탐색을 감싼 것이 이 명령이다). 실측 코퍼스(세션 3307개)에서 uncovered 90 → 73건. **의도적으로 매핑하지 않은 것**도 함께 고정했다 — 잘못된 추천은 작업을 날리기 때문이다: 인자 없는 `git reset --hard`는 HEAD에서 작업트리를 버리지만 인자 없는 `gk reset`은 **upstream 원격으로** 되돌리므로(철자만 같고 목적지가 다르다) 매핑하지 않는다. `--soft`도 마찬가지다 — gk의 유일한 "커밋만 취소하고 작업은 보존" 경로인 `gk undo`는 대화형 reflog 피커라 에이전트가 몰 수 없다. `git checkout -- <path>`/`git restore <path>`(경로 단위 폐기)는 `gk wipe`가 작업트리 전체를 대상으로 하고 추적 안 되는 파일까지 지우므로 **여전히 진짜 갭**이며, 그렇게 남겨 둔다. 분류기는 인라인 `gk hint`와 단일 소스라 감사·훅·turn 지표가 함께 정확해진다.

## [0.121.0] - 2026-07-13

### Added

- **`gk watch`가 "지금 얼마나 쓰이고 있나"를 숫자로 답한다 — 3계층 diffstat + 세션 Δ.** 대시보드는 어떤 파일이 바뀌는지는 보여줬지만 **얼마나** 바뀌는지는 안 보여줬다 — dirty 카운트(`U22 ?5`)는 파일을 상태별로 셀 뿐이고, 피드는 개별 이벤트라 총량이 안 잡힌다. 이제 세 계층에서 미커밋 diffstat을 읽는다: worktree 행(`+31 −3`), repo 그룹 행(`7 files  +31 −3` — 접힌 repo도 총량은 보고한다), 헤더 전체 합계. 추가 git 호출은 없다 — 폴 때마다 이미 돌던 스캔의 파일별 시그니처를 합산할 뿐이다. 헤더에는 **Δ**도 붙는다(`Δ +3,142 −210 over 41 files · 17m`): watch를 켠 뒤 실제로 발생한 변경의 누적으로, 에이전트가 커밋하면 0으로 리셋되는 절대량과 달리 사라지지 않는다 — "지금 미커밋이 얼마나 쌓였나"와 "켜둔 동안 얼마나 작업됐나"는 다른 질문이고 둘 다 볼 값이 있다. Δ는 폴 간 **양(+)의 증분**만 더한다: 시그니처의 `+/−`는 HEAD 대비 누적치라 피드 줄을 그냥 합산하면 재수정된 파일이 매 폴마다 중복 계상되고, 커밋으로 카운트가 줄어드는 건 "음수 작업"이 아니라 기준선 리셋이므로 0으로 친다. watch 시작 시점에 이미 dirty였던 것은 피드와 동일하게 조용한 baseline이다. `--feed-stats=false`면 파일 수만 남고 `+/−`는 빠지며(diff 호출을 안 하므로), 좁은 터미널에서는 Δ → 행 컬럼 순으로 접힌다. `--json` 엔트리에도 `files`/`added`/`removed`가 실린다. ([docs/commands.md](docs/commands.md#gk-watch))

### Fixed

- **`gk watch`의 화면이 watcher 재구성 때 멈추지 않는다 — 파일시스템 walk를 뮤텍스 밖으로.** worktree 하나가 깨어나 watcher를 새로 받을 때마다 대시보드가 잠깐씩 굳었다(worktree당 약 30ms, fleet 전체가 한꺼번에 재-grant되면 약 600ms). `fleetWatchSet.sync`가 `ws.mu`를 **본문 내내** 쥔 채로 `newFSWatcher`를 돌렸기 때문이다 — watcher 하나를 세우는 일은 `git rev-parse`/`ls-files` fork 2회에 작업트리 전체 재귀 walk(kqueue에서는 파일마다 디스크립터)라 결코 가볍지 않은데, `View()`는 매 프레임 `hasAny()`로 **같은 뮤텍스**를 잡으러 오고 `sync`는 `tea.Cmd` goroutine에서 돈다. 렌더가 walk 뒤에 줄을 선 것이다. 이제 sync는 락 안에서 **계획만** 세우고, walk와 teardown은 락을 풀고 수행한 뒤, 다시 락을 잡아 **설치**한다. 락을 푼 사이 set이 움직일 수 있으므로 설치 단계에서 이를 처리한다: 대시보드가 종료됐거나 동시 sync가 같은 경로를 먼저 가져갔다면 방금 만든 watcher를 **닫는다** — 디스크립터를 쥔 채 버리는 누수만은 예산이 흡수하지 못한다. (실측: walk 39ms 동안 렌더 읽기의 최악 지연이 39ms → 0.08ms.)

- **`gk watch`가 CPU를 태우지 않는다 — fs 이벤트 poll에 rate limit, 그리고 매 폴 반복되던 git 호출 제거 (17-repo 기준 122% → 7% CPU).** 에이전트가 붙어 일하는 fleet을 켜 두면 `gk watch`가 코어 하나를 통째로 물고 늘어졌다(실측: 21개 worktree에서 116% CPU가 14분간 지속, 스레드 52개, fd 1487개). 원인은 백프레셔가 **동시 폴 2개만** 막고 **폴 빈도는 전혀** 막지 않았다는 것 — 폴이 도는 0.35초 사이에 어느 worktree든 파일이 하나 바뀌면 `fsPending`이 서고, 그 폴이 끝나는 즉시 **쿨다운 없이** 다음 폴이 시작됐다. 한 worktree가 계속 저장되기만 하면 전체 fleet 스캔이 무한히 연달아 도는 구조였고, 폴 한 번이 git 프로세스 251개에 CPU 1.8초였다. 이제 폴 **시작 간격**이 설정된 `--interval`(단일 2s / 멀티 5s) 이상으로 강제된다 — 이벤트는 버려지지 않고 쿨다운 뒤로 미뤄질 뿐이며(`deferred`), 이벤트가 사 주는 것은 "폴을 더 자주"가 아니라 "타이머를 기다리지 않는 즉시성"이다. 수동 `r`은 rate limit을 무시한다(키 입력은 이 제한이 막으려는 폭주가 아니다). 폴 자체의 원가도 함께 깎았다: worktree마다 gitdir를 다시 묻던 `rev-parse` 2회를 memoize하고(79 → 6), repo마다 default branch를 **두 번** 묻던 중복을 제거하고(`symbolic-ref` 34 → 17), fork point의 `merge-base`를 **두 커밋 tip을 키로** 캐시했다(33 → 13 — 내용 기반이라 tip이 움직이면 다른 키가 되므로 stale이 원리적으로 불가능하다). 폴당 git 호출 251 → 137, idle CPU도 47% → 5%.

- **`gk watch`가 터미널을 다 쓴다 — 80칼럼 섬 + 8줄 피드 상한 제거.** 넓은 터미널에서 대시보드가 좌상단 80×15에만 그려지고 나머지는 빈 화면이었다. 원인은 렌더러 네 곳(`renderFleet`/`renderFleetGrouped`/`renderFleetFeed`/zoom breadcrumb)에 복붙된 `if width <= 0 || width > 120 { width = 80 }` — 폭이 120을 넘으면 **클램프가 아니라 80으로 폴백**해, 터미널이 넓을수록 오히려 더 좁게 그려졌다. 이제 `fleetWidth`가 실제 폭을 그대로 쓰고(하한만 유지), 남는 가로 공간은 `fleetColumns`가 정보가 실린 두 컬럼 — 브랜치, 마지막 변경 파일 — 에 배분한다: `ContentView.s…`로 잘리던 경로가 `app/Sources/SpaceMeshApp/ContentView.swift`로 온전히 보이고(좁아지면 basename이 아니라 식별에 필요한 꼬리부터 남긴다), 디테일 패널은 실측 폭(`lipgloss.Width`)만큼만 테이블에서 가져간다. 세로도 같은 문제였다 — 피드 페인이 8줄로 고정돼 48줄 터미널에서 30줄이 놀았다. 이제 대시보드가 실제로 그린 높이(디테일 패널이 테이블보다 길 수 있으므로 행 수가 아니라 렌더 결과 기준)를 뺀 나머지를 피드가 채우고, 키바는 화면 맨 아래에 고정된다.

- **`gk sync`가 브랜치의 fork 부모(gk-parent)를 base로 인정한다.** develop에서 만든 worktree에서 `gk sync`를 돌려도 base가 항상 main으로 잡히던 문제 — sync의 base 해석이 `DefaultBranch`(= origin/HEAD = main)만 보고 브랜치별 `gk-parent` 메타데이터를 무시했기 때문이다. branchparent가 부모를 기록해 두는데도(`gk wt add`가 자동 기록) status는 그 부모 기준으로 비교하는 반면 sync만 안 읽어, "develop에서 판 wt인데 왜 main?"이 정확히 발생했다. 이제 sync의 base 우선순위를 **명시적 `--base` > 기록된 `gk-parent` > config base > origin/HEAD**로 맞춰, develop에서 컷한 브랜치는 develop 위로 rebase한다(status의 base 해석과 동형). 부모 조회를 `DefaultBranch`보다 먼저 하므로 remote가 없는 저장소에서도 부모가 있으면 sync가 동작한다. sync는 히스토리를 재작성하는 경로라 `land`의 머지 대상 결정과 같은 이유로 `Resolver.ExplicitOnly()`를 써 reflog 추론은 base로 채택하지 않는다 — 명시적 `gk-parent`가 없으면 기존대로 origin/HEAD로 폴백한다.

## [0.120.0] - 2026-07-13

### Fixed

- **`commit.types`를 좁힌 repo에서 `gk commit`이 자기 라벨에 걸려 100% 실패하던 문제.** 경로 휴리스틱이 `go.sum`·`Makefile`·lockfile을 무조건 `build`로, CI 파일을 `ci`로 찍는데(LLM 결과 위에도 덮어씀), repo가 `commit.types: [fix, docs, feat, chore]`처럼 목록을 좁혀놓으면 gk가 LLM에게는 "이 타입만 써라"라고 말해놓고 자기 오버라이드는 그걸 무시해 — compose가 반드시 거절할 타입을 gk 스스로 만들어냈다. 이제 분류 결과에서 허용 목록 밖 타입은 **chore로 접는다**(Conventional Commits의 유지보수 catch-all; rationale에 `folded from "build"` 명시, 같은 타입·스코프 그룹은 병합). chore마저 허용 안 된 설정이면 접지 않고 종전 fail-fast가 설정 수정을 안내한다. 기본 `commit.types`(전체 세트)에서는 동작 변화 없음.

- **Easy Mode가 영어 에러 문장에 한국어를 접붙여 문장을 망가뜨리던 문제.** 용어 번역기가 에러 본문의 영어 산문 속 "commit" 같은 단어를 치환해 "not an allowed 변경사항 저장 (commit) type" 같은 워드샐러드를 만들었다. 이제 에러 본문의 각 줄은 **이미 한글이 있을 때만** 용어 번역을 받는다 — 한국어 문장 속 영어 용어는 병기 주석이 자연스럽지만, 순수 영어 문장은 원문이 항상 더 읽기 쉽다. 따옴표로 인용된 자식 프로세스 출력 보호는 종전대로 유지.

- **`gk commit`의 "commitlint failed" 에러가 어느 규칙에 걸렸는지 말한다.** 종전엔 3회 재시도 실패 시 마지막 subject만 보여줘서, 겉보기에 멀쩡한 문장이 왜 반려됐는지(repo가 좁힌 `commit.types`? `subject-max`?) 추리해야 했다 — 이제 마지막 시도의 위반 목록(`violations: type-enum: ...`)이 에러에 실린다. 또 **그룹 타입이 허용 목록 밖이면 compose 전에 즉시 실패**한다: 타입은 그룹에 고정돼 있어 모델이 재작성으로 못 고치는 위반인데도 LLM 호출 3회를 태우던 것을, 분류 직후 검증으로 바꾸고 수정 방법(`commit.types`에 추가 또는 `--plan`)을 에러에 안내한다.

### Added

- **`gk watch` 멀티-repo 뷰가 기본으로 "지금 작업 중인 것만" 보여준다.** 넓은 스캔은 대부분 몇 주째 안 만진 프로젝트를 찾아내는데, 대시보드는 작업 중인 것을 보라고 있는 물건이다 — 새 **`active` 필터**(내가 서 있는 워크트리 · paused op · 1시간 내 활동; 2개월 방치된 dirty는 활성이 아니다 — lastActive가 dirty 파일 mtime을 이미 반영하므로 "dirty이면서 최근"만 통과. `current`의 의미도 바로잡았다: 종전 멀티-repo gather는 repo마다 체크아웃된 루트 워크트리를 current로 표시해 스캔된 모든 repo가 "활성"이 되는 구멍이 있었다 — 이제 current는 프로세스가 실제로 서 있는 워크트리 하나만 가리키며, 부모 디렉토리 스캔에서는 보통 아무 것도 아니다)가 멀티-repo의 시작 필터가 된다. 숨김은 절대 조용하지 않다: 헤더가 `5/21 repos`로 읽히고, 전부 숨으면 "press f to widen" 안내가 뜬다. `f` 순환에 active가 편입(all→active→busy→stuck)됐고 `--filter <mode>`/`fleet.filter`로 시작값을 고정할 수 있다(오타는 모든 경로에서 즉시 에러). 단일 repo는 종전대로 all 시작. **활동 시각화**도 분리했다: 상태 dot의 초록은 "ahead"라는 뜻이지 활동이 아니었어서, 활동은 age 열이 활성 시간창 안에 있을 때 초록으로 표시한다 — "지금 움직이는 워크트리"가 색으로 보인다. 같은 판정을 쓰는 워처 예산도 방치-dirty를 활성으로 치던 것을 바로잡았다.

### Added

- **`gk watch`가 프로젝트 부모 디렉토리에서 zero-flag로 동작한다.** git repo가 아닌 디렉토리(예: 모든 프로젝트를 담은 `~/work`)에서 맨 `gk watch`를 치면 한 단계 아래를 자동 스캔해 발견한 모든 repo의 대시보드를 연다 — `--scan . --depth 1`과 동일하되 타이핑이 없다(플래그·config는 종전대로 우선). 실측: 21 repo·32 워크트리 gather 0.56초. 넓은 스캔의 화면 밀도를 위해 **clean repo는 시작 시 접힌 상태**(`space`로 펼침 — 시작 시에만 적용, 세션 중 재접힘 없음)이고, 멀티 모드 폴링 폴백 기본이 5초로 완화됐다(fsnotify 활성 시엔 종전처럼 12s heartbeat라 무관). 멀티 모드에도 **detail/피드 패널**이 생겼다: `enter`가 단일 모드와 동일하게 커서 패널을 순환하고(fold는 `space` 전담), 워크트리 행에서 그 워크트리의 필드/라이브 피드를 옆에 띄운다.

### Fixed

- **넓은 멀티-repo watch가 fd 고갈로 전 repo를 "unreachable"로 만들던 문제.** macOS의 fsnotify(kqueue)는 감시 대상 **파일마다** 디스크립터를 하나씩 열기 때문에, 활동 기반 배분으로 dirty repo들이 커진 감시 예산을 실제로 받자 워처가 프로세스 fd 한도를 소진했고 — 이후의 모든 git 서브프로세스가 `open /dev/null: too many open files`로 죽어 대시보드 전체가 error로 보였다. 네 겹으로 수정: ① watch 시작 시 `RLIMIT_NOFILE` soft 한도를 하강 사다리(1M→256K→184K→64K→10K)로 커널이 받는 최대치까지 상향(macOS는 상한 초과 요청이 EINVAL이라 단발 상향은 조용히 실패할 수 있음), ② kqueue 플랫폼의 감시 예산을 디렉토리 수가 아니라 **파일 수 비용**으로 계산하고 상향된 soft 한도의 1/3에서 도출(서브프로세스 몫 보존), ③ walk 도중 EMFILE/ENFILE을 만나면 반쯤 세운 워처를 유지하던 것을 **즉시 철거**(쥔 fd가 바로 다른 모든 것을 굶기는 원인이므로), ④ 워처 획득에 실패한 워크트리는 2분 쿨다운 후 재시도(매 폴 같은 트리 재탐색 방지). 검증: soft 512로 캡한 셸에서 21-repo watch가 EMFILE 0건으로 동작.

### Changed

- **`gk watch`의 fsnotify 예산이 머릿수가 아니라 "활동"으로 배분된다.** 종전엔 감시 디렉토리 예산(2048)을 워크트리 수로 균등 분할해서, 20개 repo를 스캔하면 워크트리당 64 dir — 정작 작업 중인 큰 repo가 워처를 못 받아 heartbeat(12s)로 강등되고, 유휴 repo들이 안 쓰는 몫을 쥐고 있었다. 이제 활성 워크트리(현재 체크아웃·dirty·paused op·1시간 내 활동·줌 대상)만 전체 예산을 나눠 갖고, 유휴 워크트리는 heartbeat를 탄다 — heartbeat가 첫 변화를 감지하면 활성으로 승격돼 다음 폴에 워처를 받는다(첫 깨어남에 한해 ≤12s 지연). 압박 상황(활성인데 워처 없음)에서만 유휴 보유분을 회수하고, 매 폴 재계획되므로 배분이 작업을 따라다닌다. 줌 헤더의 live/poll 표시도 매 폴 실제 워처 보유 여부를 반영한다.

- **`gk fleet`이 `gk watch`로 통합됐다 — 같은 대시보드, 더 명확한 이름.** `gk watch`(별칭 `gk w`)가 정식 명령이 되고 문서도 전부 이관됐다: 워크트리 여러 개면 대시보드, 하나면 `gk status --watch` 피드로 직행. TUI 헤더·줌 breadcrumb도 `gk watch`로 바뀐다. `gk fleet`은 **한 릴리스 동안 hidden deprecated 별칭**으로 남는다(`land --promote` 전례) — 실행하면 stderr로 안내가 나오고, `--events`/`--json`을 물고 있는 오케스트레이터 스크립트는 그대로 동작하며, fleet은 예전처럼 워크트리 1개여도 대시보드를 강제한다(자동 라우팅 없음). 기계 계약은 불변: `--events`의 `mode:"fleet-events"` 헤더 프레임, 이벤트 스키마, config `fleet.*` 키(`fleet.notify` 포함) 전부 그대로다.

- **fleet(·watch)의 병합 피드가 기본으로 `gk status --watch`처럼 읽힌다.** 종전에는 `--feed-stats`를 켜야 함수명·±가 붙고 기본은 파일명뿐이었다 — 이제 기본 on: `21:33:49.12 ~ [develop] auth.go · validateToken +12 −3 re-touched`. 비용(dirty 워크트리당 폴마다 `diff -U0` 2회)은 실제 작업이 일어나는 곳에서만 발생하므로 기본값으로 정당하다. `--feed-stats=false` 또는 `fleet.feed_stats: false`로 종전 동작(파일명만) 복귀. 이벤트 라인 포맷도 watch와 통일(1/100초 타임스탬프, 초록/빨강 ± 표기).

### Added

- **`gk precheck`가 "어느 파일"이 아니라 "어느 함수"가 충돌할지 예보한다.** `merge-tree --write-tree`의 결과 트리에는 충돌 blob에 마커가 이미 박혀 있어서, precheck이 object db에서 그 내용을 직접 읽어(`git show <tree>:<path>`, 파일 20개·blob 256KB 캡) 각 마커의 감싸는 정의를 이름 붙인다 — `✗ app.py · in process`. 병합 합성도 외부 도구도 없다. JSON은 기존 `conflicts[]` 불변에 `details: [{path, symbols[]}]` append-only 추가, `gk context --include=precheck`에도 동일하게 실린다. git 2.38/39 폴백(경로 열거 불가)에선 조용히 생략. 라이브 피드·충돌 심볼과 같은 정의 스캐너를 공유하므로 `gk drivers install`로 diff driver를 지정하면 이 예보의 정확도도 같이 올라간다.
- **`gk bench apply-sanity`(hidden) — apply 사다리의 zero-regression을 데이터로.** 히스토리의 비머지 커밋 각각을 제 부모에 재적용하는 체크아웃 없는 리플레이(temp `GIT_INDEX_FILE`만 사용, 워킹트리·인덱스·HEAD 무접촉): 사다리가 성공 보고한 결과 트리를 사람이 만든 원 커밋 트리와 OID 비교해, 불일치(=regression)를 잡아낸다. 케이스는 `~/.gk/bench/*.jsonl`, 요약은 표준 envelope. git-kit 자체 200커밋 실측: **200/200 pass, regressions 0**, 전부 plain rung, 9.9초. 도그푸딩 계측기라 사용자 문서는 없다.

- **`gk drivers` — git 내장 언어 diff driver를 repo-local로 배선.** `install`이 `.git/info/attributes`(버전관리 밖, 워킹트리 무오염, 링크된 worktree 전체 공유)에 확장자→내장 driver 매핑 블록을 쓴다 — weave의 `setup --local` 패턴 차용. git hunk header의 함수 컨텍스트를 읽는 모든 곳(라이브 피드 심볼, `diff --digest`, 충돌 심볼)이 즉시 정확해진다: CSS hunk가 셀렉터를(`~ cost.css · .credit-expiry`), 들여쓰인 Python 메서드가 제 이름을 낸다. 내장 driver만 참조(config 무기록), 마커 펜스 멱등, `uninstall`은 블록만 제거(gk 블록만 있던 파일은 삭제해 원상복구).
- **충돌에 entity 컨텍스트 — 어느 함수가 싸우는지.** `gk context --include=conflict`의 파일별 결과에 `symbols`가 붙는다: 각 충돌 마커 위쪽의 가장 가까운 정의를 확장자별 패턴으로 찾아 이름을 단다(weave의 충돌 마커 컨텍스트에서 착안, 외부 도구 없음). 텍스트 렌더도 `app.py both modified, 1 hunk(s) · in process`로 표시 — 에이전트가 "어느 파일"이 아니라 "어느 함수" 단위로 충돌에 접근한다.

- **라이브 피드가 파일만이 아니라 "어느 함수"가 바뀌었는지 보여준다.** `gk status --watch`의 이벤트 라인과 fleet의 병합 피드·detail 패널(feed-stats 모드)이 변경된 함수 이름을 표시한다 — `~ auth.go · validateToken +12 −3`. 이름은 git이 hunk header에 붙이는 함수 컨텍스트에서 추출하므로(sem 같은 외부 도구·tree-sitter·`.gitattributes` 설정 불필요) 추가 의존성이 없고, 기존 `--numstat` 2회를 `diff -U0` 파싱 2회로 바꿔 ±라인 수와 함수명을 같은 서브프로세스 예산으로 얻는다. git의 funcname이 비는 곳 — 새 파일, 파일 최상단 변경, 기본 휴리스틱이 못 읽는 언어(CSS 셀렉터 등) — 은 hunk의 변경 라인에서 확장자별 정의 패턴(`def`/`class`/`func`/`fn`/`function`/arrow/셀렉터)을 직접 스캔해 메우고, **untracked 신규 파일**은 `git diff`에 아예 안 나타나므로 내용을 직접 읽어(256KB 캡, 바이너리 제외) +행수와 정의를 채운다 — 에이전트가 새 파일을 쓰는 순간이 가장 궁금한 순간이라서. 경로당 3개 상한, Go 리시버·`def`·시그니처 괄호·Python `class Foo:`의 후행 콜론을 처리하는 이름 추출기 포함. `gk fleet --events`의 `file-changed` 이벤트에도 `symbols` 배열이 실린다(feed-stats 모드, append-only) — 오케스트레이터가 "어느 파일"이 아니라 "어느 함수"에 반응할 수 있다.

## [0.119.0] - 2026-07-12

### Added

- **에이전트 프롬프트 프리페치 훅 — 첫 오리엔테이션 턴을 없앤다.** `gk agents hook install`이 이제 PreToolUse 훅과 함께 Claude Code **UserPromptSubmit** 훅(`gk agents hook run --prompt`)을 배선한다(`--no-prompt`로 옵트아웃). 프롬프트가 명확한 git 작업 요청으로 읽히면 — 보수적 자연어 게이트: "커밋해줘"·"rebase develop"은 발동, "commit to this plan"·"커밋 메시지 스타일 어때?"는 무동작 — 에이전트가 첫 도구 호출로 다시 파낼 오리엔테이션(브랜치, upstream ↑↓, dirty 카운트, 진행 중 operation + resume 힌트)을 모델이 생각을 시작하기 전에 컨텍스트로 선주입한다. 페이로드는 800자 상한의 경량 프로브만 쓰고(실측 발동 warm p95 29ms, 미발동 18ms — `gk context`는 이 예산을 넘어 사용하지 않음), 같은 세션에 이미 주입돼 있으면 트랜스크립트 tail의 `[gk prefetch]` 마커로 감지해 건너뛴다. 전 실패 경로가 무출력 exit 0(fail-open) — 훅이 프롬프트 제출을 막는 일은 없다. settings.json 편집은 기존 훅 배선과 같은 외과적 방식(gk 엔트리만, `.bak` 백업, 타 도구 훅 바이트 보존).
- **`gk context --delta` — 반복 오리엔테이션이 "변한 것만" 받는다.** worktree별 원장(`~/.gk/context-ledger/`, 키=정규화 worktree 경로)에 마지막 스냅샷을 남기고, 재호출 시 core 필드를 비교해 변경분만 응답한다: 첫 호출은 `delta:"baseline"`이 붙은 full 문서, 무변경 재호출은 `{delta,unchanged,delta_base}` 세 필드(실측 79바이트), 변경 재호출은 움직인 필드만 — omitempty로 사라진 필드는 `null`로 표면화해 전이를 놓치지 않는다. `--include` 섹션은 델타 대상이 아니라 항상 fresh로 실린다(라이브 diff/log를 요청한 에이전트는 현재 값을 원하므로). 원장 손상·부재·홈 없음은 전부 무음으로 full 응답에 폴백하고, `--delta` 없는 기존 경로는 바이트 하나 안 바뀐다. 원장은 저장 시마다 7일 TTL lazy GC로 청소된다 — `~/.gk`가 GC 없이 누적된 선례의 재발 방지.

## [0.118.0] - 2026-07-12

### Added

- **`gk watch` — 감시 진입점 하나로 줌 레벨 자동 선택.** 워크트리가 여러 개(또는 멀티-repo 플래그)면 `gk fleet` 대시보드를, 정확히 하나면 `gk status --watch` 체인지 피드를 바로 연다. 플래그는 `gk fleet`을 그대로 미러하고, `--json`/`GK_AGENT`/`--events`는 워크트리 수와 무관하게 항상 fleet의 기계 계약으로 동작한다 — 오케스트레이터 입장에서 계약이 갈라지지 않는다. `gk fleet`과 `gk status --watch`는 명시적 진입점으로 그대로 남는다. 별칭 `gk w`.
- **`gk fleet` 상세 패널에 라이브 피드 모드.** `enter`가 이제 커서 패널을 3단계로 순환한다: 상태 필드 → 그 워크트리만의 라이브 체인지 피드(미니 `gk status --watch`) → 끔. 피드 이벤트는 이미 fleet 전체 피드에 수집돼 있던 것을 워크트리로 필터링만 하므로 추가 git 호출이 없다 — j/k로 커서만 옮기면 패널이 그 워크트리의 실시간 피드로 바뀌는 가벼운 master-detail.

### Changed

- **`gk fleet`의 `w` 드릴다운이 자식 프로세스 대신 in-process 줌이 됐다.** 종전에는 TUI를 통째로 멈추고 `gk status --watch --repo <path>`를 자식 프로세스로 실행했다 — 전환마다 fs 워처를 처음부터 다시 세우고, 돌아올 때까지 대시보드가 얼어 있었다. 이제 같은 watch 모델을 fleet 프로그램 안에 임베드한다: 전환이 즉각이고, fleet이 뒤에서 계속 수집하며(fleet 폴이 줌의 heartbeat를 겸하고 fs 이벤트가 줌 뷰를 즉시 갱신), `[`/`]`로 나갔다-이동-재진입 없이 워크트리를 순회한다. `esc`(또는 `w`)는 테이블로 복귀, `q`는 종료, breadcrumb이 현재 대상과 위치(n/N)를 표시하고, 감시 중인 워크트리가 사라지면(reap 등) 죽은 경로를 계속 보는 대신 줌이 자동으로 닫힌다.

## [0.117.0] - 2026-07-11

### Fixed

- **`gk commit --abort`가 성공적으로 만든 커밋까지 조용히 지우던 문제.** `--abort`는 실행 시작 시점 백업 ref로 `git reset --hard`만 돌렸다 — partial failure 정리 용도로는 맞는 동작이지만, 커밋이 이미 깨끗하게 성공한 뒤(예: 메시지를 다시 쓰려고) abort해도 똑같이 하드 리셋이 돌아서 방금 만든 커밋의 내용이 워킹트리 어디에도 남지 않고 사라졌다 — GC 전 dangling object로만 운 좋게 복구 가능한 상태였다. 이제 `--abort`는 하드 리셋 직전에 현재 HEAD를 가리키는 안전망 ref(`refs/gk/ai-commit-abort-backup/<branch>/<unix>`, 기존 백업과 같은 방식으로 정리됨)를 하나 더 남기고, 그 경로와 복구 명령을 결과에 안내한다. 리셋 자체의 동작(결정적인 하드 리셋)은 그대로다 — 조용한 데이터 손실 가능성만 없앴다.
- **PreToolUse collapse 훅이 트랜스크립트 flush 경쟁 때문에 재프로브를 놓치던 문제.** 같은 그룹의 raw git 명령이 밀착해서 연달아 발화하면, 훅이 직전 턴을 읽으려 할 때 하네스가 아직 그 턴을 트랜스크립트 JSONL에 다 쓰지 못한 상태일 수 있었다 — 훅의 단일 읽기가 "직전 턴 없음"으로 잘못 판단해 진짜 재프로브를 그냥 통과시켰다. 이제 커버되는 명령이 첫 읽기에서 넛지를 못 찾았고 트랜스크립트가 200ms 이내에 막 수정됐을 때만(레이스가 진행 중일 신호) 최대 3번, 8ms 간격으로 재시도한다. 오래된 트랜스크립트나 커버 안 되는 명령은 예전처럼 한 번만 읽어 지연이 전혀 없다.

### Added

- **`gk apply` 실패가 `error.code`에서 더는 뭉뚱그려 "unknown"으로 잡히지 않는다.** 사다리가 전부 실패(`patch-does-not-apply`), reverse-check로 이미 적용됨이 확인(`patch-already-applied`), `--reverse`가 되돌릴 게 없음(`patch-not-applied`), 롤백 자체도 실패해 실제로 부분 적용 상태가 남음(`apply-rollback-failed`) — 네 가지를 구분해 에이전트가 재시도할지 no-op으로 넘길지 에스컬레이션할지 분기할 수 있게 했다.

## [0.116.0] - 2026-07-11

### Added

- **`gk apply` — 실패하면 스스로 전략을 바꿔 재시도하는 패치 적용.** 에이전트가 raw `git apply` 주위에서 가장 많이 낭비하는 건 재시도 churn이다: `--check`로 찔러보고, 실패하면 `--recount`·`--unidiff-zero`·`--3way`를 손으로 순열 조합해 하나가 붙을 때까지 돌린다. `gk apply <patch-file>...`는 그 루프를 한 번의 호출로 접는다 — 각 패치가 `plain → --recount(헤더 줄 수 어긋남) → --recount --unidiff-zero(컨텍스트 0줄 패치) → --3way(컨텍스트 어긋난 패치의 3-way 병합)` 고정 사다리를 걷고, 어느 rung으로 적용됐는지 결과에 패치별로 기록한다. 패치를 여러 개 주면 전부-또는-전무다 — 하나라도 모든 전략이 실패하면 이미 적용된 패치까지 되돌린 뒤 실패를 보고한다. `--staged`/`--cached`는 워킹트리를 두고 인덱스에만 적용하고(`git apply --cached`), `--check`(및 전역 `--dry-run`)는 아무것도 바꾸지 않고 성공할 전략만 검사하되 3-way가 남길 충돌까지 예측하며 JSON 결과의 `result` 필드로 `applied`/`check`/`dry-run`을 구분한다. `--reverse`로 패치를 되돌리고, 정방향 적용이 실패했지만 역방향이 깨끗이 붙으면 "이미 적용됨"으로 판정해 `--reverse` remedy를 안내한다. git 2.35 미만은 `--cached`+`--3way` 조합을 모르므로 `--staged` 모드에선 3-way rung을 플래그 에러 대신 조용히 건너뛴다.
- **`gk undo --soft` — HEAD만 옮기는 uncommit.** 종전 `gk undo`는 `--mixed`(기본, 워킹트리 보존)와 `--hard`(워킹트리까지 되돌림) 둘뿐이었다. `--soft`는 HEAD만 옮기고 인덱스와 워킹트리를 그대로 둔다 — 되돌린 커밋의 변경분이 staged 상태로 남으므로 squash 직전이나 커밋 메시지 재작성에 쓴다. `--mixed`/`--hard`와 똑같이 자동 백업 ref를 남기고, 비대화형 실행(`--json`/`GK_AGENT`/no-TTY)에서 `--to` 없는 맨 `gk undo --soft`는 "마지막 커밋 uncommit"인 `HEAD~1`을 기본 타깃으로 쓴다(대화형은 여전히 picker를 띄운다). `--soft`와 `--hard`는 상호배타다.
- **`gk undo`가 모든 reset 모드에서 기계 판독용 결과를 낸다.** `--json`/`GK_AGENT`에서 `gk undo`는 이제 `{schema, result, from, to, backup_ref, mode}` 봉투를 반환한다 — `--list`와 빈 reflog 경로까지 포함해 성공 exit에 맨 산문을 흘리지 않으며, `mode`로 soft/mixed/hard를 구분한다.
- **`gk session digest` — 한 세션의 git 활동을 이어받기용 ~1 KB 블록으로 압축.** 재개하거나 인계받은 에이전트가 status/log/diff 오리엔테이션 프로브를 다시 돌리는 대신 읽도록, 한 개의 Claude/Codex 세션 트랜스크립트에서 만진 repo·생성/전환한 브랜치·커밋 제목·통합 시도(및 에러 여부)·미완료 작업 신호·한 번의 gk 호출로 접힐 재프로브 그룹을 뽑아 짧은 블록으로 압축한다. `--last[=N]`은 기본 세션 루트(감사와 같은 루트)에서 N번째 최신 세션 파일을 고른다 — 맨 `--last`는 최신, `--last=2`는 직전 세션(살아 있는 에이전트 세션 안에서 부르면 최신 파일이 그 세션 자신의 트랜스크립트라 직전 인계는 `--last=2`). 로컬·읽기 전용이고 `--json`/`GK_AGENT`에서 표준 봉투를 낸다.
- **`gk session audit`의 JSON/agent 출력이 기본적으로 토큰 절약형이다.** 전체 코퍼스 페이로드는 에이전트가 결정 시점에 쓰지 않는 필드가 지배한다(`files[]`가 바이트의 대부분, `runs[].commands`·`findings[].evidence`는 거의 같은 셸 줄의 반복). 이제 기본 JSON은 `files[]`를 생략하고(`--files`로 복원), `runs[].commands`를 3개×120자로 캡한 뒤 나머지를 `(+N more)` 마커로 접고, `findings[].evidence`는 2개로 캡한다. `--full`은 종전의 정확한 페이로드(files + 무캡 run 커맨드·evidence)를 복원하고, `--summary`는 결정에 필요한 부분집합만 낸다(`--full`과 상호배타). 16 KiB를 넘는 session-audit JSON은 들여쓰기 없이 compact로 내보낸다.
- **`gk session audit`가 `git restore --staged`와 `git apply`를 매핑한다.** `git restore --staged`는 covered raw-unstage 소견(git-kit unstage)으로 잡히고, `git apply`는 새 raw-apply 소견(git-kit apply가 커버)으로 분류된다 — raw-apply는 자체 `apply` collapse 그룹과 훅 힌트를 갖는다.
- **`gk agents install --tuned` / `print --tuned` — compact 계약 블록 + 데이터 기반 한 줄.** compact 블록 아래에 `~/.gk/audit-history.jsonl`에서 뽑은, 이 환경에서 가장 큰 raw-git turn leak를 지목하는 한 줄을 붙인다. fence 마커는 `v22+tuned` 접미사를 얻고 `gk agents check`는 이를 (정확한 본문 비교가 아니라) 마커 버전만으로 수용한다. 기록된 history가 없으면 경고 후 맨 compact 블록으로 폴백한다. compact 블록 위에 얹는 것이라 `--full`과는 조합할 수 없다.

### Fixed

- **PreToolUse 훅 조언이 세션·소견 종류당 한 번만 주입된다.** 훅이 같은 조언을 매 턴 되풀이해 노이즈가 됐다 — 이제 트랜스크립트 꼬리 기반의 무상태 dedupe로 소견 종류당 세션당 한 번만 조언을 낸다(collapse 넛지는 절대 dedupe하지 않고, 트랜스크립트를 못 읽으면 옛 동작을 유지한다). collapse/block deny 사유도 대체 명령을 지목하는 한 줄로 짧아졌다.
- **turn 추정기의 과다 귀속을 바로잡았다.** 각 턴은 정확히 하나의 collapse 그룹에만 귀속되고(write가 read를 이김), 변경형 턴은 그 앞의 context/diff 프로브 run을 끊으며, sha-archaeology 프로브는 제외되고, git 페이로드가 아닌 턴은 세지 않는다 — `estimated_turns_saved`/`by_group`이 더는 이중 계산되지 않는다. PreToolUse collapse 넛지도 commit-flow 중간에 `gk context`를 제안하지 않고 실제 turn 거리를 측정한다.
- **`git diff --name-only --diff-filter=U`가 conflict 프로브로 분류된다.** 종전에는 context로 잡혔다 — 소견·힌트·batch 계획 전반에서 conflict 프로브로 바로잡았다.
- **heredoc 본문을 셸 명령으로 파싱하지 않는다.** CRLF 종결자와 `<<-` 탭 스트리핑을 포함해 heredoc 본문은 더는 명령으로 오인되지 않으며(셸 산술 `<<`는 heredoc이 아니다), git 서브커맨드 토큰은 ASCII kebab-case로 검증한다.

### Changed

- **`git init`/`help`/`gc`/`archive`/`commit-tree`가 uncovered-raw-git gap에서 빠졌다.** gk verb로 바꿔도 turn 절감이 없거나 gap 신호로 부적절한 형태라 더는 표면화하지 않는다.

## [0.115.1] - 2026-07-10

### Fixed

- **`gk init`이 안내하는 `gh repo create` 힌트가 자기가 등록한 origin과 충돌하지 않는다.** `gk init`은 origin 리모트를 등록한 뒤 "저장소가 아직 없으면 `gh repo create <owner>/<repo> --private --source . --push`"를 안내했는데, `--source .`는 gh가 **자기 origin을 새로 추가**하게 만들어 이미 origin이 있으면 `Unable to add remote origin`으로 실패하고 그 뒤 `--push`까지 중단됐다(repo는 만들어졌지만 push가 안 됨). 정작 `gk push`의 자동 생성 경로(`ghRepoCreate`)는 이미 `--private`만 쓰며 origin을 건드리지 않는데, 사용자에게 주는 힌트만 실제 동작과 어긋나 있었다. 이제 `gk init`과 `gk push`의 세 힌트 모두 저장소만 만들고(`gh repo create <slug> --private`) 이미 등록된 origin으로 밀도록(`git push -u origin HEAD`) 안내한다.

### Added

- **`gk chat`가 여러 세션을 목록으로 관리한다 — `sessions`/`sessions prune`/`--session`/`/rename`.** 기존에는 `--continue` 하나뿐이라 세션이 여러 개 쌓이면 어떤 대화가 어디 있는지 알 방법이 없었고, 오래된 세션 JSONL이 무한히 늘어났다. `gk chat sessions`는 `.git/gk-chat/sessions/*.jsonl`을 스캔해 id·시작 시각·제목·턴 수를 나열하고(`*`가 `--continue` 대상을 표시, `--json`은 `{id, started_at, title, turns, current}[]`) — 별도 인덱스 파일 없이 디렉터리 스캔 + 경량 per-file pass다. REPL `/rename <제목>`으로 표시 제목을 지정할 수 있고(미지정 시 첫 사용자 메시지를 60자로 잘라 대체), `gk chat --session <id>`는 특정 세션을 재개한다(`--continue`와 상호배타, 재개한 세션이 그다음 `--continue`의 타깃이 된다). `gk chat sessions prune [--keep-days N]`은 마지막 활동(mtime) 기준으로 오래된 세션을 지우는데 — `gk snapshot prune`과 달리 아무것도 설정하지 않으면 진짜 no-op이다(대화 기록은 `refs/wip` 스냅샷 같은 안전망 자산이 아니라서 기본 삭제가 맞는 트레이드오프가 아니다) — `--keep-days`나 `ai.chat.session_retention_days`(기본 0) config로 옵트인하며, `--continue`가 재개할 세션은 보존 기간 밖이어도 절대 지워지지 않는다.
- **`gk chat`에 도구 4종이 늘고 시스템 컨텍스트가 깊어졌다 — `git_status`/`git_snapshot_list`/`git_snapshot_diff`/`git_context`, `REPO_MAP`.** 기존 7종(log/show/diff/blame/grep/file_read/file_list)만으로는 "지금 dirty한가", "스냅샷 있나", "리베이스 중인가" 같은 질문에 log나 grep을 여러 번 우회 호출해야 했고, REPL 세션이 길어지면 세션 시작 시 한 번 수집한 `REPO_CONTEXT`가 낡아도 다시 확인할 길이 없었다. 이제 `git_status`(staged/modified/conflict/untracked/stash/진행 중인 rebase·merge·cherry-pick·revert를 구조화 요약), `git_snapshot_list`(`refs/wip` reflog 나열 — `git stash`와는 별개인 gk의 안전망), `git_snapshot_diff`(스냅샷 ↔ 워킹트리, digest 기본·`raw`로 전체 패치), `git_context`(시스템 프롬프트의 `REPO_CONTEXT`와 동일한 스냅샷을 그 자리에서 재조회 — 대화 중간에 브랜치를 바꾸거나 rebase를 시작했을 때 드리프트를 잡는 용도)가 추가됐다. `REPO_CONTEXT` 자체도 `gk context`를 그대로 재사용해 브랜치/upstream/ahead-behind/dirty 요약/진행 중 작업(재개·중단 명령 포함)/base drift/최신 태그/연결된 worktree 수까지 풍부해졌다. `ai.chat.auto_context: true`(기본 off)를 켜면 `git ls-files` 기반 디렉터리 트리를 `REPO_MAP`으로 시스템 프롬프트에 주입해(깊이 3·파일 300개 상한, aider의 repo-map을 구조 전용으로 축소한 버전) "이 프로젝트 구조가 어떻게 되지?" 류 질문이 `file_list`/`git_grep` 왕복을 소비하지 않게 한다. 새 도구들도 기존 read-only 샌드박스·redact-before-persist 파이프라인을 그대로 통과한다.
- **`gk chat`가 실시간으로 답하고, 긴 대화를 스스로 접고, 더 잘 버틴다.** 답변이 다 만들어질 때까지 화면이 멈춰 있어 긴 답일수록 대기가 길게 느껴졌고, 히스토리가 쌓여도 사용자가 직접 관리할 수단이 없었으며, 세션 시작 실패나 라운드 타임아웃이 종종 세션 전체를 끝장냈다. ① **스트리밍**: 텍스트 응답이 토큰 단위로 실시간 출력되고, 도구를 호출하는 라운드는(최종 텍스트가 아직 없으므로) 자동으로 non-stream 요청으로 폴백하며, JSON/agent 모드(`--json`/`GK_AGENT=1`)는 스트리밍 자체가 꺼진다(envelope는 완성된 답 전체가 필요하므로). ② **`/tokens`**: 시스템 프롬프트·히스토리·도구 결과의 구성비를 문자 수와 근사 토큰 수로 보여주고 `ai.chat.history_budget`(기본 32768) 대비 잔량을 보고하며, 매 턴이 끝날 때 사용량이 80%를 넘으면 같은 기준으로 자동 경고한다. ③ **`/compact`**: 가장 최근 2턴은 원문 그대로 남기고(지금 진행 중인 조사 상태를 손실 있는 요약으로 바꿔버리지 않도록) 그 이전 턴 전체를 provider 요약 호출 1회로 접는다 — 요약 결과가 세션 파일에 기록되므로 나중에 `--continue`로 replay해도 압축된 히스토리 그대로 재현된다. ④ **안정성**: 세션의 첫 라운드(아직 vendor tool-call ID가 하나도 커밋되지 않은 시점)가 실패하면 폴백 체인의 다음 provider로 자동 재시작하고(그 이후 라운드의 실패는 provider를 바꾸지 않는다 — 이미 커밋된 tool-call ID 공간을 깨뜨리지 않기 위해), `ai.chat.round_timeout`이 개별 HTTP 시도 상한과 재시도 루프 예산 양쪽의 바닥값이 되고(아래 cross-vendor 교정 ⑫ 참조 — 이 상한은 응답 본문 읽기까지 포함하므로, SSE 스트림 하나가 곧 답변 전체인 chat에서 30초를 넘기는 정상 답변이 잘리지 않는다), 멈춘 스트림이 라운드 예산을 독식하지 못하도록 스트리밍 *시도*에만 별도의 짧은 서브데드라인을 둬 폴백에 시간을 남기며, 도구 스키마를 위반한 응답(존재하지 않는 도구, 필수 인자 누락)은 1회 재프롬프트한 뒤에도 여전히 깨져 있으면 정상적인 dispatch 에러로 넘어간다.
- **agent 모드의 chat 실패 상태가 정확해지고, `gk doctor`가 provider별 chat 가용성을 알려준다.** `GK_AGENT=1`에서 `gk chat`의 실패는 전부 뭉뚱그려진 `error`였다. 이제 라운드 한도 초과(`ai.chat.max_tool_rounds`)는 `state: blocked` + 라운드 상향/더 빠른 `--model` remedies로, 세션 시작 폴백 체인이 전부 실패한 경우도 `state: blocked` + `gk doctor` remedy로 분류되고, 라운드 타임아웃은 `state: error` + 동일 remedies로(재시도만으로는 해결되지 않으므로), Ctrl-C/취소는 remedy 없는 `state: error`로 구분된다. `gk doctor`(`--ai`/`--verbose`)는 provider마다 `ai chat: <provider>` 행을 추가해 tool-calling 지원 여부와 인증 상태를 `gk ask`류 API 가용성 행과 별도로 보고한다.

### Fixed

- **3차 cross-vendor 패널이 2차 수정 자체가 낳은 회귀 2건(high)을 잡았다.** 같은 3모델(claude-opus-4-8/codex/cursor)에 2차 수정 반영 diff를 재리뷰시킨 결과다. ① **스트리밍 하이브리드의 폴백 예산 분할(`streamAttemptShare=0.6`)이 정상적인 긴 답변을 죽였다**: hung 스트림이 라운드 예산을 독식하는 것을 막으려 스트리밍 시도에 라운드 잔여의 60% 상한을 뒀는데, 총-시간 상한은 hung(무응답)과 slow-but-progressing(정상적으로 오래 걸리는 답변)을 구분하지 못한다 — 생성이 60%를 넘긴 답변은 잘린 뒤 남은 40%로 처음부터 재생성돼 사실상 영구 실패했다(직전 ⑫ Timeout floor가 없애려던 truncation의 재발). 이제 스트리밍 시도는 라운드 컨텍스트 전체를 쓴다. hung 스트림의 상한은 다른 모든 요청과 동일한 per-attempt HTTP Timeout(round_timeout floor)이며, 그 경우 non-stream 폴백도 같은 dead endpoint라 어차피 실패하므로 별도 예산을 남길 실익이 없다. ② **단일 provider의 first-round 타임아웃이 `no_provider`(blocked)로 오분류됐다**: 세션 시작 폴백이 첫 라운드 실패를 전부 `errChatFallbackExhausted`로 감싸면서, 폴백할 다음 provider가 없는 단일 후보의 round_timeout까지 "provider 없음"으로 보고됐다. 이제 후보가 하나면 원래 에러(engine이 `ErrFirstRoundFailed` 안에 이중 `%w`로 보존한 deadline)를 그대로 반환해 `round_timeout`으로 정확히 분류한다. 아울러 2차가 `-z` 파싱으로 전환하며 무력화된 `git_status`의 rename deny 필터(옛 `" -> "` 분리는 `-z`에서 발화하지 않음)를 origin 필드 기반으로 되살려, denied 경로에서 나온 rename이 destination만으로 노출되던 약한 오라클도 막았다. ③ **deny-aware dirty 재계산 실패가 REPO_CONTEXT를 "clean"으로 위조했다**: 2차에서 REPO_CONTEXT의 dirty 카운트를 deny-필터된 `countChatDirty`로 재계산하도록 바꿨는데, 그 `git status` 호출이 일시 실패하면 zero(clean)를 반환해 collector가 이미 계산한 진짜 dirty를 덮어썼다 — F6(수집 실패를 사실로 위장하지 않기)이 고친 것과 같은 클래스를 재도입한 것이다. 이제 재계산 실패는 카운트를 UNKNOWN으로 취급해 REPO_CONTEXT 전체를 강등하고, 다시는 "status가 딸꾹질했으니 작업트리가 깨끗하다"고 단언하지 않는다.
- **`gk chat`의 실패·압축·스트리밍 경로를 cross-vendor 패널이 다시 교정했다 — logic 렌즈 confirmed 13건.** 같은 4개 벤더 모델에 logic 렌즈로 재리뷰시켜 나온 결함들이다. ① **agent 모드가 실패를 성공으로 보고했다**: `chatOneShotFailure`가 분류하지 못한 실패(provider 500, 인증 오류, 파싱 오류)는 `failure`를 비워 뒀고, 빈 값은 봉투의 기본값 `state:"ok"`로 흘러 stdout이 `ok:true` + 빈 답변을 내보냈다 — stderr의 에러 봉투와 정면으로 어긋나는, `state`로 분기하라는 gk 자신의 규약 위반이다. 이제 미분류 실패도 `state:"error"`가 된다. ② `classifyChatTurnError`가 substring 휴리스틱(`isDeadlineErr`)을 sentinel 검사(`errors.Is(errChatFallbackExhausted)`)보다 먼저 돌려, 모든 provider가 타임아웃으로 실패한 경우를 `no_provider`(blocked)가 아니라 `round_timeout`으로 오분류했다 — 정확한 검사를 앞으로 옮겼다. ③ 첫 라운드에서 Ctrl-C를 누르면 취소가 `ErrFirstRoundFailed`로 감싸여 같은 질문이 다음 provider로 재발사됐다 — 사용자 취소는 폴백 대상이 아니다. ④ 첫 턴이 **모든** 후보에서 실패해도 REPL이 폴백 게이트를 닫아, 히스토리가 여전히 비어 있는데도 이후 질문이 마지막 실패 provider에 고정됐다. ⑤ **`/compact`가 Anthropic 세션을 통째로 깼다**: 폴딩 결과의 첫 메시지가 assistant 역할이었는데 Messages API는 첫 메시지가 user여야 한다 — 이제 요약 앞에 합성 user 인트로를 두어 역할 교차를 유지하고, 어댑터에도 이 불변식을 강제하는 가드를 넣어 다음번엔 조용한 400 대신 명확한 에러로 실패한다. ⑥ compact 후의 hard trim이 세션에 기록되지 않아 `--continue` replay가 live 히스토리와 갈렸다 — trim 예산을 compact 레코드에 함께 적고 replay가 같은 트림을 재적용한다. ⑦ `git_snapshot_diff`가 스냅샷을 현재 *인덱스*와 비교해, 스냅샷 시점에 untracked였던 파일을 "삭제됨"으로 오보고했다 — `gk snapshot diff`와 같이 임시 인덱스로 워킹트리 트리를 만들어 tree-to-tree diff를 뜬다. ⑧ `git_status`가 untracked 파일만 있는 작업트리를 `clean:true`(+`untracked_count:3`)라는 자기모순으로 보고했다 — 도구 출력의 `clean`은 untracked를 포함하도록 재정의하고 스키마에 명시했다(gk 내부의 `DirtyFlags` 의미는 불변). ⑨ 손상된 SSE 청크를 조용히 건너뛰어 불완전한 텍스트가 성공한 답변으로 확정될 수 있었다 — 파싱 불가 이벤트는 스트림 실패로 취급해 non-stream 폴백을 탄다(주석·keep-alive·`[DONE]` 같은 정상 SSE 요소는 그대로 처리). ⑩ 멈춘 스트림이 라운드 예산을 전부 소진해 폴백에 남는 시간이 없었다 — 스트리밍 시도는 남은 예산의 60%만 쓰고 나머지를 폴백에 남긴다. ⑪ `collectChatContext`가 수집 실패를 삼켜 `REPO_CONTEXT`가 "이름 없는 브랜치, clean, up-to-date"라고 *단언*했다 — 이제 실패를 사실로 위장하지 않고 강등한다. ⑫ **`ai.<provider>.timeout`이 chat 라운드를 잘랐다**: 직전 수정이 `minTimeout` 해킹을 걷어내며 per-attempt HTTP 상한을 provider 기본값(30s)에 남겨 뒀는데, `http.Client.Timeout`은 응답 본문 읽기까지 포함하므로 SSE 스트림 하나가 곧 답변 전체인 chat에서는 30초를 넘기는 정상 답변이 잘렸다 — `round_timeout`을 개별 시도 상한의 바닥값으로 끌어올렸다. `RetryBudget`은 여전히 별도 필드지만(다른 명령들은 시도 상한을 예산보다 훨씬 작게 둔다) chat 경로에선 둘 다 `round_timeout`으로 같아지고, 이 경로에서 hung 시도가 라운드를 통째로 잡아먹는 것은 타임아웃 총량이 아니라 스트리밍 시도에 걸린 서브데드라인(⑩)이 막는다.
- **`gk chat`의 새 기능들이 deny_paths 경계를 넘지 않는다 — cross-vendor 패널이 잡은 5건.** 이번 사이클의 diff를 4개 벤더 모델(claude·codex·agy·cursor)에 security 렌즈로 교차 리뷰시킨 결과를 반영했다. ① `REPO_MAP`(`ai.chat.auto_context`)이 `git ls-files` 출력을 필터 없이 렌더링해, `file_list`와 `git_status`가 이름조차 내주지 않는 deny 경로를 트리에 그대로 열거했다(모델 3개가 독립적으로 지적) — redaction은 시크릿 *값*을 지우지 트리의 *파일명*을 지우지 않으므로, 이제 트리를 만들기 전에 도구들이 쓰는 것과 같은 deny 목록으로 경로를 거른다(자식이 전부 denied면 부모 디렉터리도 나타나지 않는다). ② `git_status`의 `clean`/`staged`/`modified`/`conflict` 플래그가 필터 *이전* porcelain에서 계산돼, `changed[]`가 이름을 감춰도 `clean:false`가 "denied 파일이 바뀌었다"는 오라클로 남았다 — 이제 필터된 엔트리에서 다시 계산한다. ③ SSE 파서에 총량 상한이 없어 짧고 정상적인 이벤트를 끝없이 보내는 엔드포인트가 라운드 데드라인까지 누적 버퍼를 키울 수 있었다(Scanner의 4 MiB 한도는 *한 줄*만 제한한다) — 16 MiB 상한을 넘기면 스트림을 버리고 기존 non-stream 폴백을 탄다. ④ `--session <id>`와 `last-session` 포인터의 내용이 검증 없이 `sessions/` 경로에 결합돼 `..`로 디렉터리를 벗어난 `.jsonl` 파일에 append할 수 있었다 — id 문자셋을 검증한다. ⑤ `/compact`가 대화 트랜스크립트(=repo가 통제하는 도구 출력)를 fence 없이 요약기에 넘겨, 인젝션이 요약을 조종하면 그 요약이 assistant 턴으로 히스토리에 되돌아왔다 — `REPO_CONTEXT`/`REPO_MAP`과 동일하게 `WrapUntrusted` fence로 감싼다.
- **`gk push`가 커밋 없는 저장소에서 무슨 일인지 분명히 말한다.** 첫 커밋 전 `gk push`는 secret scan을 건너뛴 뒤 git의 알쏭달쏭한 `src refspec main does not match any`로 실패했다(0.113.0에서 스캔 크래시는 고쳤지만 push 자체 메시지는 여전히 불친절했다). 이제 push 진입부에서 unborn HEAD를 감지해 `nothing to push: "main" has no commits yet` + `gk commit` remedy로 안내한다.

## [0.114.1] - 2026-07-09

### Fixed

- **`gk commit`이 provider의 JSON 대신 prose 응답에 재시도한다.** OpenAI 호환 게이트웨이가 `response_format=json_object`를 무시하고 `"I'm sorry, …"` 같은 산문을 뱉으면 classify가 `provider returned malformed response: invalid character 'I'`로 즉사했다 — HTTP는 200이라 기존 429/5xx 전송 재시도 경로를 타지 않았기 때문이다. 이제 classify/compose는 HTTP는 성공했지만 콘텐츠가 요청한 JSON 모양이 아닌 경우를 별도로 감지해 같은 요청을 1회 재발송한다(`maxContentRetry`). 응답이 토큰 한도로 잘린 경우(`errTruncatedJSON`)는 재시도해도 또 잘리므로 제외하고 기존의 "파일 수를 줄이거나 `gk commit --plan -`" 안내를 그대로 띄운다. openai·groq는 nvidia 어댑터 위임으로 자동 적용된다. 5모델×2렌즈 cross-vendor 리뷰가 compose 쪽 갭을 잡아냈다: compose의 plain-text fallback이 prose 첫 줄을 커밋 subject로 받아들여 재시도를 건너뛰던 문제를, json_object 모드 전용 strict 파서(`parseComposeJSON`, fallback 없음)를 분리해 막았다 — prose는 이제 compose에서도 재시도되고 소진되면 쓰레기 subject 대신 명확한 에러로 실패한다. CLI 어댑터(gemini/qwen/kiro)는 markdown을 정상 반환하므로 lenient fallback을 유지한다.

## [0.114.0] - 2026-07-09

### Added

- **snapshot 안전망이 진짜 "자동"이 됐다 — Phase 2 완성.** Phase 1은 `gk snapshot` 명령만 제공해 안전망이 수동이었다([설계 문서](docs/design-snapshot-safety-net.md) §4가 트리거·보존·비교를 Phase 2로 예약). 이번에 세 축을 모두 구현했다. ① **트리거**: `gk snapshot hook install|status|uninstall`이 Claude Code **Stop hook**(`gk snapshot -q`)을 설정 JSON에 설치해, AI가 한 턴을 마칠 때마다 작업트리가 `refs/wip/<branch>`에 체크포인트된다 — 브랜치 히스토리 오염 없이. 설치는 append-only(기존 훅·설정 키 보존)·멱등이고, 숫자는 `json.Number`로 보존해 재직렬화가 `timeout: 30`을 float로 바꾸지 않으며, 파싱 불가 파일은 **덮어쓰지 않고 거부**한다. 기본 대상은 `~/.claude/settings.json`, `--project`는 repo의 `.claude/settings.json`. ② **보존**: `gk snapshot prune [--keep-days N] [--all]` + `snapshot.retention_days` config(기본 0 = off — 업그레이드가 기존 스냅샷을 조용히 지우면 안전망의 계약 위반이라 opt-in). retention이 켜져 있으면 저장 때마다 best-effort로 조용히 expire하고 — 실패해도 저장은 성공한다, 스냅샷 자체가 안전망이므로 — 전부 만료된 ref는 삭제해 `@{n}` 접근이 안 되는 유령 ref를 남기지 않는다. ③ **비교**: `gk snapshot diff [n] [--stat]`가 복원이 적용할 방향 그대로 스냅샷 ↔ 작업트리 차이를 보여준다. ([docs/phase2-improvements.md](docs/phase2-improvements.md))
- **`gk agents hook`에 `collapse` 모드 추가 — 반복 프로브만 정확히 막는다.** 기존 훅은 warn(전부 조언)과 block(covered raw git 전부 거부) 둘뿐이라, block은 일회성 `git status` 하나도 막아 실사용에 과했다. 세션 감사 결과 회수 가능 턴의 대부분이 **오리엔테이션 재프로브**(`git status` → `git log` → `git diff`를 여러 턴에 나눠 실행 — `gk context` 한 번이면 될 것)에서 나오는데, warn 넛지는 트렌드상 이 낭비를 못 줄였다. `--mode collapse`는 그 중간을 노린다: 단발 covered 명령은 여전히 advisory(defer)로 두되, **직전 같은-그룹 raw 프로브를 이어가는 두 번째 호출(collapse 신호)만 deny**해 `gk context` 한 번으로 접게 강제한다. 결정 로직은 순수 함수 `hookDecide`로 분리해 세 모드(warn/collapse/block)를 단일 소스로 관리하고, 기존 `--warn` 설치는 그대로 warn으로 판독된다(하위호환). ([docs/commands.md](docs/commands.md#gk-agents-hook))
- **브랜치 부모를 설정 없이 추론한다 — branchparent Phase 2.** `gk branch set-parent`를 쓰지 않아도, 브랜치의 생성 지점(가장 오래된 reflog 항목)을 `for-each-ref --contains`로 조회해 그 커밋을 포함하는 로컬 브랜치가 **정확히 하나**면 그것을 부모로 쓴다(source: `inferred`) — stacked 브랜치의 `gk status`가 트렁크 대신 진짜 부모 기준으로 비교된다. 후보가 0개/여러 개(main·develop이 둘 다 포함하는 공유 트렁크 repo의 일상)면 추론을 포기하고 기존 base 폴백을 쓰므로 절대 추측하지 않고, reflog가 없는 환경(bare/CI)은 에러 없이 강등된다. **머지 대상은 예외로 못박았다**: 신설한 `Resolver.ExplicitOnly()`로 `land`/`promote`의 hop 대상 결정에는 추론이 아예 관여하지 못한다 — 머지 목적지는 명시적 `gk-parent` 또는 트렁크 폴백에서만 나온다.

## [0.113.0] - 2026-07-04

### Added

- **`gk chat` — 저장소와 대화한다.** `gk ask`가 미리 모은 컨텍스트로 한 번 답하는 것과 달리, chat은 모델이 읽기 전용 도구 7종(git log/show/diff(digest-first)/blame/grep + 파일 읽기/목록)을 **스스로 호출해 근거를 찾아가며** 답하는 에이전틱 루프다. "이 함수 언제 왜 바뀌었지?"라고 물으면 log → blame → 파일 읽기를 알아서 연쇄하고, 실제로 본 SHA와 파일:라인을 인용한다. 모든 도구 호출은 한 줄씩 화면에 표시된다. REPL(`gk chat`) · one-shot(`gk chat "질문"`) · `--continue`(턴마다 append-only JSONL로 `.git/gk-chat/`에 저장, 손상 세션은 경고 후 새로 시작) 세 진입점을 제공하며, REPL에서 Ctrl-C는 현재 턴만 취소하고 턴 실패는 세션을 죽이지 않는다. provider 계층에는 `ToolCaller` capability가 신설됐다(Anthropic tool_use blocks + OpenAI 호환 tool_calls — openai/groq는 nvidia 위임으로 자동 지원, CLI형 gemini/qwen/kiro는 미지원으로 `gk ask` 안내). 보안은 프롬프트가 아니라 코드가 강제한다: repo-root 샌드박스(symlink 해석 후 containment, .git/submodule/타 worktree 차단), 실행 시점 인자 재검증(flag injection 차단), **deny_paths가 과거 커밋 내용에도 적용**(`git show`/`diff` 출력을 파일 단위로 분할해 차단 블록 제거, `git grep`은 `:(exclude,glob)`로 구조적 배제), redact-before-persist(도구 결과가 provider와 세션 파일에 닿기 전 시크릿 제거), 상한(턴당 15라운드·누적 192KB·동일 호출 반복 거부)과 deny 목록은 global config 전용(`ai.chat.max_tool_rounds`/`tool_result_cap`/`deny_paths` — 클론한 repo의 `.gk.yaml`이 예산이나 차단 표면을 못 건드림), remote 정책은 라운드마다 재확인. GK_AGENT에서 REPL은 차단되고 one-shot은 `{answer, tool_calls[], session_id, ...}` envelope을 반환한다. REPL 입력은 x/term 라인 에디터라 ↑/↓로 이전 질문을 오가며 편집할 수 있고, 라운드 예산은 `ai.chat.round_timeout`(기본 120s — 프록시의 간헐 500 재시도까지 수용, 실측 기반)이 지배한다. 출시 전 5모델×2렌즈 cross-vendor 리뷰로 ref 경로 밀반입(`HEAD:.env`)·.git 대소문자 우회·merge commit diff --cc 우회·rename/quoted path 미검사·실패 턴의 세션 오염(Anthropic 역할 교대 위반) 등 15건을 수정했다.
- **AI privacy gate에 벤더 시크릿 패턴이 연결됐다.** 기존 gate는 일반 키워드형 정규식 5개뿐이라 `token=` 같은 키워드 없이 등장하는 GitHub PAT(`ghp_`)·Slack(`xox`)·OpenAI(`sk-`)·AWS 40자 시크릿·PEM 블록이 모든 AI 표면(ask/do/status/log/chat)을 그대로 통과했다 — `gk push`의 시크릿 스캐너가 이미 가진 고신호 패턴들을 gate에 배선해 전 표면에서 redact한다. (gk chat 설계 리서치가 발견한 전 표면 공통 갭)
- **`gk push`가 GitHub repo가 없으면 만들어 준다.** `gk init`은 origin URL만 등록하고 GitHub repo는 생성하지 않아, 첫 push가 "Repository not found"로 실패하곤 했다. 이제 push가 그 이유로 실패하면 origin URL에서 owner/repo를 파싱해 `gh repo create`로 생성한 뒤 재시도한다. GitHub repo 생성은 외부로 나가는 되돌리기 어려운 동작이라 무음 생성은 하지 않는다 — 대화형 터미널에서는 "create it as private and push? [y/N]" 확인을 받고, 비대화형(agent/CI)에서는 `--create-remote` 플래그를 명시했을 때만 생성하며 그렇지 않으면 정확한 `gh repo create` remedy를 안내한다. 기본은 private, `--public`으로 공개 repo. gh가 없거나 origin이 GitHub owner/repo로 해석되지 않으면 기존 git 에러를 그대로 보여준다.

### Fixed

- **`gk push`가 커밋 없는 새 저장소에서 깨끗하게 처리된다.** 첫 커밋 전 `gk push`는 시크릿 스캔이 `git log -p HEAD`를 돌리다 "ambiguous argument 'HEAD'"로 실패했다. unborn HEAD를 감지해 스캔을 건너뛰므로, 이제 git이 직접 "nothing to push"류 메시지를 준다.
- **Easy Mode 에러 표시가 git 명령 에코를 번역하지 않는다.** `git.ExitError`의 명령 에코(`git push --set-upstream origin main: exit code N:`)가 용어 번역을 거쳐 `git push --set-원격 기준점 (upstream) …`처럼 렌더되어, 마치 gk가 한국어를 git 인자로 넘긴 것처럼 보이던 문제를 수정했다. 명령 에코를 stderr 꼬리와 함께 보호 span으로 처리한다. (시크릿 스캔의 중복 stderr splice도 함께 제거)

## [0.112.0] - 2026-07-03

### Added

- **`gk log --ai`가 선택된 커밋 범위를 사용자 언어로 서술한다 — `gk changelog`와 달리 릴리스 노트가 아니라 읽기 동반자다.** `gk log`가 `--since`/`--limit`/pathspec/revision args로 이미 골라낸 범위를 대상으로, 커밋 제목만 모델에 던지는 대신 log.go가 `--hotspots`/`--wip`/`--breaking`/`--cc`에서 이미 계산하는 결정론적 신호(hotspot 파일, WIP 체인, breaking 표시, CC 타입 집계, base 대비 merged/unmerged)를 근거(facts) JSON으로 함께 넘겨 모델이 사실을 지어내지 않고 인용하게 한다. 기존 로그 목록은 그대로 두고 AI 요약은 그 아래에 추가되어 `--graph`/`--lanes`/`--json` 등 기존 옵션과 자연스럽게 합성된다. `--json`(--ai 없이)은 기존 배열 shape을 그대로 유지하고, `--json --ai`일 때만 `{entries, ai_summary}` 객체로 확장된다. 언어는 `output.lang`을 자동으로 따르고 `--lang`/`--provider`로 오버라이드 가능. 대형 범위는 150커밋으로 절단해 payload를 억제하되 집계 신호는 전체 범위에서 계산하며, `resolve.verify`류 원격 차단·프라이버시 게이트·콘텐츠 주소 캐시 등 기존 AI 파이프라인을 그대로 재사용한다. (5모델 cross-vendor 리뷰에서 pathspec 밖 hotspot 유출, remote-gate 순서, self-base 오신호 등 결함을 잡아 반영했다.)
- **cross-vendor 리뷰(5모델×2렌즈)가 잡은 Phase 2 결함 10건을 반영했다.** Critical: delete/modify AI 경로가 confidence 게이트를 우회해 낮은 확신의 삭제 결정이 그대로 실행되던 것(4개 벤더 합류 발견 — 이제 보류·제안 동봉). High: confidence 보류 마커가 `resolve.verify` 빌드 검사를 실패시켜 정상 해결분까지 롤백하는 상호 무효화(잔여 충돌이 있으면 명령 검증을 건너뛰고 명시), 부분 해결 파일이 롤백에서 빠지던 것, multi-pick 후속 라운드의 `remaining` 누락, 롤백 리포트의 삭제 경로 누락. 그 외: pristine 검사가 EOF 빈 줄 편집을 통과시키던 것(한 줄 개행 차이만 허용), AI 모드에서 결정론으로 풀 수 있는 hunk가 모델 확신도에 인질로 잡히던 것(hunk별 기계 overlay + 게이트 면제), merged+빈 응답이 파일을 비우던 회귀(생존 side fallback 복원), 부분 재출력이 사용자의 마커 스타일을 diff3로 바꾸던 것(분류는 enriched로, 재출력은 원본으로), global config 파손 시 안전 설정이 무음으로 꺼지던 것(경고 추가).
- **`gk resolve`의 한계 네 곳을 메꿨다 — base 재구성·부분 safe·완전한 롤백·side-take 원문 강제.** ① git 기본 conflict style은 diff3 base 블록을 남기지 않아 기계 티어의 base 기반 규칙(한쪽 무변경, union 추가성 검사)이 대부분의 repo에서 꺼져 있었다 — 이제 index stage(:1/:2/:3)에서 `git merge-file --diff3`로 base를 **메모리에서 재구성**해 모든 repo에서 작동하며, 워크트리가 pristine 재병합과 바이트 일치할 때만 사용해 손 편집을 절대 덮어쓰지 않는다. ② `--safe`가 파일 단위 all-or-nothing이던 것을 **hunk 단위 부분 해결**로: 증명 가능한 hunk만 고치고 나머지는 마커째 남긴다(파일은 unmerged 유지). ③ delete/modify 해결도 stage를 미룬다 — 워크트리 삭제는 즉시(verify가 진짜 결과를 보도록), index 삭제는 게이트 통과 뒤로 — 검증 실패 시 `checkout -m`이 삭제된 파일까지 복원해 롤백 사각지대가 사라졌다. ④ AI가 "ours/theirs"를 선택하면 그 side의 **원문을 그대로** 적용한다: side를 주장하며 변조된 텍스트를 내는 무음 손상 클래스는 confidence로 못 잡는 것이라 구조적으로 차단했다(marker 경로·degenerate 경로 모두).
- **`gk resolve`에 hunk별 confidence 게이트와 제안 동봉이 붙었다 — Phase 2.** AI가 모든 hunk 해결에 확신도(0.0~1.0)를 보고하고, global config의 `resolve.min_confidence`(기본 0 = off) 미만인 hunk는 **적용하지 않는다**: 파일은 확신 hunk만 치환되고 불확신 hunk는 마커 그대로인 부분 해결 상태로 쓰이며(stage 안 됨, `remaining`으로 보고), 보류된 답은 paused 리포트의 `proposals[]`(파일·hunk 번호·전략·확신도·rationale·해결 라인)로 동봉된다 — 에이전트가 "해결해줘"를 기다리는 대신 제안을 검토해 직접 적용하거나 재실행할 수 있다. 양의 게이트에서 확신도 미보고(구형 응답)는 미달로 취급해 옵트인한 게이트를 우회할 수 없고, multi-pick rebase의 후속 라운드 제안도 리포트에 누적된다. `min_confidence`는 `verify`/`union_files`와 같은 신뢰 경계로 global config 전용이다 — 해결 대상 repo가 기준을 낮출 수 없다.

## [0.111.0] - 2026-07-03

### Added

- **`gk resolve`에 결정론 티어(`--safe`)·검증 게이트·rerere가 붙었다 — "자동 해결을 믿어도 되는 인프라"의 1단계.** 실전 충돌의 상당수는 판단이 필요 없다: 양쪽이 동일, trailing whitespace·줄 끝(CRLF)만 다름(내부 공백·들여쓰기는 문자열 리터럴·Python·Makefile에서 의미를 가지므로 이 티어에 넣지 않는다), (diff3 마커에서) 한쪽이 base 그대로라 반대쪽이 유일한 변경, 그리고 양쪽이 **추가**일 때의 union 파일(`CHANGELOG.md`/`go.sum` — go.sum은 같은 module@version에 다른 해시가 오면 변조 신호이므로 병합을 거부한다). `--safe`는 이 티어만 해결하고 나머지는 마커째 남겨 `remaining`으로 보고하며 — 아무것도 추측하지 않는다 — 같은 분류기가 `--ai`의 pre-pass로도 돌아 AI에 가는 표면을 줄인다. batch 해결(`--strategy`/`--ai`/`--safe`)은 이제 **stage를 미룬다**: 충돌-마커 스캔(상시)과 `resolve.verify` 명령(예: `go build ./...`)이 통과해야 stage·continue가 진행되고 — multi-pick rebase의 후속 라운드에도 같은 게이트가 걸린다 — 실패하면 index의 unmerged stage가 그대로 남아 있는 덕에 gk가 **쓴** 파일만 `git checkout -m`으로 정확히 복원하고(사용자가 이미 손으로 정리한 markerless 파일은 절대 덮어쓰지 않는다) `verify_failed`와 함께 paused로 보고한다 — 잘못된 자동 해결의 비용이 0이 된다. `resolve.verify`·`resolve.union_files`는 **global config에서만** 읽는다: 해결 대상 repo의 `.gk.yaml`이 셸 명령을 심거나 자동 병합 표면을 넓힐 수 없다(`init.ai_gitignore`와 같은 신뢰 경계). `resolve.rerere`(기본 on)는 첫 실행에서 git rerere를 켜고 기록된 해결을 먼저 적용해, 장수 브랜치의 반복 충돌을 AI 비용 없이 처리한다 — 순수 side-take를 약속하는 명시적 `--strategy ours|theirs`에서는 rerere도 건너뛴다. (이 항목의 안전 주장 자체를 5개 모델 cross-vendor 리뷰로 반박시켜 Critical 2건 — 느슨한 공백 규칙, markerless 롤백 파괴 — 을 포함해 11건을 반영한 결과다.)

## [0.110.0] - 2026-07-03

### Added

- **`gk status`가 dirty 항목마다 "마지막으로 만진 시각"을 표시한다.** 상태 화면은 무엇이 바뀌었는지는 보여줘도 언제 바뀌었는지는 보여주지 않아서, dirty 파일 9개 중 방금 작업한 것과 사흘 전에 만지다 만 잔재물을 구분할 수 없었다. 이제 기본 vis(`staleness`)에서 트리·flat 목록의 변경·충돌·untracked 항목 뒤에 mtime 기반 상대 시각이 붙고(`status.go +85 -13 · 1m`, 1분 미만은 `· now` — untracked의 옛 `(Nd old)` 별도 표기는 이 어휘로 통일), agent JSON에는 `entries[].modified_at`(RFC3339)으로 실린다 — 에이전트가 추가 프로브 없이 최근 변경 순 정렬이나 잔재물 판별을 할 수 있다. 경로는 `rev-parse --show-toplevel`로 해석해 저장소 하위 디렉토리에서 실행해도 정확하며, 비용은 toplevel 조회 1회 + 표시 항목당 lstat 1회다. mtime은 "마지막 쓰기" 시각이라 checkout·포맷터도 갱신한다는 한계는 그대로다 — 절대적 저작 시각이 아니라 "아, 최근에 바뀌었구나"의 신호로 읽는 것. (5개 모델 cross-vendor 리뷰가 잡아낸 서브디렉토리 경로 결함·뷰 간 표기 불일치를 반영한 결과다.)

## [0.109.1] - 2026-07-03

### Security

- **`init.ai_gitignore`는 global config에서만 존중된다.** 이 키는 `gk init` 시 원격 AI 호출을 켜는 스위치라서, clone해 온(신뢰할 수 없는) 저장소의 repo-local `.gk.yaml`이 이를 심어두면 그 안에서 `gk init`을 실행한 사람의 프로젝트 메타데이터가 플래그 없이 프로바이더로 나갈 수 있었다 — cross-vendor 리뷰의 쟁점 finding(F6)을 하드닝으로 수용한 것. 이제 `$XDG_CONFIG_HOME/gk/config.yaml`의 값만 읽고 repo-local 레이어는 이 키에 한해 무시하며, 명시 `--ai-gitignore[=false]` 플래그는 여전히 우선한다.

### Changed

- **`gk doctor`/`gk forget`/`gk status`의 목록 미리보기가 공통 헬퍼로 통일됐다.** 상한을 넘는 항목은 셋 다 `+N more` 꼬리로 잘렸음을 표기해, 잘린 목록이 전부인 것처럼 읽히지 않는다.

## [0.109.0] - 2026-07-03

### Added

- **`gk commit`의 AI classify가 대형 작업 트리에서도 mid-JSON 절단 없이 동작한다 — 응답 인덱스 프로토콜, 파일 청크 분할, 응답 토큰 캡 배선.** 종전에는 파일 목록을 프롬프트 그대로 응답에 재나열시켜, 파일이 수천 개면 응답 JSON 자체가 프로바이더의 출력 한도를 넘어 잘렸다(`ai.commit.max_tokens`는 입력 절단 예산일 뿐이라 이 실패를 전혀 제어하지 못했는데, 에러 힌트는 그 값을 올리라고 안내하고 있었다). 이제 프롬프트는 파일을 번호로 나열하고 모델은 번호만 참조해 응답 크기가 경로 길이와 무관해지며, 150개씩 청크로 나눠 호출한 뒤(각 호출의 응답 캡을 파일 수에 비례해 배선) 같은 타입 그룹을 병합하고 커버리지 가드로 누락 파일을 쓸어 담는다 — 5개 어댑터(anthropic/openai 호환/gemini/qwen/kiro) 전부. 에러 힌트도 실제로 듣는 노브(재시도·`--plan` 경로·부분 스테이징)를 가리키도록 고쳤다.
- **`gk init`이 Swift/Dart/C++ 프로젝트를 인식하고, `.gitignore`에 반영 안 된 대형 untracked 트리를 `gk doctor`가 선제 경고한다.** marker 파일 테이블에 `Package.swift`/`pubspec.yaml`/`CMakeLists.txt`가 빠져 있던 탓에, SwiftPM `.build/` 산출물 수천 개가 언어 미탐지 상태로 `gk commit`의 AI classify 페이로드까지 흘러드는 사고가 있었다 — 이제 세 언어 모두 감지되고 각자의 빌드 산출물 패턴(`.build/`·`.swiftpm/`·`DerivedData/`, `.dart_tool/`, `CMakeFiles/`·`cmake-build-*/`)이 스캐폴딩된다. `gk commit`의 2차 방어선(noise 분류)도 `.build`/`.dart_tool`/`.swiftpm`을 인지해 init을 거치지 않은 기존 repo도 보호한다. `gk doctor`의 untracked 검사는 이제 항목이 알려진 toolchain 산출물과 매치되면 그 사실과 함께 `gk init --only gitignore` 조치를 제시한다. AI gitignore 보강(`--ai-gitignore`)은 `init.ai_gitignore: true`로 기본값을 만들 수 있고, provider가 설정된 채로 옵션이 꺼져 있으면 스캐폴드 후 한 줄 힌트가 뜬다.
- **`gk session audit`가 어답션을 프로젝트별로 분해하고, `gk unstage`가 새로 생겼다.** 글로벌 adoption rate 하나로는 "어느 repo에 계약/훅을 깔아야 하는가"를 답할 수 없었다 — 이제 `projects[]`가 raw git 많은 순으로 프로젝트별 adoption을 나열한다(Claude 세션은 워크스페이스 디렉터리로, Codex 세션은 프로젝트 마커가 없어 한 버킷으로 집계). 새 `gk unstage [path...]`는 인덱스만 내리고 워킹트리 내용은 건드리지 않는 안전한 `git reset [-q] HEAD -- <paths>` 형태를 감싸며, audit·hint도 이 형태를 `raw-unstage`(covered)로 인식한다 — 브랜치를 움직이는 reset(`--soft`/`--hard`, `HEAD~1`)은 여전히 `gk undo`의 영역이라 gap으로 남는다.

### Fixed

- **`gk session audit`의 `--since` 시간 윈도우, `--trend --json` 무음 탈락, 순차 스캔 속도.** `--since 30d`(또는 `12h` 등)로 세션 파일을 mtime 기준으로 잘라, 가이던스 수정 이전 세션이 adoption rate를 희석해 "지금 개선되고 있는가"를 가리던 문제를 없앴다. `--trend --json` 조합은 JSON 조기 반환에 막혀 trend를 무음 탈락시켰는데, 이제 기록된 히스토리를 `result.trend[]`로 싣는다. 스캔은 파일 단위로 병렬화되고 `--metric=turns` 경로의 이중 읽기(occurrence 분류와 turn 추출이 파일을 각자 읽던 것)를 1회 읽기 공유로 바꿔, 1,300여 파일 기준 wall ~7.3s → ~1.0s로 줄었다.

## [0.108.0] - 2026-07-02

### Added

- **`gk session audit`가 "전체 역사"가 아니라 "지금"을 측정한다 — `--since` 윈도우, 1-read 병렬 스캔, turn-가중 gap 신호.** `--since 30d`(또는 `12h` 등)는 세션 파일 mtime으로 코퍼스를 잘라, 가이던스 수정 **이전** 세션이 adoption rate를 희석해 "지금 개선되고 있는가"를 가리던 문제를 없앤다 — 리포트에 cutoff가 `since` 필드(human 출력은 `window:` 라인)로 박히고, 걸러낸 파일 수는 note로 남는다. `--trend --json` 조합은 종전에 JSON 조기 반환에 막혀 trend를 무음 탈락시켰는데, 이제 기록된 히스토리를 envelope의 `result.trend[]`로 싣는다. 스캔은 파일 단위로 병렬화되고 `--metric=turns` 경로의 파일 이중 읽기(occurrence 분류와 turn 추출이 각자 읽던 것)를 1회 읽기 공유로 바꿔, 1,300여 파일 기준 wall ~7.3s → ~1.0s — 병합은 수집 순서 그대로 순차라 출력은 결정적으로 동일하다. gap 신호도 로드맵답게 다듬었다: `uncovered-raw-git`의 evidence를 전역 5개 캡 대신 **서브커맨드당 1개씩** 보존하고(희귀 서브커맨드가 예시 없이 보고되던 문제 해소), 원시 형태가 단일 호출이라 gk verb로 바꿔도 turn 절감이 ~0인 서브커맨드(`init`,`clone`,`mv`,`rm`,`archive`,`clean`)는 `one_shot` 라벨로 표시해 count 랭킹이 다중-turn 워크플로 gap(apply/reset 복구 arc) 위로 올라오지 않게 했다. 저수준 plumbing(`merge-tree`,`read-tree`,`checkout-index`,`diff-tree`,`update-index`,`commit-graph`,`cherry`)과 `git kit …` help 잔여물, `remote`/`submodule`의 read-only 형태(`remote -v`/`show`/`get-url`, `submodule status`/`summary`)는 gap에서 제외하되, 변경형(`remote add`/`set-url`, `submodule update`/`add`)은 missing-verb 신호로 유지한다.
- **`clone.hosts`가 계정 프로필이 되고, `gk init`이 그 프로필로 origin을 연결한다.** alias에 `owner`를 주면 `alias:repo` 단축이 owner를 프로필에서 완성하고(`gk clone personal:playground`), `ssh_host`는 `~/.ssh/config`의 Host alias를 ssh URL에 심어 다중 계정 키 분리를 지원한다. origin이 없는 repo에서 `gk init`은 remote 연결 단계를 하나 얹는다: 등록된 계정 프로필을 **config 선언 순서 그대로** 피커에 나열해 두 키 입력으로 연결하고, 프로필이 없으면 direct 입력(owner/repo 또는 URL) 후 그 계정을 글로벌 `clone.hosts`에 저장할지 제안한다. 비대화형은 `--remote <alias|alias:repo|owner/repo|URL>`(+`--name`, `--ssh`/`--https` 프로토콜 오버라이드)로 프롬프트 없이 연결하고, JSON 결과에 `result.remote = {status, name, url, alias}`가 실린다. `gk clone`과 달리 여기서 알 수 없는 alias는 에러다 — `git remote add`는 오타를 그대로 기록해 첫 pull에서야 터지기 때문. Esc는 언제든 remote 단계만 건너뛰며, 연결 후에는 원격 저장소가 아직 없을 때를 위한 `gh repo create` 후속 명령을 안내한다.

## [0.107.0] - 2026-07-02

### Added

- **`gk fleet`가 파일 수준 가시성을 갖췄다 — 병합 change feed, LAST CHANGE 컬럼, fsnotify 즉시 반응.** 대시보드 테이블에 worktree별 최근 변경 파일(LAST CHANGE) 컬럼이 붙고, 테이블 아래에는 어떤 worktree의 어떤 파일이 바뀌었는지 시간순으로 합쳐 보여주는 change feed pane이 흐른다(`e` 토글, 시작 시점의 dirty 파일은 baseline으로 조용히 넘기고 이후 변화만 기록, 200건 ring buffer). `--feed-stats`(또는 `fleet.feed_stats`)를 켜면 이벤트에 +/− 라인 수가 붙는다(worktree당 poll마다 `git diff --numstat` 2회 추가 비용이라 옵트인). 내부적으로 worktree당 2회 돌던 porcelain 스캔(dirty 카운트용 + mtime용)을 `--no-optional-locks` 단일 스캔으로 통합해 파일 가시성을 얹고도 poll 비용은 오히려 줄었고, single-repo 경로도 multi-repo처럼 `GIT_OPTIONAL_LOCKS=0`으로 실행해 에이전트의 `index.lock`과 경합하지 않는다. filesystem watch를 세울 수 있으면 편집에 즉시 반응하고 poll은 12s heartbeat로 강등된다(worktree N개가 프로세스 FD 예산을 나눠 쓰며, 예산 초과 worktree는 heartbeat로 degrade; 이벤트 폭주는 in-flight 1회로 coalesce). TUI 조작도 확장: `w`가 single-repo에서도 해당 worktree의 `gk status --watch`로 드릴다운하고, `f`/`s`가 view 필터(all→busy→stuck)와 정렬(default→activity→status)을 순환하며, detail 패널에 해당 worktree의 최근 이벤트 3건과 land-ready 브랜치의 다음 행동(`gk worktree remove <branch>`)이 표시된다.
- **`gk fleet --events` — 오케스트레이터용 NDJSON 이벤트 스트림 + `fleet.notify` 전이 훅.** one-shot `--json` 스냅샷이 "지금 상태"라면 `--events`는 "바뀌는 순간"이다: `file-changed`(file/note±stats) / `status-changed`(from/to) / `op-start`·`op-end`(operation) / `land-ready` 이벤트를 한 줄에 하나씩 스트리밍해, 감독 에이전트가 스냅샷을 폴링·diff하는 대신 구독한다. `GK_AGENT=1`에서는 첫 줄에 `{"schema":1,"state":"streaming",...}` 헤더 프레임을 먼저 내보내 one-shot envelope 계약과 구분된다(플래그명은 기존 `gk follow` 커맨드와의 충돌을 피해 `--events`). `fleet.notify` config(`conflict`/`paused`/`land_ready` → shell 명령)를 주면 해당 전이에 `GK_FLEET_*` 환경변수를 실어 훅을 실행한다 — TUI와 스트림 양쪽에서 동작하는 옵트인.

## [0.106.0] - 2026-07-01

### Added

- **`gk worktree finish`에 quality-gate 훅(`--gate`)이 붙어 merge 전후에 외부 리뷰 명령을 실행한다.** feature worktree를 부모/base로 합칠 때 `--gate "xm panel {patch} --json"`을 주면, gk가 target 브랜치 lock을 먼저 잡고 그 lock 하에서 target tip SHA를 고정한 뒤 정확히 merge될 patch를 생성해 gate 명령에 넘긴다 — gate가 승인한 patch와 실제 merge되는 patch가 병렬 finish 사이에서도 어긋나지 않는다. `--gate-phase before|after|both`로 실행 시점을 고르고(기본 before), before gate가 실패하면 merge 없이 `state:"blocked"`(target 무변경)로, after gate가 실패하면 merge는 유지한 채 `state:"paused"`(exit 3)로 멈춰 cleanup을 보류하고 resume/abort 복구 명령을 `result.gate.recover`에 싣는다(`--resume-accept`로 재개, 또는 pinned SHA로 rewind). gate 명령은 `strings.Fields`로 argv 토큰화 후 각 `{token}`(`{patch}`,`{source}`,`{target}`,`{base_sha}`,`{head_sha}`,`{target_before_sha}`,`{target_after_sha}`,`{phase}`)을 단일 argv 원소로 치환해 shell을 거치지 않으므로 injection 경로가 없다(정밀 제어는 반복형 `--gate-arg`, `xm panel` 축약은 `--panel-review`). target lock과 감사용 run-state 파일은 linked worktree 간 공유되도록 `<git-common-dir>/gk/locks/`·`<git-common-dir>/gk/worktree-gate/`에 두고(`--gate-phase both`는 before/after 기록을 각각 남긴다), `--gate-timeout`/`--gate-keep-patch`로 실행 한도와 patch 보존을 제어한다. `--resume-accept`는 브랜치가 실제로 target에 병합됐을 때만 cleanup을 수행하고(미병합이면 `blocked`로 거부해 미병합 작업 손실 방지), after gate는 이미 published된 통합을 되돌릴 수 없으므로 `--push`와 `--gate-phase after|both`의 조합은 거부한다. gate를 주지 않으면 기존 finish 동작과 byte-identical.

## [0.105.0] - 2026-07-01

### Changed

- **`gk agents install`이 기본으로 compact 계약 블록을 설치한다.** 에이전트가 반드시 지켜야 할 최소 git-kit 라우팅 규칙만 instruction 파일에 넣어 세션 컨텍스트 비용을 줄이고, 상세 레퍼런스가 필요한 경우 `gk agents print --full` / `gk agents install --full`로 기존 긴 블록을 선택할 수 있다. 계약 버전은 v22로 올라가며, `gk agents check`는 같은 버전의 compact/full 블록을 모두 최신으로 인정한다.
- **`gk resolve` 경로를 더 보수적으로 다룬다.** agents compact 블록은 AI 충돌 해결 shortcut을 기본 행동으로 제안하지 않고, `resolve`도 명시 요청 시에만 쓰도록 제한한다. 코드 경로에서는 `--strategy ours|theirs`가 AI provider를 보지 않는 순수 기계적 전략으로 고정되고, `resolve --ai`는 hunk index/schema를 검증한 응답만 적용한다.
- **agent/json/CI 모드에서는 TUI prompt를 열지 않는다.** TTY가 있어도 `GK_AGENT=1`, `--json`, `CI=true`인 실행은 interactive로 간주하지 않는다. `gk sync`의 dirty-tree stash prompt, `gk pull --no-autostash`, `gk resolve` interactive fallback, destructive confirmation prompt들이 이제 명시 플래그(`--autostash`, `--strategy`, `--yes` 등)를 요구하는 non-interactive 경로로 빠진다. `gk doctor --fix`는 배치 수정 경로가 없어(finding별 대화형 선택 전용) 비대화형에서 조용히 성공하는 대신 명확히 실패한다 — agent envelope에 `state=error`와 힌트(`gk doctor --json`의 finding별 fix를 직접 실행)를 실어, 에이전트가 no-op을 "복구됨"으로 오독하지 않게 한다.

### Fixed

- **`gk session audit`가 raw `git clone`·`git filter-repo`를 gk-covered로 분류한다.** 종전에는 두 명령이 uncovered로 남아 turn 절감 리포트에서 누락됐는데, 이제 `git clone`은 `git-kit clone`(short-form URL 확장), `git filter-repo`는 `git-kit forget`(history에서 경로 제거)으로 각각 대체 가능함을 인식하고 권고와 함께 집계한다.

## [0.104.0] - 2026-06-30

### Added

- **`gk session audit`가 raw git "발생 횟수"를 넘어 "turn 절감"을 측정한다(`--metric=turns`).** gk의 목적은 에이전트가 여러 tool-call(=여러 turn)로 쪼개 실행한 raw git을 하나의 gk 호출로 접어 turn을 줄이는 것인데, 종전 audit은 raw git을 납작하게 세기만 해 `git status`(turn1)·`git log`(turn2)·`git diff`(turn3)처럼 **별도 turn으로 쪼개진** 경우(접으면 2 turn 절감)와 `git status && git log && git diff`처럼 **이미 한 turn**인 경우(절감 0)를 구분하지 못했다. 이제 `--metric=turns|both`로 켜면 Claude는 assistant message-id, Codex는 function_call 배치로 turn 경계를 잡아(병렬 호출은 같은 turn) 같은 그룹의 raw git이 인접한 여러 turn에 걸친 "collapsible run"을 찾아 `estimated_turns_saved`와 gk 호출별 절감 내역을 보고한다 — 실패-재시도(`is_error`), 다른 repo, 다른 객체를 보는 `git show A`/`B`(paging)는 접지 않는다. `--viz`는 collapsible run을 turn-graph(`●─●`)로 그리고, `--record`/`--trend`는 매 실행을 `~/.gk/audit-history.jsonl`에 적어 절감 추이를 sparkline으로 보여준다. 같은 분류기를 공유하는 `gk agents` PreToolUse 훅은 라이브 세션 transcript의 직전 turn을 읽어, 대기 중인 명령이 직전 raw git run을 이으면 둘을 gk 한 번으로 합쳐 turn을 아끼라고 실시간으로 안내한다. 옵트인이라 `--metric`을 주지 않으면 기존 occurrence 출력·스키마가 그대로 유지된다.

## [0.103.1] - 2026-06-29

### Fixed

- **paused 상태가 이제 종료 코드 3으로 끝나 `gk batch`·`gk land`가 멈춤을 감지한다.** 종전엔 충돌로 중단된 `gk continue`·`gk resolve`나 `gk bisect`의 수동 후보가 `state:"paused"` envelope을 내면서도 프로세스는 **exit 0**으로 끝났다 — 그래서 이들을 자식 프로세스로 실행하는 `gk batch`/`gk land`가 "멈춤"을 성공으로 오인해 다음 단계(예: `push`)로 그냥 넘어갔다(문서가 약속한 "exit 3" 계약과도 어긋났고, batch의 `exit==3` 감지 분기는 도달 불가능한 죽은 코드였다). 이제 paused 명령은 envelope 출력 모드(agent/human)와 무관한 별도 채널인 **종료 코드 3**을 내고(`cmd/gk/main.go`가 `ExitError`에서 코드를 뽑아 종료하되 이미 렌더된 결과 위에 에러를 덧쓰지 않는다), 완료(`done`)된 작업은 종전대로 exit 0이다. `gk batch`/`gk land`는 paused step을 만나면 그 step을 `paused`로 보고하고 나머지를 건너뛰며, 자신도 exit 3을 전파해 상위 batch/land가 중첩 멈춤을 똑같이 감지한다.

## [0.103.0] - 2026-06-29

### Added

- **`gk bisect` — 회귀를 처음 넣은 커밋을 이분 탐색으로 찾는다.** 표준 디버깅 도구인 `git bisect`는 상태 보존형·대화형이라 매 단계 작업 트리 HEAD를 체크아웃하며 휘젓는다 — 에이전트가 중간에 길을 잃기 가장 쉬운 git 시나리오이고 gk가 감싸지 않던 공백이었다. `gk bisect`는 탐색을 버려도 되는 detached worktree에서 돌려 **작업 트리와 HEAD를 건드리지 않는다**. 두 모드를 지원한다: 분류 명령을 `--`로 주면(`gk bisect --good v1.2 --bad HEAD -- go test ./...`) `git bisect run`을 위임해 완전 자동으로 범인 커밋을 `{culprit:{sha,subject,author,date}, good, bad, tested}` envelope으로 반환하고, 명령 없이 시작하면 후보 커밋마다 `state:"paused"`로 멈춰 `gk bisect good|bad|skip`으로 진행하며 `gk bisect reset`으로 끝낸다(rebase paused와 동형 계약, 세션은 `<git-common-dir>/gk/bisect.json`에 영속). 진행 중에는 `gk context`가 `bisect` 필드와 다음 동작을, `gk fleet`이 그 worktree를 `bisect` 상태로 표시한다.

## [0.102.0] - 2026-06-29

### Added

- **`gk fleet`가 여러 저장소를 한 화면에서 감독한다(multi-repo).** 종전엔 `git worktree list` 한 번이라 한 저장소의 worktree 경계를 못 넘었다 — 에이전트가 서로 다른 repo(`~/work/project/agentic/{gk,aic-rust,…}`)에서 동시에 작업하면 한눈에 못 봤다. 이제 `--repos`/`--scan`/`--all`(또는 `fleet.repos`/`fleet.scan`/`fleet.depth`/`fleet.exclude` config)로 multi-repo 모드에 진입하면, 발견된 모든 repo의 worktree를 모아 TUI는 repo 그룹 헤더로 묶어 보여주고(`space`로 접기/펼치기, `w`로 선택 worktree의 `gk status --watch` change-feed로 들어갔다 복귀), `--json`은 flat 배열을 유지하되 각 항목에 `repo`/`repo_root`를 달아 `jq 'group_by(.repo_root)'`로 그룹핑할 수 있다. 발견은 `git rev-parse --git-common-dir`로 dedup해 symlink나 linked worktree로 같은 repo가 중복 집계되지 않고, gather에 실패하거나 3초 내 응답 못 한 repo는 조용히 사라지는 대신 `status:"error"` 항목으로 노출된다. fleet은 네트워크를 쓰지 않고(fetch 없음) 모든 probe를 `GIT_OPTIONAL_LOCKS=0`로 돌려 그 repo에서 편집 중인 에이전트의 `git add`와 `index.lock` 경합을 피한다. 저장소 안에서 인자 없이 실행한 `gk fleet`은 `fleet.*` config가 있어도 기존대로 single-repo로 남으며(config는 저장소 밖에서 실행할 때만 multi-repo를 자동 활성화), 저장소 안에서 강제하려면 `--all`을 쓴다.

## [0.101.1] - 2026-06-29

### Added

- **`gk session audit`와 `gk agents` PreToolUse 훅이 raw `git stash`를 인식해 `git-kit stash`로 안내한다.** 종전엔 stash 분류기가 없어 `git stash`가 `uncovered-raw-git` 갭으로 잘못 집계됐고 block 훅도 그냥 통과시켰다. 이제 `gitSegmentFinding`이 stash를 `raw-stash`(covered)로 분류하며 — 분류기·audit·훅이 공유하는 단일 소스(`hint.go`)라 한 번의 추가로 셋이 함께 개선된다 — `gitKitStashCovers`가 인자를 보고 git-kit stash가 실제 등록한 서브명령(`push`/`list`/`pop`/`apply`/`drop`, 인자 없는 bare 포함)만 covered로 잡고, 대응 verb가 없는 `show`/`clear`/`branch`/`create`/`store`는 갭으로 남긴다(`git checkout -- <file>` 제외와 동형). `git reset`·`git restore`는 gk의 같은 이름 verb가 "리모트로 리셋"·"dangling 작업 복원"이라 의미가 달라 의도적으로 매핑하지 않는다.

## [0.101.0] - 2026-06-29

### Changed

- **`gk push`·`gk ship`의 pre-push 시크릿 스캔이 보고하는 줄 번호를 현재 HEAD 파일 기준으로 맞춘다.** 종전엔 `remote/branch..HEAD`를 `git log -p`로 커밋별로 훑어, 이른 커밋에서 추가된 토큰이 *그 커밋 시점의* 줄 번호로 보고됐다 — 이후 커밋이 그 위에 줄을 끼워 넣으면 최종 파일에서의 실제 위치와 어긋났다. 이제 스캔 기준점(`resolveScanCmp`: 브랜치 upstream → base의 remote ref)을 정하고 그 base와의 net 3-dot diff(`base...HEAD`)로 hunk를 현재 HEAD 파일에 앵커링해, `src/foo.rs:218`처럼 편집기에서 보이는 줄과 일치하는 위치를 보고한다.

### Fixed

- **pre-push 시크릿 스캔이 push 범위 안에서 한 커밋에 추가됐다가 다음 커밋에서 지워진 시크릿도 잡는다.** net 3-dot diff(`base...HEAD`)는 추가와 삭제가 상쇄돼 사라진 시크릿을 보지 못하지만, `git push`는 두 커밋을 모두 발행해 시크릿이 히스토리에 남는다 — 게이트가 정확히 막아야 할 "시크릿을 커밋한 뒤 다음 커밋에서 지우고 push" 경우가 조용히 통과됐다. 이제 `scanCommitsToPush`가 발행될 커밋 범위(`base..HEAD`)를 커밋별로 한 번 더 훑어 history-only 시크릿을 합치고(겹치면 net diff의 HEAD 기준 정확한 줄이 이긴다), `resolveScanCmp`는 리모트에 없는 로컬 base로 폴백하지 않는다 — 폴백하면 그 base 커밋들이 발행되면서도 스캔에서 빠졌기에, fresh/empty 리모트로의 첫 push는 전체 히스토리를 스캔한다.

## [0.100.0] - 2026-06-25

### Added

- **Agent용 worktree lifecycle 명령을 추가한다: `gk wt acquire`, `gk wt finish`, `gk wt cleanup`.** `acquire`는 branch worktree를 만들거나 재사용하고 `worktree.init`을 기본 실행해 JSON `path`를 돌려준다. `finish`는 현재 worktree에서 `promote`(기본) 또는 `land --to`(`--push`)로 부모/base에 통합한 뒤 `--cleanup`/`--delete-branch`를 수행한다. `cleanup`은 기본 dry-run으로 완료된 worktree 후보를 찾고, `-y`에서만 current/dirty/live-lock/protected/unmerged 항목을 제외한 안전 후보를 제거한다.

### Changed

- **`gk follow`가 branch 인자를 생략하면 현재 branch를 따른다.** `gk follow -- make test`처럼 hook만 넘기는 사용이 자연스럽게 current branch mirror로 동작하고, detached HEAD에서는 명시 branch를 요구한다. 컨테이너 기본 실행도 `main` 고정 대신 mounted repo의 current branch를 따르도록 맞췄다.
- **agents 계약 v20에 worktree lifecycle 흐름을 반영한다.** `gk agents install`이 생성하는 CLAUDE.md/AGENTS.md 지시에 `worktree acquire`로 `result.path`를 얻어 cwd로 쓰고, `worktree finish --to parent --cleanup`으로 부모에 통합하며, `worktree cleanup --merged --stale 7d`로 완료 worktree를 일괄 정리하는 agent 표준 경로를 추가한다.
- **`gk wt run`의 `worktree.init` 적용을 `--init` 옵트인으로 바꾼다 — 기본 실행에서는 더 이상 init하지 않는다(종전엔 worktree 생성 시 자동 실행).** 실행(`run`)과 setup(`acquire`)을 분리한다: 이제 `--init`을 줘야 worktree.init이 돌고, 그때는 새로 만든 worktree뿐 아니라 **재사용하는 worktree에도** bootstrap을 다시 적용한다. JSON 결과에 `init` 상태(`done`/`skipped`)를 포함한다.

## [0.99.0] - 2026-06-24

### Added

- **`gk promote`·`gk land`에 `--autostash`를 추가한다 — 부모(받는) worktree가 dirty여도 통합을 진행한다.** worktree에서 작업한 브랜치를 부모로 통합할 때, 부모 브랜치가 다른 worktree에 체크아웃돼 있고 거기 저장 안 한 변경이 있으면 종전엔 `working tree has tracked changes`로 막혔다(promote/land엔 우회 플래그가 없었다). 이제 `gk promote --autostash` / `gk land --autostash`는 내부 `gk merge --into` 단계로 `--autostash`를 전달해, 받는 worktree의 변경을 머지 전에 stash했다가 머지 후 pop으로 되돌린다. 받는 worktree는 남이 작업 중인 상태일 수 있어 **기본이 아닌 명시적 옵트인**이다. 더불어 dirty-receiver 거부 메시지가 이제 `rerun with --autostash …`로 한-플래그 해결책을 안내한다(종전엔 `cd <path>`만).

- **`promote.autostash` / `land.autostash` config(및 `GK_PROMOTE_AUTOSTASH` / `GK_LAND_AUTOSTASH` env)를 추가한다 — 위 `--autostash`를 기본으로 켠다.** worktree 흐름에서 부모 체크아웃이 으레 dirty인 사용자를 위해, 매번 플래그를 붙이는 대신 `gk config set promote.autostash true`(또는 `land.autostash`)로 기본화한다. 해상도는 명시 플래그 > config > 기본(false): config로 켜둬도 `--autostash=false`로 이번 한 번만 끌 수 있다. `gk land --promote` 플래그와 새 `promote:` config 섹션의 이름 충돌은 `reservedConfigSections`에 `promote`를 더해 막았다(플래그는 그대로, config 섹션도 보존).

### Changed

- **`gk pull`이 저장 안 한 변경을 만나면 기본으로 자동 보관(autostash)하고, 인터랙티브 멈춤을 없앤다.** 종전엔 dirty 트리에서 `[s] stash & continue / [c] cancel` 프롬프트를 띄워 멈췄고(화면 없는 CI에선 아예 거부) — 정작 충돌 여부는 stash→통합→복원의 *복원* 단계에서야 갈리는데 그 *전에* 묻는 마찰이었다. 이제 추적 중인 변경을 합치기 전에 stash에 넣고 합친 뒤 되돌리며, 충돌만 없으면 묻지 않고 `stashed N / restored N` 한 줄로 흘려보낸다 — CI(비-TTY) 실행도 더 이상 멈추지 않는다. 복원 시 내 변경과 가져온 커밋이 같은 부분을 건드릴 때만 멈춘다(0이 아닌 종료, 보관함은 그대로 보존되고 명확한 해결 힌트를 단다). 끄려면 `--no-autostash`(또는 `pull.autostash: false` / `GK_PULL_AUTOSTASH=0`)로 예전 게이트를 되살린다(TTY 프롬프트, 비-TTY 거부). `--autostash`는 설정으로 꺼둬도 한 번은 강제로 켠다. `gk sync`의 같은 프롬프트는 이번 변경 범위 밖이다.

- **`gk sw`·`gk wt`(및 모든 TablePicker)가 터미널이 좁아지면 우선순위가 낮은 컬럼을 통째로 떨어뜨려 중요한 컬럼을 지킨다.** 종전엔 컬럼이 화면 폭을 넘으면 bubbles/table이 *오른쪽 끝부터 글자 단위로* 잘라내, 폭은 짧지만 가치 높은 AGE가 가장 먼저 사라지고 UPSTREAM은 글자가 깨진 채 남았다. 이제 `TablePicker.ColumnPriority`(헤더 제목→keep-weight 맵)를 받아, 폭이 모자라면 화면 점유(렌더 할당 폭) 기준으로 가장 낮은 우선순위 컬럼부터 한 컬럼씩 깔끔하게 드롭하고(동률이면 오른쪽부터), 최소 한 컬럼은 남긴다. 드롭된 수는 부제 옆 `+N cols · widen` 노트로 알린다. 제목으로 키를 잡으므로 `gk wt`의 `g` 전역 토글처럼 컬럼 레이아웃이 바뀌어도 우선순위가 어긋나지 않는다. `gk sw`는 BRANCH(항상 유지) > AGE > UPSTREAM > WORKTREE > HASH 순, `ColumnPriority`가 nil인 기존 picker는 동작 그대로다. (참고: 셀에 색이 있으면 bubbles/table이 ANSI 포함 길이만큼 화면을 채우므로, 매우 좁은 폭에선 색칠된 BRANCH 셀이 화면을 다 먹어 AGE까지 떨어질 수 있다 — 이 경우 노트가 안내한다.)

- **`gk wt`(인터랙티브 worktree picker)에 HASH·AGE 컬럼을 추가한다.** 종전엔 BRANCH·SOURCE·PATH·FLAGS(전역 모드는 PROJECT·BRANCH·PATH·FLAGS)만 보여 worktree가 가리키는 커밋과 마지막 작업 시점을 한눈에 알 수 없었다. 이제 로컬 모드는 `BRANCH·SOURCE·HASH·AGE·PATH·FLAGS`로, HASH는 각 worktree의 실제 HEAD(`WorktreeEntry.Head`, detached/bare 포함)에서, AGE는 브랜치 tip 커밋 시각에서 채운다. 위 반응형 드롭과 묶여 BRANCH > AGE > PATH > SOURCE > FLAGS > HASH 우선순위로, 좁아지면 HASH가 먼저 비켜나고 AGE는 끝까지 남는다. 전역(`g`) 모드는 다른 프로젝트의 커밋 시각을 이 repo에서 풀 수 없어 AGE 컬럼을 빼고(빈 컬럼 대신 생략) HASH만 보여준다.

### Fixed

- **이미 머지된 브랜치를 `gk merge --into`(및 그 위의 `gk promote`·`gk land --to`)할 때 받는 worktree가 dirty면 거부하던 버그를 고친다.** source가 이미 receiver의 조상(=통합 완료)이면 머지는 받는 worktree를 전혀 건드리지 않는 no-op인데, 종전 worktree 경로(`runMergeInto`→`runMergeCore`)는 그 판정 *전에* 받는 worktree의 dirty 체크를 먼저 해 `working tree has tracked changes`로 거부했다 — 부모 브랜치 체크아웃에 무관한 변경이 쌓여 있을 뿐인데 promote가 실패하는 혼란. 이제 받는 worktree로 라우팅하기 전에 `isAncestor(source, into)`를 먼저 검사해 `Already up to date — <into> already contains <source>`로 깔끔히 끝낸다(bare 경로는 `base==sourceSHA`로 이미 처리하던 것의 worktree 짝). 실제로 새 커밋이 있는 머지는 종전대로 dirty receiver를 막는다.

## [0.98.0] - 2026-06-24

### Added

- **`gk agents hook`을 추가한다 — Claude Code PreToolUse 강제 훅을 명령으로 설치·원복한다.** `gk agents install`이 까는 지시 블록(CLAUDE.md/AGENTS.md)이 "조언"이라면, 이 훅은 명령 실행 시점의 강제다. `gk agents hook install`이 `settings.json`의 `hooks.PreToolUse`에 Bash 매처 엔트리를 더해, 매 Bash 호출 직전 `gk agents hook run`(이 바이너리의 핸들러)이 명령을 `gk session audit`과 같은 매핑으로 분류한다. 두 모드 — warn(기본, 명령은 그대로 실행하되 에이전트에 노트를 주입)과 block(`--mode block`, covered raw git을 deny해 git-kit으로 재시도시킴). settings 편집은 수술적이다(tidwall sjson/gjson): gk 엔트리만 더하거나 빼고 나머지 훅·설정은 보존하며, `.bak`을 먼저 쓰고 파일 권한을 유지하고 `--dry-run`으로 미리 본다. `--global`은 repo 대신 `~/.claude/settings.json`을 대상으로 한다. 핸들러는 fail-open이다 — 비-Bash·미커버·빈 명령·깨진 stdin이면 아무것도 출력하지 않고 정상 흐름에 맡긴다.

- **`gk hint`를 추가한다 — raw git 한 줄을 그에 대응하는 git-kit 동사로 매핑한다.** `gk session audit`이 쓰는 분류기를 단일 명령에 적용해, 셸 명령(인자 또는 stdin)을 받아 `{covered, kind, covered_by, suggestion, matched}`를 emit한다(`--json`/사람용 한 줄). 체인이면 최고 심각도 패턴을 고르고, `--exit-code`는 git-kit 대체가 있으면 1로 나가 훅 스크립트가 분기할 수 있게 한다. 읽기 전용 plumbing(`rev-parse`/`config` 등)·이미 git-kit인 명령은 통과시킨다. `gk agents hook`의 백엔드이자 audit 매핑의 단일 출처다.

- **`gk session audit`가 미커버 raw-git을 `uncovered-raw-git` gap finding으로 서피싱하고, `checkout`/`switch`·`worktree`를 covered로 승격한다.** 종전 audit은 git-kit이 *대체하는* raw git만 잔소리했고, git-kit이 대응 동사가 없는 raw git은 리포트에 안 보였다(죽어 있던 `gap` 인프라). 이제 어떤 covered 분류기에도 안 걸리고 plumbing(`rev-parse`/`config`/`cat-file`/diff 변형 등)이 아닌 raw git을 모아 subcommand 분해(`stash x4, apply x3, …`)와 함께 emit한다 — 잔소리 도구에서 "무엇을 만들지" 알려주는 로드맵으로. 더불어 raw `git checkout <branch>`/`git switch`는 `git-kit switch`, `git worktree …`는 `git-kit worktree`로 매핑하는 `raw-branch-switch`·`raw-worktree` 분류기를 더해(`checkout -- <path>` 파일 복원 형태는 제외) 종전 gap에 잘못 새던 항목을 covered로 옮긴다. adoption 줄에 미커버 수(`… ; K had none`)를 분리해 채택률 지표가 plumbing을 누수로 오인하지 않게 한다.

- **agents 계약 v19 — 블록 상단에 raw-git→git-kit DON'T→DO 규칙 표를 단다.** `gk agents install`이 CLAUDE.md/AGENTS.md에 까는 계약을, 긴 산문 레퍼런스에서 스캔 가능한 규칙집으로 바꾼다. audit이 잡는 누수 패턴(status/log/diff probe→context, add+commit→commit, checkout/switch→switch, worktree, pull/merge/rebase→pull/sync/…, tag+push→ship, full diff→diff, 체인→batch, short `gk`→`git-kit`)을 표 한 장으로 최상단에 올리고, 읽기 전용 plumbing은 raw로 둔다는 예외를 명시한다. 기존 상세 산문은 `### Detail`로 강등해 보존한다. 계약 버전이 18→19로 올라 `gk agents check`가 모든 repo에서 drift를 감지한다.

- **`gk fleet`이 worktree별 활동성·중단된 작업·parent/land 준비도를 보여주고, 커서 행 상세 패널과 라이브 벽시계를 단다.** 병렬 에이전트 감독에서 "누가 멈췄나·언제 작업했나·정리해도 되나"를 채우기 위해, 엔트리마다 `active_ago_s`(HEAD 커밋 시각, dirty면 변경 파일 mtime으로 끌어올림 — 커밋 안 한 채 편집 중인 에이전트도 "now"), `operation`+`resume`(중단된 rebase/merge/cherry-pick + `gk continue`), `parent`/`parent_behind`/`land_ready`를 더한다(JSON 계약 append-only). `paused`를 새 status로 두어 conflict보다 우선 표시하고(브랜치 옆 `⏸`), TUI는 글랜스 테이블에 커서 행 상세 패널을 붙이고(`enter` 토글) 헤더 우측에 `gk status --watch`와 같은 라이브 벽시계(1초 render-only tick)를 그려 폴 사이에도 살아 있음을 보여준다.

### Changed

- **`gk commit`의 AI classify 기본 timeout을 30s→120s로 올리고, classify 진행을 경과/한도 카운트다운 스피너로 보여준다.** 파일이 많을 때 30s로는 classify 호출이 자주 `context deadline exceeded`로 끊겼다(이 timeout은 재시도까지 포함한 전체 예산이다) — `ai.commit.timeout` 기본값을 120s로 올린다(채팅 timeout은 30s 유지). 더불어 classify 스피너에 `42s / 120s` 경과/예산 카운트다운을 달아(80%↑ 노랑, 95%↑ 빨강) 타임아웃 임박을 눈으로 보게 하고, 완료 라인에 provider model과 토큰 수를 붙인다(`… in 18.3s · <model> · 1.2k tok`). 스피너는 stderr 전용·비-TTY/agent no-op이라 머신 출력엔 영향이 없다.

## [0.97.0] - 2026-06-23

### Added

- **`gk ship`가 `pyproject.toml`·`Cargo.toml`·`pubspec.yaml`/`Chart.yaml`·Python `__version__` 모듈의 버전을 네이티브로 bump한다.** 종전엔 `VERSION`·`package.json`·`marketplace.json` 세 포맷만 교체하고 나머지는 조용히 건너뛰었다. 이제 TOML은 테이블 스코프로 다뤄 `[project]`/`[tool.poetry]`(pyproject)·`[package]`(Cargo) 아래의 `version`만 고치고 의존성 핀은 절대 건드리지 않으며, YAML은 top-level `version:`을, Python은 `__version__ = "…"` 대입을 교체한다. `ship.version_files` 미설정 시 자동 감지 목록에도 `pyproject.toml`·`Cargo.toml`·`pubspec.yaml`이 추가된다.

- **`ship.version_files`가 bare 경로 문자열과 `{path, pattern, key}` 매핑을 한 목록에서 섞어 받는다.** 네이티브 핸들러가 없는 포맷까지 커버하기 위해, `pattern`은 `{version}` 자리표시자 하나를 담은 리터럴 템플릿으로 임의 텍스트 파일의 해당 위치만 교체하고(`__version__ = "{version}"` 등), `key`는 YAML의 점 경로(`tool.poetry.version`)를 주석을 보존한 채 고친다. viper 언마샬에 string→struct 디코드 훅을 더해 두 형식이 같은 리스트에 공존한다(기존 duration·slice 훅은 compose로 보존).

- **`gk init`이 감지한 버전 매니페스트로 `ship.version_files`를 미리 채운다.** 프로젝트 루트의 `pyproject.toml`·`Cargo.toml`·`package.json`·`pubspec.yaml`·`VERSION`을 찾아 `.gk.yaml`에 기록하고, 버전이 태그에만 사는 Go 같은 프로젝트는 `ship:` 섹션 없이 둔다. `gk config init` 템플릿에도 주석 처리된 `ship:` 섹션 전체(version_files 두 형식·watch·verify·auto_confirm·wait)를 문서화한다.

### Changed

- **`ship.version_files`에 적힌 파일을 더 이상 조용히 건너뛰지 않는다.** 네이티브 핸들러도 없고 `pattern`/`key`도 없는 항목은 사일런트 no-op 대신 하드 에러로 막는다 — 버전이 그대로인 파일을 안고 릴리스가 태그되는 사고를 차단한다.

## [0.96.0] - 2026-06-23

### Added

- **`gk session audit`가 shell-chain마다 대체 `git-kit batch --plan -` 계획을 합성한다 — `shell-chain` finding의 마지막 PARTIAL 갭을 닫는다.** 종전 audit은 `git … && git … && git …` 체인을 감지해 "batch를 쓰라"고 권하면서도 정작 어떤 batch 계획으로 바꿀지는 보여주지 못해 status가 `partial`이었다. 이제 각 체인을 segment로 쪼개 raw-git segment를 finding이 쓰는 동일 분류기(`isRawContextProbe`/`isRawConflictProbe`/`isRawFullDiff` 등)로 git-kit verb에 매핑하고(연속 중복 step은 하나로 접고, `echo`/`grep`/`cd` 등 git-kit이 실행할 수 없는 segment는 `omitted`로 분리), 그 결과를 evidence에 붙은 복사-실행 가능한 `{"steps":[{"args":[...]}]}` 한 줄로 emit한다 — 사람 출력엔 `batch plan: git-kit batch --plan - <<< '…'` 줄로, `--json`/agent 봉투엔 `findings[].evidence[].plan`으로. status는 `covered`로 올라가고 gap 문구는 사라진다.

- **`gk session audit`가 git-kit 채택률(adoption) 지표를 보고한다 — 지침 회귀를 측정 가능하게 만든다.** finding 목록은 "무엇이 새는가"는 보여줬지만 "얼마나 새는가"는 한눈에 잡히지 않았다. 이제 `usage` 줄 아래 `adoption: git-kit N of M git calls (P%); K raw calls had a git-kit path`를 출력한다 — `Rate`는 `GitKit / (RawGit+GitKit+GKShort)`, `CoveredRawHits`는 이미 git-kit 대체 경로가 있는 raw-git 패턴 적중 수(covered `raw-*` finding count 합, 순수 습관 누수). audit을 주기적으로 다시 돌려 `Rate`가 오르고 `CoveredRawHits`가 줄어드는지로 지침 변경의 효과를 추적한다. `--json`/agent 봉투엔 `adoption` 객체로 노출된다.

- **`gk fleet` — 여러 worktree를 한눈에 보는 라이브 관제 대시보드를 추가한다.** 병렬 작업(특히 worktree마다 AI 에이전트가 도는 상황)을 사람이 감독할 때 "누가 dirty·충돌·behind인지"를 worktree별 status 조회 없이 보여준다. `git worktree list`를 주기 폴링해 branch·ahead/behind·dirty/conflict·current를 색상 테이블로 렌더하고(`q` 종료·`j`/`k` 이동·`r` 새로고침, 기본 2초 간격, `--interval`로 조정), 파생 `status`(clean/dirty/conflict/ahead/behind/diverged)로 한 줄 롤업한다. `--json`(또는 GK_AGENT)에선 같은 데이터를 1회 스냅샷 봉투로 emit해 에이전트·스크립트가 직접 폴링할 수 있다 — 머신 계약이 먼저고 TUI는 그 consumer다. 기존 `gk worktree list` 보강 로직(porcelain 파싱 + ahead/behind + per-path dirty 프로브)을 그대로 재사용한다.

- **`gk commit -i` / `--interactive` — working-tree 파일을 손으로 커밋 단위로 묶는 TUI를 추가한다.** AI 분류(`gk commit`)에 맡기지 않고 사람이 직접 그룹을 정하고 싶을 때, plan JSON을 손으로 쓰는(`gk commit --plan`) 대신 인터랙티브하게 묶는다. 각 라운드에서 남은 파일을 고르고(라이브 선택 프리뷰) Conventional Commit 메시지를 입력하면(commitlint 통과까지 재프롬프트), 빈 선택을 확인해 종료한다. 결과는 `--plan`이 적용하는 것과 동일한 commit plan이라 검증·시크릿 게이트·백업 ref 뒤 적용을 그대로 공유한다(AI 호출 없음). 고르지 않은 파일은 트리에 남는다. non-TTY에선 `gk commit --plan` 사용을 안내하며 거부한다.

## [0.95.1] - 2026-06-23

### Fixed

- **`gk push`의 stale ahead 카운트 교정이 사람 요약뿐 아니라 `--json`/agent 봉투에도 적용된다.** v0.95.0은 push가 보낼 게 없을 때 git의 "Everything up-to-date"를 stale ahead 카운트보다 신뢰하도록 고쳤지만, 그 교정이 사람용 요약 경로에만 들어가고 `--json` 봉투(`pushResult.Ahead`)에는 빠져 있었다 — remote-tracking ref가 stale한 상황(이미 원격에 있는 커밋)에서 사람에겐 "up-to-date", 에이전트에겐 "N개 푸시됨"으로 서로 모순됐다. 봉투는 에이전트가 신뢰하는 권위 경로인데도 정작 고친 버그가 거기 그대로 남아 있던 셈이다. 이제 두 경로가 공통 `reportedPushCount` 헬퍼를 거쳐 git의 no-op 보고를 단일 권위로 삼아 항상 일치한다. 더불어 upstream 없는 새 브랜치의 첫 push는 ahead가 0으로 하드코딩돼 실제로 커밋을 올리는데도 거짓 "이미 up-to-date"로 표시됐는데, 이제 `rev-list --count <branch> --not --remotes=<remote>`로 아직 원격에 없는 커밋 수를 세어 실제 푸시 수를 보고한다.

- **`gk commit`의 ai-commit backup ref가 `gk timemachine list`·doctor에서 실제로 보인다.** v0.95.0이 매 `gk commit`마다 `refs/gk/ai-commit-backup/<branch>/<unix>` 스냅샷을 남기고 문서가 "`gk timemachine list`로 찾으라" 안내했지만, lister(`gitsafe.ListBackups`)의 종류 allow-list에 그 패밀리가 빠져 있어 git `for-each-ref` 단계에서 걸러져 복구 앵커가 전혀 보이지 않았다. 이제 allow-list에 `refs/gk/ai-commit-backup/`를 추가해 `gk timemachine list`·doctor·`gk timemachine show` 컨텍스트 헤더가 모두 노출하며 `--kind ai-commit`로 필터할 수 있다(함께 누락돼 있던 `forget` 종류 표기도 `--kind` 도움말·docs에 보완).

- **backup ref 문서의 부정확한 설명을 바로잡는다.** `gk timemachine show <ref>`를 `git diff <ref>..HEAD`와 등가로 적었으나, 실제로는 rollback 대상 커밋(커밋 전 HEAD) 자체의 부모 대비 diff를 보여줄 뿐 run이 만든 새 커밋이 아니다 — 잘못된 등가 표기를 제거했다. retention 문구의 "30일 내 최근 10개 유지 … 절대 누적되지 않음"도 실제 union 정책(30일이 지났고 **그리고** 최신 10개 밖일 때만 prune, 최근 스냅샷은 항상 보존 — 커밋 폭주 시 만료 전까지 커밋당 한 개씩 남을 수 있음)에 맞게 정정했다.

### Changed

- **`land.promote`의 `GK_LAND_PROMOTE` 해소에서 잉여 `BindEnv`를 제거한다(동작·우선순위 불변).** v0.95.0이 추가한 `SetDefault`만으로 viper의 `AutomaticEnv` + `.`→`_` replacer가 `GK_LAND_PROMOTE`를 이미 해소하므로(`GK_SHIP_WAIT`와 동일 경로), 중복 `BindEnv`와 사실과 반대로 적혀 있던 "parity with ship.*" 주석을 제거했다 — 환경변수 해소와 flag·config·env 우선순위는 그대로다.

## [0.95.0] - 2026-06-22

### Added

- **`land.promote`를 `GK_LAND_PROMOTE` 환경 변수로도 설정한다 — `ship.*`·`output.*`와 env parity를 맞춘다.** `land.promote`는 `.gk.yaml`·git config로만 켤 수 있어, config 파일 없이 도는 CI·스크립트에서는 promote 기본값을 줄 방법이 없었다(viper `AutomaticEnv`가 등록되지 않은 nested 키를 집지 않아 `ship.auto_confirm` 등과 비대칭이었다). 이제 `land.promote`에 `SetDefault` + `BindEnv("GK_LAND_PROMOTE")`를 달아 `GK_LAND_PROMOTE=parent`(또는 브랜치명)로 promote 타깃을 환경에서 지정할 수 있다. 값 의미는 config와 동일하다 — `parent`는 gk-parent 한 단계(없으면 base), 브랜치명은 거기까지 부모 체인 walk이며, base는 그 브랜치의 실제 이름으로 적는다(`base`라는 단어는 `--to` 플래그 전용).

- **agents 계약 v18 — `GK_AGENT=1`을 매 호출 prefix로 안내하고, 3턴 Quick start와 `--to` 3모드를 명시한다.** 기존 계약은 "Set `export GK_AGENT=1` once"라고 적었는데, 에이전트의 툴 호출은 셸 환경이 호출 간 유지되지 않아 한 번 export해도 다음 호출에서 사라져 envelope 대신 산문이 나오고 "parse prose 금지" 원칙이 조용히 깨졌다. 이제 "매 에이전트 툴 호출을 `GK_AGENT=1 git-kit …`로 prefix하라(사람은 인터랙티브 셸에서 한 번 `export`로 충분)"로 바꿔 함정을 없앤다. 더불어 도입부에 "대부분의 세션은 3턴 — `git-kit context`(오리엔트) → 작업 → `git-kit land`(commit+pull+push), 릴리스는 `ship -y`"라는 Quick start를 넣고, `--to parent|base|<branch>`의 세 모드(parent=gk-parent 한 단계+base fallback, base=곧장 base, `<branch>`=부모 체인 hop-walk)와 `land.promote`/`GK_LAND_PROMOTE` 기본값 연결을 명확히 했다.

### Fixed

- **`gk commit`의 ai-commit backup ref가 무한 누적되지 않도록 retention을 건다(브랜치별 최근 10개·30일).** 매 `gk commit`은 커밋 *전* HEAD를 가리키는 `refs/gk/ai-commit-backup/<branch>/<unix>` 스냅샷을 남기는데, 이 패밀리만 정리 경로가 없어(`git.PruneBackups`는 `refs/gk/backup/*`만, `BranchFF`의 prune은 자기 종류만 본다) clone 수명 동안 ref가 끝없이 쌓였다(실측 한 저장소에 ~73개). 이제 `EnsureBackupRef`가 ref를 만든 뒤 BranchFF와 같은 정책으로 정리한다 — 브랜치별 최근 10개와 30일 이내는 보존하고 나머지를 best-effort로 prune한다(방금 만든 ref는 최신이라 항상 남는다). 더불어 backup ref가 단일 스냅샷임을 문서화해 커밋 결과는 `git diff <ref>..HEAD`로 보도록 안내한다.

- **`gk push`가 동기화된 상태에서 git 영어 줄과 gk 현지화 요약을 이중으로 내지 않고, stale한 ahead 카운트보다 git의 no-op 보고를 신뢰한다.** push가 보낼 게 없을 때 git은(guardEnv의 `LC_ALL=C`로 항상 영어) "Everything up-to-date"를 내는데, gk가 그 위에 현지화 요약을 또 얹어 같은 사실이 두 언어로 중복됐다 — 이제 요약이 그 사실을 전할 때는 git 줄을 억제해 한 번만 보인다. 또한 ahead 카운트는 로컬 remote-tracking ref 기준이라 stale하면(이미 원격에 있는 커밋) 실제론 no-op인데 "N개 푸시됨"이라는 거짓 요약이 날 수 있었다 — 이제 git이 "up-to-date"를 보고하면 그것을 권위로 삼아 요약도 up-to-date로 맞춘다.

## [0.94.0] - 2026-06-22

### Added

- **internal:** add conflict context section and stash-apply detection

### Changed

- **internal:** enhance diff and init features with agent support

## [0.93.0] - 2026-06-21

### Added

- **`gk follow <branch>` — 원격 브랜치를 추종하며 변경될 때마다 로컬을 미러하고 훅을 한 번 돌리는 포그라운드 워처(인프라 0의 "git-sync + watchexec").** ArgoCD/CI 없이 개발 박스·에이전트 샌드박스·단일 컨테이너를 원격에 자동 추종시키고 싶을 때, `git ls-remote`로 원격 SHA를 싸게 폴링하다 SHA가 움직이면 fetch 후 `git reset --hard`로 로컬 체크아웃을 원격 tip에 맞추고(GitOps 미러) 훅 명령을 한 번 실행한다. 파괴적 reset은 git-kit의 안전 wedge로 감싼다 — reset **전에** 항상 backup ref(`refs/gk/follow-backup/<branch>/<unix>`)를 남겨 `git reset --hard <backup-ref>`로 복구할 수 있고, 작업 트리에 미커밋 변경이 있으면(사람의 실수일 가능성) reset을 거부한다(`--discard-dirty`로 명시 우회). 훅은 루프 안에서 동기로 돌아 실행이 겹치지 않으며, 0이 아닌 종료 코드는 폴링 간격을 지수 backoff(interval‥10×)시켜 깨진 커밋이 thrash하지 않게 한다. 데몬 매니저는 내장하지 않는다 — SIGINT/SIGTERM에 깨끗이 멈추는(exit 0) 포그라운드 프로세스로, systemd·docker `--restart`·k8s가 supervise한다(루트 `Dockerfile` 동봉). `GK_AGENT`에선 사이클마다 결과 envelope를 낸다. 플래그: `--remote`(기본 origin)·`--interval`(기본 30s, 초 또는 duration)·`--run "<sh -c>"`(또는 후행 `-- <cmd>...`가 우선)·`--once`·`--discard-dirty`. 이름은 의도적으로 `gk watch`가 아니다 — `gk status --watch`가 정반대(로컬 파일 변경 피드) 의미로 그 이름을 이미 쓴다.

## [0.92.0] - 2026-06-20

### Changed

- **`gk ship`·`gk merge --into`(=`gk land --to`/`gk promote`)가 브랜치 ref를 옮길 때 공유 안전 primitive(`gitsafe.BranchFF`)를 쓴다 — CAS + 이동 전 backup + worktree 가드.** ship의 base fast-forward는 `branch -f`로 CAS 없이 ref를 옮겨, 병렬 worktree가 동시에 base를 건드리면 조용히 덮어쓸 위험이 있었다. `merge --into`(land --to/promote가 호출)는 머지 커밋 전에 backup ref를 안 만들어, 잘못된 머지를 되돌릴 gk 경로가 없었다(`gk reset --hard` 수동 의존). 이제 두 경로 모두 `BranchFF`로 통일한다: 이동 전 항상 `refs/gk/<kind>-backup/<branch>/<unix>`를 남기고(`gk timemachine`으로 복구 가능), oldSHA compare-and-swap로만 옮기며(동시 변경 시 조용한 덮어쓰기 대신 실패), 다른 worktree에 체크아웃된 브랜치는 거부한다. ship의 차단은 `state:"blocked"`(code `base-ff-blocked`)로 보고해 diverged-base 신호와 일관된다. `BranchFF`는 자기 종류(`<kind>-backup`)의 오래된 backup을 자동 정리(최근 10개/30일 보존)해 매 마무리마다 ref가 무한 누적되는 것을 막는다.

- **`gk land --to <branch>`가 임의 브랜치까지 부모 체인을 단계별로 통합한다 — `--to`가 deprecated `--promote`를 완전히 대체.** 지금까지 `--to`는 `parent`·`base`만 받아, 다단계 체인 워크는 deprecated `--promote=<branch>`로만 가능했다(후속 플래그가 별칭보다 표현력이 낮은 역전). 이제 `--to <branch>`는 `--promote=<branch>`와 동일하게 부모 스택을 hop by hop 올린다(체인 밖 타깃은 거부, `gk promote <branch>`와 같은 머신). 더불어 실패·중단 시 재실행 안내(resume)가 더 이상 deprecated `--promote`를 출력하지 않고 `--to` 철자로 안내한다 — bare `--promote`→`--to parent`, `--promote=<branch>`→`--to <branch>`.

- **`gk commit`이 LLM에 보내는 diff 페이로드를 줄여 토큰·비용을 낮춘다 — 큰 파일은 심볼 digest로 접고, compose 컨텍스트를 `-U1`로 줄이며, CLI provider의 diff 이중 전송을 없앤다.** 커밋 메시지 생성은 그룹별 diff를 LLM에 보내는데, 대형 파일·과한 컨텍스트·provider 이중 전송이 입력 토큰을 불필요하게 키웠다. 네 가지를 적용한다: (1) 파일 12KB(`DefaultComposePerFileDiffCap`)/그룹 32KB를 넘는 파일은 raw hunk 대신 한 줄 **digest**(바뀐 함수 심볼·±줄·hunk 수)로 접는다 — 실측 40.8KB 2-파일 커밋에서 ~3,900→~130 입력 토큰(96.7%↓)이고 수정 파일의 심볼은 보존된다. 순수-add 신규 파일은 hunk에 함수 컨텍스트가 없어 added 라인의 top-level 선언명을 추출해 심볼을 복구한다(무-오탐 우선). (2) compose diff를 git 기본 `-U3` 대신 **`-U1`**로 떠 정상 커밋의 diff 본문을 실측 ~15% 줄인다(가감 줄 수는 불변이고, 미리보기 stat 패스는 심볼 컬럼 보존을 위해 `-U3`를 유지). (3) `kiro`·`gemini`·`qwen`이 diff를 프롬프트와 stdin 양쪽으로 **이중 전송**하던 것을 stdin을 비워 끊는다 — diff는 이미 프롬프트에 인라인돼 있어 CLI provider 입력이 ~50% 줄고 내용은 동일하다(무손실). (4) 변경 전체가 단일 확정-종류 그룹(test/docs/ci/build)이면 classify LLM 왕복을 건너뛴다 — 혼합·`chore` 변경은 그대로 LLM이 분리하고, `scope_required`에선 비활성이다.

- **`gk pull`이 base 브랜치의 ahead-only와 진짜 diverged를 구분해 알맞은 remedy를 안내한다.** 기존엔 로컬 base가 원격보다 앞서기만 한 경우(미푸시 커밋만)와 양쪽에 커밋이 갈라진 경우를 같은 신호로 묶어, ahead-only인데도 pull을 권하는 어긋난 안내가 나올 수 있었다. 이제 `countRevs`/`countAheadBehind`로 둘을 가려 ahead-only면 push를, 진짜 diverged면 pull을 제안한다(i18n 메시지·테스트도 구분에 맞춰 갱신).

## [0.91.0] - 2026-06-16

### Added

- **`gk land --to parent|base` — 마무리를 한 단계 통합까지 한 번에 끝내는 단일 wrap-up 동사.** 기존 `gk land`는 commit → `pull --with-base` → push로 끝났고, 푸시 후 상위 브랜치로 머지하려면 의미가 다른 `--promote` 플래그를 따로 써야 했다. 이제 `--to parent`는 현재 브랜치를 부모(`branch.<name>.gk-parent`, 없으면 설정된 base)로 **한 단계** forward-merge하고, `--to base`는 곧장 base로 한 번에 머지한다 — 같은 FF-only promote 머신(`gk merge --into <target>` + `gk push --from <target>`)을 재사용한다. 스택의 중간 브랜치까지 차례로 올리는 다단계 워크는 그대로 `gk promote <branch>`다. `--no-push`는 실행을 로컬에 묶는다: push와 통합 push를 모두 건너뛰고 commit + pull + 로컬 머지만 수행한다(나중에 통합 브랜치에서 publish하는 흐름의 접힌 형태). bare `gk land`는 불변이다 — `--to`를 주지 않으면 base·parent를 건드리지 않는다(위험한 기본값 없음). `--promote`는 `--to`의 deprecated 별칭으로 한 릴리스 동안 유지되며(사용 시 soft stderr 힌트), 기존 흐름과 `land.promote` 설정은 그대로 동작한다. agents 계약 v17.

### Changed

- **에이전트 envelope가 이진 `{ok}`에서 명시적 상태 enum `state: ok|paused|blocked|error`로 바뀐다.** 기존 envelope은 성공/실패만 구분해, 충돌로 *멈춘* 상태("이어서 해줘")와 진짜 실패를 종료 코드 없이는 구분할 수 없었다. 이제 `state`가 1차 분기 키다: pull/merge/rebase 충돌, 부분 resolve, 다시 멈춘 continue 같은 멈춤 결과는 `agentStater` 인터페이스를 통해 `state:"paused"`로 보고되어, 에이전트가 exit code를 들여다보지 않고도 "resume me"와 "done"을 구분한다. `ok`는 파생 별칭(`ok == state=="ok"`)으로 남아 기존 `ok`-분기 소비자는 깨지지 않는다. agents 계약 v15. (`blocked`는 아래 base-FF 통합을 위해 예약됐다 — roadmap RFC #2.)

- **diverged base는 이제 `state:"blocked"` + 안정 코드 `base-diverged`로 보고되고, remedy는 `gk sync`다 — ship/pull의 신호를 통일.** non-base 브랜치(예: develop)에서 `gk ship`은 base(main)를 fast-forward한 뒤 태그하는데, 히스토리가 갈라지면 멈춰야 한다. 이전엔 이게 평범한 `error`였고 계약 텍스트는 잘못된 remedy(`pull --with-base`)를 안내했다 — `pull --with-base`는 로컬 base를 *원격에서* 갱신하는 반대 방향이라 no-op 재시도 루프를 만들었다. 이제 "아무것도 바꾸지 않았지만 먼저 해소해야 하는 선행조건"을 위한 `blocked` 상태를 `WithBlocked(err, code, hint, remedies...)`로 production에 들였고(hintError에 state+code 필드, `FormatErrorJSON`이 `state:"blocked"`·`ok:false`를 존중, localized 메시지도 안정 코드로 매핑), ship의 diverged-base 하드스톱을 여기에 연결했다. remedy는 `gk sync`(브랜치를 로컬 base 위로 rebase — ship의 게이트가 로컬 `isAncestor(base, branch)`라 이게 실제로 게이트를 해소한다)로 못 박았다. `pull --with-base`의 base FF는 거기선 선택적이라 best-effort soft-skip을 유지한다(보고 동등성이지 동작 동등성이 아님 — council 합의). agents 계약 v16.

- **`gk agents check/install`가 `GK_AGENT=1`에서 Codex가 바로 분기할 수 있는 단일 JSON envelope를 낸다.** `check`는 파일별 `scope`·`state`·`reason`·버전과 `drift`/`absent` 집계를 결과에 담고, 명시 타깃(`--global`/`--file`)이 빠져 있으면 별도 에러 JSON을 또 쓰지 않고 `state:"blocked"` + `needs_install` + `install_commands`로 보고한다. `install`도 타깃별 `action`(`created`/`updated`/`unchanged`)을 결과로 낸다. 사람용 출력은 그대로 유지된다.

### Fixed

- **`gk pull --with-base`가 narrow/single-branch fetch 설정에서도 첫 실행에 base remote-tracking ref를 갱신한다.** 기존 base fetch는 `git fetch origin main` 형태라 repo의 `remote.origin.fetch`가 `develop`만 매핑하는 경우 `FETCH_HEAD`만 갱신되고 `origin/main`은 stale하게 남을 수 있었다. 이제 `+refs/heads/<base>:refs/remotes/<remote>/<base>` refspec으로 명시 갱신해 첫 `gk pull --with-base`에서 바로 local base를 fast-forward한다.

## [0.90.0] - 2026-06-16

### Added

- **`gk agents`가 global 스코프를 다룬다 — `--global`로 `~/.claude/CLAUDE.md`·`~/.codex/AGENTS.md`에 설치하고, `check`는 local·global 상태를 한 번에 보고한다.** 기존 `gk agents install`/`check`는 repo 루트의 `CLAUDE.md`/`AGENTS.md`만 봤다. 이제 `gk agents install --global`은 에이전트별 전역 지시 파일에 계약 블록을 심는다(부모 디렉토리는 없으면 자동으로 만든다). 그러면 모든 프로젝트가 gk 사용 규약을 상속한다. 경로는 `$CLAUDE_CONFIG_DIR`(기본 `~/.claude`)와 `$CODEX_HOME`(기본 `~/.codex`)을 따른다. `gk agents check`는 인자 없이 **local(저장소 안일 때)과 global 양쪽**을 스코프별로 묶어 각 파일의 설치 상태와 버전을 출력한다. 설치돼 있지만 구버전인 drift(예: 전역에 남은 v11 블록)는 non-zero exit과 `gk agents install --global` 힌트로 잡고, 아직 설치 안 된 스코프는 정보성으로만 표시해 기본 뷰를 실패시키지 않는다(`--global`로 명시해서 타게팅하면 미설치도 실패한다). repo 밖에서 `gk agents install`은 `--global`이나 `--file`을 안내하는 에러로 끝난다.

### Changed

- **`gk status --watch` 헤더가 HEAD 커밋의 나이를 함께 보여준다.** 라이브 피드 위 컴팩트 헤더 둘째 줄은 마지막 커밋의 짧은 해시와 제목만 보여줘서, 그게 언제 커밋된 건지는 알 수 없었다. 이제 해시와 제목 사이에 나이 칩(`12m`·`1h` 같은 `formatAge` 표기)을 끼운다. 1분이 안 된 커밋은 `now`로 적어, watch 중에 커밋이 들어오면 바로 `now`로 떴다가 다음 refresh마다 `1m`, `2m`로 올라간다. 값은 이미 `headCommitInfo`가 계산하고도 버리던 것이라 추가 git 호출은 없다.

## [0.89.0] - 2026-06-16

### Added

- **`gk log`가 base 통합 경계를 한 줄 divider로 그린다 — 어디까지가 아직 base에 안 올라간 작업인지 한눈에.** `develop`처럼 base(`main`) 위에서 일하면 로컬 브랜치가 base보다 앞서는데, `gk log`만 봐서는 어느 커밋까지가 미머지인지 알 수 없었다(`gk pull`이 "Already up to date"라고 해도 브랜치 간 해시는 다르니 "동기화된 게 맞나" 하는 혼란이 반복됐다). 이제 base에 도달하는 첫 커밋 바로 위에 `──┤ ↑ N unmerged → main ├──` 경계선을 그린다. `--safety`의 push boundary와 같은 모양이고, 색은 `○` 마커와 맞춘 cyan이다. 커밋마다 `○`를 찍는 `--vis merged` 마커와 달리 divider는 한 줄이라 노이즈 없이 **기본 노출**된다. 현재 브랜치가 base와 다를 때만 그려지고, base 위에서는 모든 커밋이 이미 머지된 상태라 자동 생략되므로 추가 `rev-list` 비용이 없다. push boundary와 같은 행에 겹치면 `──┤ ↑ N unpushed · unmerged → main ├──` 한 줄로 합치는데, unpushed가 더 급하니 색은 yellow다. flat과 `--graph` 양쪽 렌더 경로가 같은 배치 로직(`boundaryLines`)을 공유한다.

### Changed

- **`gk commit`이 커밋 메시지 작성을 병렬화한다.** 변경이 여러 커밋 그룹으로 나뉠 때 각 그룹의 메시지를 AI로 동시에 생성해 `gk commit -f`의 대기 시간을 줄였다.

- **`gk commit`의 계획 미리보기가 커밋별 파일 stats를 함께 보여준다.** 큐레이션 멀티커밋 계획(`--plan-template`/preview)을 검토할 때 각 커밋에 묶인 파일 수와 변경 규모를 미리 확인할 수 있고, 출력 들여쓰기·간격도 다듬었다.

## [0.88.1] - 2026-06-15

### Added

- **`gk doctor`가 손상된 commit-graph 캐시를 감지·복구한다 + 재발 방지 하드닝.** git의 commit-graph 캐시(`.git/objects/info/commit-graph(s)`)가 객체 저장소와 desync되면 `gk sync`/`gk pull`이 rebase 도중 `fatal: invalid commit position. commit-graph is likely corrupt`로 멈춘다(인터럽트된 쓰기, 또는 한 repo에 여러 git 프로세스가 동시 접근 — 병렬 에이전트/워크트리 환경에서 흔함). 이제 `gk doctor`에 `repo: commit-graph` 검사가 추가되어 `git commit-graph verify`로 손상을 FAIL로 표시하고(human·`--json` 양쪽, fix 힌트 포함), `gk doctor --fix`는 두 가지를 제안한다 — **repair**(캐시 삭제 후 `git commit-graph write --reachable`로 재생성)와 **repair + harden**(삭제 + `gc.writeCommitGraph`/`fetch.writeCommitGraph`/`core.commitGraph`를 `--local false`로 꺼 재발 차단). 캐시는 객체 저장소에서 재생성되는 순수 성능 최적화라 어느 쪽도 커밋을 잃지 않는다.

- **그 손상 에러가 어느 명령에서 터지든 `gk doctor --fix`로 안내한다.** `invalid commit position` / `commit-graph is likely corrupt` 문구를 에러 체인 단일 지점에서 감지해(not-a-repo 처리와 같은 방식, git 원문 메시지는 보존) hint와 machine-executable remedy(`gk doctor --fix`, safety `safe`)를 입힌다. agent envelope에는 안정 코드 `commit-graph-corrupt`와 함께 노출되어(errcode 어휘는 append-only), 사람·에이전트 양쪽이 동일한 해결책을 받는다.

### Fixed

- **`gk commit`이 gitignored 디렉토리 안의 tracked 파일을 처리하도록 staging을 두 단계로 분리.** 기존엔 `git add -A` 한 번으로 처리해, ignore된 디렉토리 안에 이미 추적 중인 파일이 있으면 add가 실패했다. 이제 tracked 파일은 `git add -u`(ignore 규칙 무시), 신규 파일은 `git add -A`(ignore 규칙 준수)로 나눠 stage한다 — ignore 디렉토리 안의 추적 파일도 정상 커밋된다.

- **`gk ship` preflight가 `GK_AGENT`를 자식 스텝에 흘리지 않는다 — `export GK_AGENT=1` 환경에서 gk 자기 릴리스가 깨지던 문제.** `GK_AGENT=1`은 gk *자신*의 출력을 JSON envelope으로 바꾸는 스위치다. preflight 스텝(`go test`/`golangci-lint` 등)은 자식 프로세스인데 이 env를 그대로 상속해, gk가 자기 자신을 dogfooding할 때(`gk ship`의 preflight가 gk의 `go test ./...`를 띄울 때) 테스트 안의 gk가 envelope으로 출력 → bare 출력을 가정한 단언 수십 건이 이중 래핑으로 깨졌다(다른 프로젝트는 테스트가 `GK_AGENT`를 안 읽어 무관). 이제 preflight는 자식 스텝 env에서 `GK_AGENT`를 제거하고(스텝 결과는 stdout이 아니라 exit code로만 읽으므로 계약 불변), gk 자체 테스트 스위트도 ambient `GK_AGENT`에 무관하게 결정적이 되도록 baseline을 고정했다. 계약서의 "`export GK_AGENT=1` once"와 "ship works under GK_AGENT" 약속이 gk 자기 릴리스에서도 참이 된다.

## [0.88.0] - 2026-06-15

### Added

- **`gk ship --preflight` — 릴리스 없이 preflight만 돌려 미리 검증.** 에이전트/사람이 `ship -y`로 커밋·태그·푸시에 들어가기 *전에* 설정된 preflight(lint/test/goreleaser 등)를 싸게 돌려본다. 릴리스 plan을 만들지 않으므로 **dirty 트리에서도 동작**하고 절대 태그·푸시하지 않는다. 파이프라인의 preflight와 달리 **fail-fast가 아니라 모든 스텝을 돌려** 한 번에 모든 문제를 보여주고, 실패 시 비정상 종료한다(`gk ship --preflight && gk ship -y`로 게이트 가능). `--json`/`GK_AGENT`은 `{result, steps:[{name,command,ok}], failed_step}`(exit 0 — `result` 필드로 분기). "gofmt 위반이 릴리스 도중 preflight를 깨뜨려 수정 커밋을 강요하던" 반복 마찰의 정면 해결책 — agents 규약 v14의 Release 항목이 이걸 `-y` 전에 쓰라고 안내한다.

- **`gofmt` preflight builtin — ship이 포맷 위반을 golangci-lint보다 먼저 잡는다.** preflight 스텝 `command: gofmt`(commit-lint/branch-check/no-conflict와 같은 내장)는 repo의 tracked·비생성 `.go`가 gofmt-clean인지 검사해 위반 시 파일명과 함께 실패한다 — 즉시 끝나므로 느린 lint 전에 fail-fast. Go 모듈이 아니거나 gofmt가 없으면 조용히 통과. gk 자신의 `.gk.yaml` preflight 첫 스텝으로 추가해 dogfood한다. v0.85.0의 commit-time gofmt advisory와 짝을 이뤄 "포맷 위반이 릴리스 도중 preflight를 깨뜨리던" 마찰을 양쪽에서 막는다.

### Changed

- **agents 규약 블록 v14 — Release 항목을 에이전트 실전형으로 재작성하고 `--preflight` 안내 추가.** 얇던 한 줄(`ship --dry-run` / `ship -y`)을, 에이전트가 실제로 막히던 지점을 못 박은 안내로 교체했다: `git-kit ship --dry-run --json`으로 plan(추론 버전·CHANGELOG 초안·preflight/watch/verify 단계·`merge_to_base`)을 먼저 읽고, `git-kit ship -y`는 **GK_AGENT 아래에서도 동작**(진행은 stderr, stdout엔 결과 envelope `{tag,branch,base,merged_to_base,pushed,shipped_on}` — `env -u GK_AGENT` 우회 불필요)하며, preflight가 릴리스를 게이트하니 `gofmt`/테스트를 먼저 통과시키고(`git-kit commit`의 gofmt 경고), non-base 브랜치는 base를 FF 후 태그(분기 시 `git-kit pull --with-base`), `--wait=false`/`ship.auto_confirm` config, 미출하 확인은 `git-kit context --include=release`. 추가로 v14는 "`-y` 전에 `git-kit ship --preflight`로 검증"을 명시해 위 `gk ship --preflight` 기능을 안내한다. `gk agents install`로 CLAUDE.md/AGENTS.md가 v14로 갱신된다. release 스킬 Phase 4에도 `ship -y`가 GK_AGENT 세션에서 그대로 동작함을 명시.

- **`gk status --watch`가 라이브 체인지 피드로 재편 — "풀 status 2초 재렌더" 대신 "지금 뭘 편집 중인가".** 기존 `--watch`는 전체 status 블록을 2초마다 통째로 다시 그렸는데, 세션 중 거의 안 변하는 블록(DIVERGENCE·ACTIVITY·NEXT)까지 매번 재렌더하는 비용이 컸고 정작 라이브로 의미 있는 "변하는 파일"엔 시간축이 없었다. 이제 `--watch`는 **변화의 타임라인**이다: 작업 트리를 스냅샷해 직전과 비교하고 **new / re-touched / cleared** 이벤트를 쌓는다(글리프 `+`new `~`mod `−`del `→`rename `⚔`conflict `✓`cleared + `+N −M` stat + 1/100초 정밀 시각 `14:25:18.11`로 실시간 감). 화면은 split — 상단에 압축 status 헤더(repo · branch ⇄ upstream ↑↓ + HEAD 짧은해시·제목 + 변경 파일수·총±)가 고정되고 하단 `─── live changes ───` 아래 피드가 남은 높이를 채우며 스크롤한다(헤더 값은 매 렌더가 아니라 refresh 때만 가져와 렌더당 git 호출 0). 구분선 우측에는 **매초 똑딱이는 라이브 시계 `● 14:25:18`** — 파일 변화가 없어도 UI가 살아있음을 보여준다(render-only 1초 틱, git 호출 0). **`[s]`로 풀 status 대시보드**(기존 watch의 트리/DIVERGENCE/ACTIVITY)를 그 자리에 띄웠다 끌 수 있다. 트리거는 **fsnotify가 1차**(파일 변경 순간 ~200ms debounce, idle 비용 ≈ 0)이고 12s heartbeat 폴이 안전망 — fsnotify 미가용(미지원 플랫폼·디렉토리 수가 descriptor 예산 초과·설정 실패)은 `--watch-interval` **폴링으로 자동 폴백**한다. 재귀 감시는 `.gitignore` 디렉토리(node_modules 등)·`.git`을 제외하고 런타임에 새로 생긴 디렉토리도 따라붙는다. 스냅샷은 `git status --porcelain -z`/`diff --numstat -z`를 모두 `--no-optional-locks`로 호출해 agent의 `git add`와 .git/index.lock 경합을 피한다(폴링 폴백 시 틱 사이 중간 편집은 net만 보이는 게 한계). 비-TTY(파이프/캡처)는 `tail -f`식 append-only 스트림(상위 도구가 소비 가능). 한동안 `--watch-files`로 시험하던 이 동작을 `--watch`로 합치고 별도 플래그는 제거했다.

### Fixed

- **`gk status --watch` 체인지 피드 정확성 4건 (Codex 리뷰).** (1) `git status` 실패를 빈 스냅샷으로 삼켜 깨진 repo/`--repo` 비-repo에서 "working tree clean"을 무한 표시하던 문제 → 진입 시 worktree root를 한 번 해석해 실패면 명확히 에러(`not a git repository`)로 중단. (2) 이미 dirty인 파일을 ±수 변화 없이 재저장(동수 줄 교체 등)하면 `re-touched`가 드롭되던 문제 → `fileSig`에 mtime을 포함해 모든 재저장을 잡는다. (3) watch 중 새로 생긴 ignored 디렉토리(`npm install`의 node_modules 등)가 startup 스냅샷에 없어 감시에 붙어 descriptor 예산을 소진하던 문제 → 새 디렉토리 Add 전 `git check-ignore`로 재확인(미감시 디렉토리의 자식은 이벤트가 안 와 신규 top 디렉토리당 1회로 한정). (4) staged-add(`A `)가 `+` 대신 노란 `~`로 표시되던 문제 → `added`도 `+` 글리프로.

- **ship의 `--json`+라이브-실행 거부 에러에 안정 코드 부여.** `gk ship -y --json`(또는 명시 `--json`)이 거부될 때 agent envelope의 `error.code`가 `unknown`이었다 — agents 계약은 "code로 분기"를 약속하는데 분기할 수 없었다. 이제 `json-needs-dry-run` 안정 코드를 반환한다(errcode 어휘는 append-only).

- **`gk status --watch`를 빠져나오면 이후 셸 글씨가 밀리던(터미널 깨짐) 문제.** lipgloss 기본 렌더러는 첫 스타일 렌더 때 터미널에 OSC 11(배경색)+DSR 질의를 lazily 보내는데, 이게 bubbletea 세션 *중*에 일어나면 bubbletea의 stdin 리더와 응답을 두고 경합해 미소비 응답 바이트가 종료 후 셸 입력으로 새어 프롬프트가 어긋났다. 이제 bubbletea가 stdin을 잡기 **전에** `lipgloss.ColorProfile()`/`HasDarkBackground()`로 감지를 강제해(응답을 cooked 모드에서 깨끗이 소비) 세션 중엔 캐시만 쓰고 질의하지 않는다 — PTY 검증: OSC 11 질의 1회, alt-screen 진입 전, 세션 중 재질의 없음.

- **`GK_AGENT=1 gk ship -y`가 "requires --dry-run"으로 거부되던 문제.** agent 모드는 `--json`을 *암시*하는데, ship의 `--json`은 릴리스 *계획* 출력 계약이라 `--dry-run`과만 짝지어야 해서, 에이전트가 자연스럽게 친 `GK_AGENT=1 gk ship -y`가 에러로 막혔다(release 스킬도 `env -u GK_AGENT`로 우회 중이었다). 이제 **암시된** `--json`(명령줄에 `--json`을 타이핑하지 않음, `Changed("json")==false`)으로 라이브 실행에 들어오면 사람용 진행 출력을 stderr로 흘리고 **끝에 결과 envelope를 stdout**으로 내보낸다(`{tag,branch,base,merged_to_base,pushed,shipped_on}`) — stdout은 깨끗한 JSON 한 덩어리로 유지된다. **명시적** `--json`(`gk ship -y --json`)은 계획 문서를 요청한 것이므로 종전대로 거부한다(스트리밍 실행은 단일 계획 JSON을 만들 수 없음).

## [0.87.0] - 2026-06-15

### Added

- **`gk worktree run <branch> -- <command>` — 격리된 병렬 작업의 단발 CLI.** `<branch>`용 worktree를 만들거나(이미 그 브랜치를 체크아웃한 worktree가 있으면 재사용) 그 안에서 명령을 실행하고(작업 디렉토리 = worktree), 명령의 exit code를 그대로 전파한다 — 새 브랜치는 HEAD에서 잘라 managed-base 레이아웃에 두고 gk-parent를 기록하며 `worktree.init`(link/copy/run)을 적용한다. `--cleanup`은 명령이 성공(exit 0)하면 worktree를 회수하고, 이 호출이 브랜치까지 만든 경우 브랜치도 삭제한다 — 실패한 명령은 검사할 수 있게 worktree를 그대로 남긴다. `--` 뒤는 셸을 거치지 않고 직접 실행하므로 연산자가 필요하면 `sh -c '...'`로 감싼다(`gk worktree run feat/api --cleanup -- sh -c 'npm ci && npm test'`). `--from <ref>`(새 브랜치 베이스, 기본 HEAD), `--init`/`--no-init`(부트스트랩 강제/생략). 결과는 `{path,branch,created,command,exit_code,removed}`로 보고한다(`--json`/`GK_AGENT`). Workflow의 worktree-격리 패턴을 명령 한 줄로 쓰는 형태다.

- **per-worktree 상태 — "어느 worktree에 미완 작업이 있나"를 한 호출로.** `gk worktree list --json`과 `gk context`가 worktree별 branch·ahead/behind·parent·lock·dirty(staged/unstaged/untracked) 신호를 함께 싣는다 — 경로마다 따로 `git status`를 돌리지 않고 한 번에 답한다.

- **`gk batch`의 per-step worktree 타게팅.** plan의 각 step에 `"worktree"` 필드(브랜치 이름 또는 절대 경로)를 주면 그 step을 해당 worktree에서 실행한다 — 한 트랜잭션이 여러 worktree를 가로지른다. 브랜치 이름은 그 위에 체크아웃된 worktree로, 경로는 등록된 worktree일 때만 해석되며, 해석 실패는 그 step의 `on_failure` 정책을 따르는 실패로 처리된다.

### Changed

- **agents 규약 블록 v12 — `worktree run` 격리 태스크 안내 추가.** `gk agents` 계약 블록에 **Isolated worktree task** 항목을 신설했다: `git-kit worktree run <branch> -- <command>`(브랜치용 worktree 생성/재사용 → 그 안에서 명령 실행 → 명령의 exit code로 종료, `--cleanup`은 성공 시 worktree 회수+생성한 브랜치 삭제, `--from`/`--init`/`--no-init`)와, "어느 worktree에 미완 작업이 있나"를 경로별 프로브 없이 한 호출로 답하는 `git-kit worktree list --json`(worktree별 ahead/behind·parent·lock·dirty). `gk agents install`로 CLAUDE.md/AGENTS.md 블록이 v12로 갱신된다.

- **`gk st` rich BRANCH 섹션이 HEAD 커밋을 두 줄로 — 전체 해시 + 커밋 제목.** 기존엔 정체성 줄 끝에 `· last commit 7h 2f6e7520`처럼 짧은 SHA만 붙어 무슨 커밋인지 알 수 없었다. 이제 1줄은 브랜치 정체성 + `· 7h ago`(상대 시각)로 끝나고, 2줄에 **전체 40자 해시**(복붙 가능, git-log 관례대로 노란색)와 **커밋 제목(subject)**이 내려온다. 제목은 터미널 폭(3칸 indent + 40자 해시 + 2칸 gap 차감)에 맞춰 `runewidth`로 잘려 줄바꿈을 막고, non-TTY(파이프/캡처)에선 전체를 그대로 출력한다. `--vis staleness` 레이어에 속하므로 staleness를 끄면 함께 사라진다.

### Fixed

- **`gk worktree add --dry-run`이 실제로 worktree를 만들던 버그.** `--dry-run`이 무시돼 계획만 보려 해도 worktree가 생성됐다. 이제 `--dry-run`은 아무것도 만들지 않고 계획만 내며, agent envelope/`--json` 결과 `{path,branch,parent,created,init}`로 보고한다(기존엔 사람용 성공 줄뿐).

- **`gk switch` 피커에서 `d`/`D`로 워크트리 브랜치를 지우면 "delete failed"로 끝나던 버그.** 다른 워크트리에 체크아웃된 브랜치(피커의 WORKTREE 컬럼에 표시되는 행)에 커서를 두고 `d`를 누르면 `git branch -d`가 실행됐는데, git은 워크트리가 점유한 브랜치 삭제를 거부한다(`cannot delete branch 'x' used by worktree at ...`) — 사용자는 워크트리를 치우려는 의도였지만 브랜치 삭제가 시도되며 혼란스러운 실패만 봤다. 이제 `d`/`D`가 점유 브랜치를 감지하면 `gk wt`의 워크트리 제거 흐름(`worktreeTUIRemove`)으로 리다이렉트한다 — lock(살아있는 holder는 강제 확인, stale은 unlock+remove)·dirty(강제 제거 확인)·stale 레코드(prune)를 모두 처리하고, 제거 후 해방된 브랜치를 지울지도 물어본 뒤 피커를 다시 그린다. 재사용을 위해 `worktreeTUIRemove`/`worktreeLockInfo`/`forceRemoveWorktree`/`maybeDeleteOrphanBranch`의 시그니처를 `*git.ExecRunner`/`*cobra.Command`에서 `git.Runner`/`io.Writer` 인터페이스로 일반화했다(동작 불변).

## [0.86.0] - 2026-06-14

### Added

- **`gk resolve`가 continue까지 끝낸다 — 충돌 한 번에 작업 완주.** 지금까지 resolve는 충돌을 풀고 "run 'gk continue'"를 출력하며 멈췄다(에이전트 기준 호출 1번 손해, 사람 기준 명령 하나 더). 이제 전체 해결에 성공하면 `git <op> --continue`를 직접 실행하고, batch 모드(`--strategy`/`--ai`)에서는 이후 pick이 또 충돌해도 같은 전략으로 재해결하며 rebase가 끝날 때까지 루프한다 — `gk pull --ai`가 서브프로세스 재실행으로 하던 루프의 in-process 판이며, pull --ai도 이 경로를 타도록 정리했다. 해결 결과가 빈 pick이 되면(`--strategy ours`로 상류와 동일해진 경우 등) 빈 커밋 실패 대신 `--skip`으로 자동 건너뛴다 — stderr 파싱 없이 `diff --cached --quiet` 구조 판정. interactive(TUI) 모드도 세션 후 continue까지 가되, 다음 pick의 새 충돌은 루프하지 않고 사람에게 돌려준다. `--no-continue`로 기존 2단계 흐름 유지, `--dry-run`은 여전히 아무것도 건드리지 않는다. batch 모드에 `--json`/`GK_AGENT` 결과 `{resolved, total, rounds, skipped_empty, done, state, resume}`도 신설(기존엔 prose뿐). 부수: 충돌 파일이 있어도 in-progress op이 없으면(stash apply 등) "run 'gk continue'" 힌트를 더 이상 출력하지 않는다 — continue할 대상이 없는데 안내하던 오류. agents 규약 블록 v11.

- **`gk resolve`가 delete/modify·markerless 충돌도 해결한다 — index stage 기반 degenerate 경로.** 지금까지 worktree에 파일이 없거나(한쪽이 삭제) 충돌 marker가 없는 unmerged 파일은 "git rm 또는 git checkout --ours를 직접 치라"는 힌트만 내고 건너뛰었다. 이제 `:1/:2/:3` stage에서 직접 해결한다: `--strategy ours|theirs`는 선택한 쪽을 복원하거나 그쪽이 지운 파일이면 삭제(기계적), `--ai`는 양쪽 전체 내용과 삭제 플래그(`ours_deleted`/`theirs_deleted`)를 provider에 보내 keep/delete/merge를 근거와 함께 결정한다. binary 충돌은 AI 제외(ours/theirs만). 함께 잡은 잠복 버그: modify/delete에서 git이 살아남은 쪽을 worktree에 남기면 marker가 없어서 "hunk 0개 = 해결됨"으로 집계했는데 index는 unmerged인 채라 continue가 막혔다 — 이제 양쪽 stage가 있는 markerless 파일은 수동 해결로 받아들여 stage하고, 비대칭이면 degenerate 경로로 보낸다.

- **`gk resolve`가 worktree root에 앵커링된다.** 충돌 파일 IO가 프로세스 cwd 기준 상대 경로여서 `--repo <path>`로 repo 밖에서 실행하거나 repo 하위 디렉토리에서 실행하면 파일을 못 찾았다. 이제 `rev-parse --show-toplevel`로 root를 잡아 모든 git 호출과 파일 읽기/쓰기/백업을 root 기준으로 수행한다.

### Fixed

- **`gk continue`가 보이지 않는 에디터를 기다리며 무한 대기하던 버그.** `git rebase|merge|cherry-pick --continue`는 커밋 메시지 확인을 위해 에디터를 띄우는데, ExecRunner가 stdout/stderr를 파이프로 캡처한 채 실행하므로 vim이 화면 없이 멈춰 있었다(셸에 `GIT_EDITOR`가 없으면 항상 재현 — `GIT_EDITOR=true`인 에이전트 환경에서만 우연히 통과). 이제 guardEnv에 `GIT_EDITOR=true`를 넣어 모든 git 자식 프로세스가 준비된 메시지를 그대로 쓴다(`GIT_TERMINAL_PROMPT=0`과 같은 비대화 원칙). 함께: `continue`/`abort`/`resolve`가 `ExtraEnv: os.Environ()`으로 guardEnv를 도로 덮어쓰던 경로 제거(사용자 셸의 `GIT_EDITOR=vim`이 가드를 이겼다), 성공 시 침묵하던 `continue`에 `✓ <op> complete` 출력과 `--json`/`GK_AGENT` `{action, done}` 결과 추가(침묵은 행과 구분 불가).

- **`gk continue`의 사전 NOTE가 정반대 안내를 하던 문제.** 기존 "working tree still has changes (they will be included)"는 충돌 해결로 staged된 파일 때문에 매번 출력되는 노이즈였고, 내용도 틀렸다 — `--continue`는 index만 커밋하므로 unstaged/untracked 파일(예: `gk resolve`의 `*.orig` 백업)은 포함되지 **않는다**. 이제 staged 변경(정상 상태)에는 침묵하고, unstaged/untracked 잔여물이 있을 때만 "working tree에 남고 커밋에 포함되지 않는다"고 정확히 알린다.

## [0.85.0] - 2026-06-11

### Added

- **`gk commit --plan` / `--plan-template` — 큐레이션 멀티커밋을 JSON 계약으로.** 그루핑을 AI가 아니라 호출자(주로 에이전트)가 정할 때, `--plan-template`이 dirty 파일 목록을 초안 JSON으로 내고, `{"commits":[{"message","files":[...]}]}`를 `--plan -`에 주면 N개 커밋이 한 번의 결정론적 호출로 만들어진다 — `rebase --plan` 철학의 커밋 생성판. 중복/미존재 파일·형식 불량 메시지는 커밋 전에 전부 거부되고(아무 일도 안 일어남), plan이 다루지 않은 파일은 dirty로 남는다. secret scan·backup ref·`--abort`는 AI 플로우와 동일 계약이고, 결과는 `{result, commits:[{...,sha}], failed_at?, backup_ref}`로 보고된다(중간 실패는 `partial`). hunk 분할(한 파일을 두 커밋에)은 미지원. 부수 개선: ApplyMessages가 staged 삭제/리네임 상태를 그룹마다 재계산해 "첫 커밋이 지운 파일이 다음 그룹을 깨뜨리는" 잠재 버그가 사라졌고, breaking(`!`) 마커와 `allow_empty`(빈 커밋)도 plan에서 보존된다.

- **`gk commit`의 gofmt advisory 게이트.** go.mod가 있는 repo에서 커밋 대상 `.go` 파일에 gofmt 위반이 있으면 커밋 전에 █ NOTE로 파일 목록과 `gofmt -w` 명령을 알려준다 — 위반이 ship preflight(golangci-lint)까지 살아남아 릴리스 도중 수정 커밋을 강요하던 5턴 손해의 예방선. 차단이 아니라 advisory이며(`--no-verify`로 게이트 자체 skip), gofmt 바이너리가 없거나 Go repo가 아니면 조용히 비활성, 생성 코드(`*.pb.go`, `*_gen.go`, `zz_generated*`)는 제외한다.

- **`gk context --include=release` — "뭐가 아직 안 나갔지?"를 context 한 호출로.** 최신 tag 이후(`tag..HEAD`)의 커밋 수와 요약(최대 20개, 총수는 `commit_count`)을 context 문서에 융합한다. 릴리스 오리엔테이션이 `describe`+`rev-list`+`log` 프로브 체인 대신 `--include=all` 한 번이 된다. tag가 없는 repo는 섹션 계약대로 `notes`로 강등될 뿐 호출은 실패하지 않고, 네트워크는 건드리지 않는다.

- **agents 규약 블록 v10.** Curated multi-commit(`commit --plan`) 항목과 `--include=release`를 반영하고, "상태 질문은 raw git 프로브 체인 대신 context 한 호출" 문구를 명시로 강화했다. `gk agents install`로 CLAUDE.md/AGENTS.md 블록이 갱신된다.

### Fixed

- **Easy Mode가 에러 본문에 인용된 자식 프로세스 출력까지 번역하던 문제.** v0.84.0의 커맨드 위치 가드는 `git commit` 같은 호출 토큰만 보호했고, lint 출력·git stderr 같은 인용 블록 자체는 여전히 용어 치환을 통과했다(릴리스 중 실측: golangci-lint가 인용한 Go 소스가 `작업 갈래 (Branch) string`으로 깨짐). 이제 `(stderr=`/`(stdout=` 괄호 블록과 `exit code N:`/`exit status N:` 이후의 자식 출력 구간을 placeholder로 마스킹한 뒤 번역하고 원형 복원한다 — 주변 prose는 계속 번역된다. `gk do`가 자식 git 출력을 무조건 번역하던 경로도 제거했다(원시 출력은 증거이지 산문이 아니다).

## [0.84.0] - 2026-06-11

### Added

- **`gk promote` — 네트워크 없는 로컬 승격 명령.** `gk land --promote`에서 push를 뺀 짝: 변경이 있으면 먼저 AI 커밋하고, 현재 브랜치를 부모(gk-parent 메타데이터, 없으면 base)로 forward-merge한다. `gk promote <branch>`는 parent 체인을 한 홉씩 걸어 중간 브랜치도 함께 전진시키고, `--push`를 붙일 때만 홉마다 전진한 브랜치를 발행한다(`push --from <target>` — land --promote와 동일 동작). 받는 브랜치는 worktree가 없어도 된다: FF는 ref 갱신, 깨끗한 non-FF는 merge-tree 커밋, 진짜 충돌만 체크아웃을 요구한다. 통합이 로컬에서 끝나야 할 때(land는 너무 일찍 push) 쓰며, land와 같은 per-step 결과 계약을 따른다.

- **`gk config setup` — log/status 표시 레이어 picker와 AI 연결 보존.** 위자드가 라이브 프리뷰를 보여주며 log/status 시각화 레이어를 고르게 해 `log.vis`/`status.vis`/`log.graph`/`status.xy_style`을 처음부터 설정할 수 있다. 신규 레이어도 함께 들어왔다: log에 `wip`(스택 깊이 ≡N)·`squash`(⊟ 마커)·`breaking`(‼ 마커), status에 `wip`·`squash`(◈ debt)·`ancestry`(스택 깊이)·`collision`(⊠ worktree 겹침). setup을 다시 실행해도 기존 AI provider/endpoint/API key는 플래그나 명시적 확인 없이는 덮어쓰지 않고, 바뀌지 않은 값은 아예 쓰지 않아 멱등이다.

- **`land.promote` — land의 promote 단계를 config 기본값으로.** develop에서 마감할 때마다 `--promote`를 붙이는 워크플로라면 `land.promote: parent`(또는 `true` — YAML bool도 bare 의미로 허용)로 한 홉 승격이, `land.promote: main`처럼 브랜치명을 주면 parent 체인 워크가 기본이 된다. 명시 `--promote` 플래그는 언제나 config를 이기고, 새 `--no-promote`는 그 1회만 단계를 끈다(`false`/`none`/`off`도 config 쪽 해제값). dry-run 플랜과 JSON step 계약에는 기존 promote 단계 그대로 나타난다.

- **`ship.auto_confirm` / `ship.wait` — ship의 확인 프롬프트와 CI 대기를 config 기본값으로.** 매 릴리스마다 `-y`를 치는 사용자라면 `ship.auto_confirm: true`로 프롬프트 스킵이 기본이 된다 — 한 번만 다시 확인하고 싶을 때는 `--yes=false`. tag push 뒤의 watch/verify 파이프라인도 `--wait=false`(또는 `ship.wait: false`)로 건너뛸 수 있다 — ship은 push에서 끝나고, 건너뛴 단계의 명령은 NOTE로 출력해 CI가 돈 뒤 손으로 실행하게 한다(태그는 이미 공개돼 있으므로 명령은 그대로 유효하다). 두 키 모두 명시 플래그가 어느 극성이든 config를 이기는 `--graph` 해상도 규칙을 따르고, `ship --dry-run --json` 계약에는 해상된 `wait` 값이 실린다.

### Fixed

- **Easy Mode가 에러 본문 속 인용된 커맨드까지 번역하던 문제.** 에러 본문은 실패한 명령을 그대로 인용하는데(`aicommit: git commit -m … -- ghostty: exit code 1`), 용어 치환이 커맨드 토큰을 구분하지 못해 `git 변경사항 저장 (commit) -m …`처럼 복붙 불가능한 형태로 깨졌다. 이제 `git `/`gk `/`git-kit ` 호출 토큰 바로 뒤의 용어는 커맨드 위치로 보고 치환을 건너뛴다 — hint 줄의 번역 전면 우회와 같은 보호를 에러 prose 안의 커맨드로 확장한 것. 산문은 그대로 번역된다("Git commit 컨벤션" 같은 대문자 표기 포함 — 커맨드 라인은 소문자뿐이므로 소문자 호출 토큰만 가드).

- **net-zero WIP 체인에서 `gk commit`이 unwrap 후 "nothing to commit"으로 죽던 버그.** 나중 WIP가 앞선 WIP의 변경을 되돌린 체인(예: 설정 파일을 고쳤다가 원복)에서, 체인 파일 목록이 커밋별 합집합(`MergeChainFiles`)이라 내용 상쇄를 못 봤다 — AI가 그 경로로 커밋을 계획하고, unwrap(reset)하면 트리가 깨끗한데 `git commit -- <path>`가 exit 1로 죽었다(HEAD는 이미 풀린 채로). 이제 체인 파일 목록을 실제 `HEAD~N→HEAD` net diff(`ChainNetFiles`)로 구해 상쇄가 자연히 사라지고, 트리가 깨끗한 net-zero 체인은 AI 호출 없이 백업 ref 뒤에서 체인만 풀고 정상 종료한다("WIP chain nets to zero — unwrapped; nothing to commit" + `--abort` 복원 힌트). dirty 변경이 함께 있으면 그 변경만으로 평소처럼 진행한다.

## [0.83.0] - 2026-06-11

### Added

- **land:** --promote=<branch> walks the parent chain hop by hop

### Fixed

- **land:** bare --promote climbs one hop to the branch's parent

## [0.82.0] - 2026-06-11

### Added

- **`gk log --ahead/--behind --base`·`gk log --merged` — base 기준으로 "무엇이 아직 안 들어갔나".** `--ahead`/`--behind`는 지금까지 upstream(`@{u}`)만 봐서, `gk status`가 "ready to merge into main"이라 말하는 ↑N과 숫자가 어긋났다 — develop이 `origin/develop`과 동기화됐어도 main보다 앞서 있으면 `--ahead`는 0을 보고했다. `--base`를 더하면 status와 같은 base 해석기(`resolveBaseForStatus`)로 `<base>..HEAD` 범위를 펼쳐, 그 ↑N과 커밋 수가 정확히 일치한다. `--merged`는 같은 정보를 커밋별 마커로 — 아직 base에 없는 커밋 앞에 `○`를 찍는다(push 마커 `◇`와 같은 "행동이 필요할 때만 강조" 방식, `git rev-list <base>` 한 번의 집합 비교). status의 ready-to-merge 줄도 이제 `gk log --ahead --base`를 가리킨다. 마커는 push 집합과 마찬가지로 SHA 동일성 기반이라 squash/rebase로 머지된 커밋은 미머지로 보인다(legend에 명시).
- **`gk config set <key>+= <값>` / `<key>-= <값>` — 리스트 키 항목 추가·제거.** `log.vis`·`ai.commit.deny_paths` 같은 리스트 키는 scalar `set`을 거부해 지금까지 `gk config edit`로 손편집해야 했다. 이제 키 끝에 `+=`/`-=`를 붙여 한 항목만 제자리에서 넣거나 뺀다(`gk config set log.vis+= merged`) — 주석과 flow 스타일은 보존되고, `+=`는 멱등(이미 있으면 무시), 없는 항목 `-=`는 무동작이다. 연산자를 값이 아니라 키에 붙인 건 값이 `-`로 시작하면 cobra가 플래그로 오해하기 때문이다.
- **`gk land --promote` — 마감 트랜잭션 끝에 base 승격까지.** push 다음 단계로 현재 브랜치를 base에 forward-merge하고(`gk merge --into <base>`) 밀어 올린다 — develop에서 마감한 뒤 `gk merge --into main` + `gk push --from main`을 손으로 치던 흐름이 한 플래그가 됐다. 그냥 `--promote`는 설정된 base를, `--promote=<branch>`는 명시한 대상을 노린다. 충돌은 평소의 resolve/continue 계약으로 일시정지하고 그 단계를 실패로(복귀 경로와 함께) 보고하며, 이미 base 위라면 단계를 건너뛴다.

### Fixed

- **Easy Mode가 config 키·경로 안의 git 용어까지 번역하던 문제.** 한국어 Easy Mode의 용어 치환이 `\bcommit\b` 식 단어 경계 매칭을 써서, `ai.commit.model`처럼 점으로 이어진 식별자 안의 `commit`까지 잡아 `ai.변경사항 저장 (commit).model`로 깨뜨렸다(`gk config set`의 에러 메시지에서 드러났다). 매칭 앞뒤가 `.`/`/`로 다른 식별자 문자와 이어지면 코드로 보고 치환을 건너뛴다 — 문장을 끝내는 마침표(`commit.`)는 그대로 번역한다.

## [0.81.0] - 2026-06-11

### Added

- **`gk batch` — gk 명령 시퀀스를 JSON 계획 하나로 실행.** stdin(`--plan -`)이나 파일로 `{"steps":[{"args":["pull","--with-base"]},{"args":["push"]}]}` 계획을 받아 하위 명령을 자식 gk 프로세스로 순차 실행한다 — 에이전트의 N턴 워크플로우가 1콜이 된다. 스텝별 `on_failure: abort(기본)|continue`를 고를 수 있고, 게이팅 실패 시 잔여 스텝을 skipped로 채워 `failed_step`/`resume`과 함께 보고한다(land와 같은 계약, agent 모드에서 stdout은 결과 문서만). 충돌로 일시정지한 자식(exit 3)은 continue 정책이라도 계획을 멈춘다 — 미해결 pause 위에 다음 스텝을 쌓지 않는다. 검증은 실행 전 일괄로: 미지 하위 명령, 중첩 batch, flag로 시작하는 args, 20스텝 초과를 거부한다. `--plan-template`이 초안을, `--dry-run`이 실행 없는 미리보기를 낸다.
- **`gk context --include=diff,log,precheck,remotes` — 오리엔테이션에 후속 probe 융합.** context 한 호출에 섹션을 골라 붙인다(`--include=all`로 전부): `diff`는 미커밋 변경의 digest(파일별 ±라인·심볼, **untracked 포함**, 첫 커밋 전 unborn HEAD에서는 empty tree 기준), `log`는 최근 5커밋(sha/제목/작성자/시각), `precheck`는 다음 pull의 충돌 예보, `remotes`는 등록된 리모트별 현재 브랜치 드리프트(마지막 fetch 기준)와 비대칭 push URL. 세션 시작의 context→diff→log→precheck 4~5콜이 1콜이 된다. 수집할 수 없는 섹션은 에러 대신 `notes`로 강등된다 — 오리엔테이션 호출은 실패하지 않는다.
- **`gk pull --from <remote>[/<branch>]` — upstream 체인 밖 보조 리모트에서 통합.** 미러나 조직 fork처럼 추적 체인이 영원히 fetch하지 않는 리모트의 작업을, 기존 pull 레일(autostash·전략 해석·diverged 가드·충돌 계약) 그대로 가져온다. 브랜치를 생략하면 현재 브랜치와 같은 이름을 쓰고, tracking 설정은 건드리지 않는다 — 일회성 통합 소스다. 미등록 리모트는 오타가 네트워크 probe가 되지 않도록 등록 목록과 함께 거부한다.
- **`gk doctor` — 비대칭 push-only 리모트 감지.** 리모트의 pushurl이 fetch URL과 다르면 WARN을 낸다: push-only URL에서 PR로 머지된 작업은 fetch로 절대 내려오지 않고, 드리프트가 생기면 push가 non-fast-forward로 반쯤 실패하는 구성 footgun이다. 처방으로 `git remote add <name> <url>` 후 `gk pull --from <name>`을 안내한다. agents 규약 v8이 위 표면들(`--include`, `batch`, `--from`, doctor 항목)을 반영한다.

### Changed

- **up-to-date 결과줄이 커밋 시각과 제목까지 보여준다.** `gk pull`/`gk sync`의 `already up to date at <sha>`가 `Already up to date  ffdbbce1  06/10 17:13  release: v0.80.0` 형태가 됐다 — tip 커밋의 시각(올해가 아니면 `YY/` 접두)과 제목 전체를 한 줄에 싣는다. SHA만 보고 "이게 언제 적 커밋이지?"를 git log로 되묻던 후속 호출이 사라진다. 추가 비용은 이미 가리키고 있는 커밋 객체를 한 번 더 읽는 것뿐이다.

## [0.80.0] - 2026-06-10

### Changed

- **agents 규약 v6 — 명령 표기를 `gk`에서 `git-kit`으로 통일.** 에이전트 셸에서는 `gk`가 별칭에 가려지는 일이 흔해(oh-my-zsh가 `gk`를 gitk로 매핑) 같은 바이너리의 별칭-안전 이름인 `git-kit`을 규약 전반에 명시했다. 규약 서두에 그 이유를 한 줄로 못 박아 에이전트가 `gk`로 되돌아가지 않게 한다. `gk agents install`로 재설치하면 갱신된다.
- **hint·remedy·계약 필드의 명령 표기가 호출된 이름을 따라간다.** `git-kit pull`로 호출하면 에러 envelope의 `remedies[].command`·`hint`, 충돌 계약의 `resume`/`abort`, `gk context`의 `next_actions`, 사람용 HINT 블록과 충돌 안내까지 전부 `git-kit continue` 형태로 나온다 — 에이전트가 받은 remedy를 그대로 복사 실행해도 별칭 함정을 밟지 않는다. `gk`로 호출하면 기존과 동일(공백 비용), `gk-dev` 같은 개발 바이너리도 자기 이름을 따른다. 적용 범위는 **명령 제안 표면**뿐이다: `--help`·guide 같은 문서 표면은 정식 이름 `gk`를 유지하고, log/digest가 인용하는 저장소 데이터(커밋 제목 등)는 절대 재작성하지 않는다.
- **`git-kit` 별칭이 모든 설치·업데이트 경로에서 보장된다.** 지금까지 별칭-안전 이름 `git-kit`은 `install.sh`(curl)와 Homebrew cask만 깔아줬다. 이제 `gk update`의 manual 경로도 바이너리를 제자리 교체한 뒤 옆에 `git-kit` 별칭을 (재)링크한다 — 별칭 도입 이전에 깔린 install.sh나 cp 폴백으로 만들어진 사본도 신선한 symlink로 갱신된다(쓰기 불가 디렉터리는 `sudo ln -sf`로 승격, 실패해도 업그레이드 자체는 성공으로 둠). `make install`도 기본 dev 빌드에서 `gk-dev`와 함께 `git-kit-dev`를 깐다 — 별칭 이름은 바이너리 이름에서 도출되어(`gk`→`git-kit`, `gk-dev`→`git-kit-dev`) 개발 빌드가 Homebrew 소유의 바른 `git-kit` 이름을 가로채지 않는다. `make uninstall`은 짝이 되는 별칭만 지운다.

### Fixed

- **`gk commit -f`의 미리보기가 커밋 헤더의 type 접두사를 두 번 보여주던 문제.** AI가 가끔 `Subject`에 `feat(internal): …`처럼 Conventional-Commits 접두사를 통째로 넣어 반환하는데, 최종 커밋 메시지를 만드는 경로는 중복 접두사를 떼어내(`stripConventionalPrefix`) 정상이었지만 plan 미리보기·대화형 picker·완료 목록은 떼지 않은 채 `type: `을 다시 앞에 붙여 `feat: feat(internal): …`로 출력했다 — 미리보기와 실제 커밋이 어긋났다. 헤더 조립을 `Message.Header()` 한 곳으로 모아 세 표시 표면과 저장 경로가 모두 같은 정규화를 거치게 했다. 저장되는 커밋 메시지 자체는 이전에도 정상이었으므로 영향 없음 — 표시만 고쳤다.

## [0.79.0] - 2026-06-10

### Added

- **`gk forget` 내장 히스토리 재작성 엔진 — 이제 filter-repo 설치 없이 동작(기본값).** `git fast-export --no-data` 스트림을 gk가 직접 파싱·필터링해 `git fast-import`로 재구축한다 — 경로 제거 슬라이스 전용. 엔진 선택은 `--engine native|filter-repo` 또는 `.gk.yaml`의 `forget.engine`(플래그 우선, 기본 native; `gk config set forget.engine filter-repo`로 상시 전환). 빈 커밋 prune은 "필터된 delta가 비면 트리가 first parent와 같다"는 불변식 위에서만 일어나고(대체 커밋은 항상 first parent — `merge -s ours` 토폴로지에서 내용이 바뀌는 함정 차단), 전부 .xm류만 만지던 사이드 브랜치의 merge는 filter-repo와 동일한 규칙으로 붕괴·prune된다(내용 있는 merge는 redundant/중복 parent까지 그대로 유지). 검증은 differential testing으로: 12개 토폴로지(선형/루트 prune/merge 붕괴/evil merge/`-s ours`/동일 parent/태그 재지정/유니코드 경로/다중 브랜치)에서 filter-repo와 **브랜치·태그 SHA가 바이트 단위로 동일**함을 테스트로 고정했다. shallow clone과 refs/replace는 거부하고 명확한 에러로 위임 엔진을 안내한다. v1 미지원: 커밋 메시지 안의 SHA 참조 재작성.

- **`gk rebase --plan` — 에디터 없는 선언적 히스토리 편집.** `git rebase -i`의 에디터 세션을 JSON 계약으로 대체한다: `--plan-template`이 현재 범위(`--onto`, 기본 `@{u}`→원격 base)를 커밋별 `{action, commit, subject, pushed}` 초안으로 내보내고, 호출자가 pick/squash/fixup/reword/drop을 정한 plan을 `--plan -`(stdin)이나 파일로 되먹이면 gk가 검증 후 git 자체 rebase 머신을 미리 만든 todo로 구동한다(`GIT_SEQUENCE_EDITOR` 자기 지정, reword는 `commit --amend -F`로 quoting-safe, squash도 에디터를 열지 않음). 검증이 거부하는 것: 범위 내 커밋 누락(암묵적 pick 없음 — drop은 명시), 모호하거나 범위 밖 SHA, merge 커밋, 선두 squash/fixup, 메시지 없는 reword, 그리고 원격에 이미 있는 커밋의 재작성(첫 변경 지점 이후 전체에 적용, `--allow-pushed`로만 해제). 실행 전 `refs/gk/backup/<branch>/<ts>` 백업 ref를 쓰고, 충돌은 표준 일시정지 계약(exit 3, `gk continue`/`gk abort`)을 따른다. `--dry-run`은 todo 미리보기만, `--json`은 `{result, onto, pre, post, backup_ref}` 계약. agents 규약 v5에 "History editing" 항목 추가 — agent가 구조적으로 쓸 수 없던 마지막 git 표면이 기계 계약이 됐다.

### Fixed

- **`gk forget`이 이전 filter-repo 실행 흔적에 막히던 문제.** 하루 이상 지난 `.git/filter-repo/already_ran` 마커가 남아 있으면 filter-repo가 "이전 실행의 연속이냐"는 대화형 Y/N 프롬프트를 띄우는데, gk는 터미널 없이(stdin=/dev/null) 실행하므로 EOFError로 죽었다. gk forget의 매 실행은 독립적인 새 rewrite이므로 실행 전 마커만 제거해 fresh-run 의미론을 복원한다(commit-map 등 나머지 메타데이터는 보존).
- **`gk forget`의 롤백 안내가 실제로는 불가능했던 문제.** filter-repo가 `--all`로 모든 ref를 재작성하면서 gk의 백업 ref(`refs/gk/forget-backup/*`)까지 새 히스토리로 옮기고, 사후 gc가 옛 객체를 지워버려 manifest의 SHA가 dangling이 됐다 — 출력되던 "rollback:" 명령이 거짓이었다. 이제 위임 엔진은 브랜치·태그를 열거한 `--refs`로 실행해 refs/gk/*와 refs/remotes/*를 건드리지 않고 gc도 생략한다(결과 SHA는 전체 재작성과 동일함을 검증). 옛 객체는 백업 ref로 도달 가능하게 남으며, 디스크 회수는 확신이 선 뒤 `git gc --prune=now`로 직접 한다.

## [0.78.0] - 2026-06-10

### Added

- **`gk diff --digest` — 패치 없이 "무엇이 어디서 바뀌었나".** 파일별 변경 종류·±라인·hunk 수·**변경된 심볼 목록**(git hunk header의 함수 컨텍스트 — `.gitattributes` 불필요)을 파일당 한 줄로 요약하고, test/docs/ci/build 파일은 종류 태그를 단다. `--json`/agent 모드에서는 `{files:[{path, status, hunks, added, deleted, symbols, kind}], stat}` 계약 — agent가 status→diff→파일 Read를 반복하던 최빈 다턴 패턴이 1턴이 된다. 일반 `gk diff`와 같은 ref/경로 인자를 그대로 받는다(`--staged`, `HEAD~3`, `main..feature`).

- **`gk precheck` 충돌 예보 확장 (별칭 `forecast`).** 대상을 생략하면 다음 pull(추적 upstream, 없으면 원격 기준 브랜치)을 기준으로 read-only merge-tree 시뮬레이션을 돌린다 — "지금 당기면 충돌나나?"가 한 호출이 되어 시도→중단→재시도 루프가 사라진다. agent 모드/전역 `--json`에서 envelope 계약(`{ours, target, base, clean, conflicts[]}`)을 따른다. rebase는 merge 시뮬의 근사임을 문서에 명시.

- **`GK_AGENT=1` — agent 모드 전면 envelope.** env 하나로 모든 gk 호출이 통일 계약을 낸다: 성공은 `{schema, ok, result}`, 실패는 `{ok:false, error:{code, message, hint, remedies:[{command,safety}]}}`(stderr, exit code 유지). `error.code`는 추가-only 어휘(not-a-repo/dirty-tree/conflict/diverged/in-progress-op …)이고, 기존 `try:` 힌트는 remedies로 자동 승격된다. GK_AGENT 없이는 `--json` 출력이 이전과 바이트 단위로 동일하다. 충돌 일시정지(exit 3)는 에러가 아니라 resume 계약을 담은 결과다.
- **`gk land` — 세션 마감 한 방.** 변경이 있으면 `commit -f`(AI 그룹 커밋) → `pull --with-base` → `push`를 한 트랜잭션으로, 단계별 ✓와 함께 실행한다. 첫 실패에서 멈추고 `failed_step`과 정확한 복귀 명령을 알려주며, 고치고 다시 `gk land`를 치면 끝난 단계는 no-op으로 통과한다. `--cleanup`은 push 후 완전 머지된 브랜치와 그 worktree까지 회수(merged-only, protected 제외).
- **`gk doctor --fix` 확장.** 죽은 프로세스가 남긴 `index.lock`을 mtime 기반으로 stale/fresh 구분해 fresh면 절대 삭제를 제안하지 않고, 충돌 파일이 없는 고아 merge(MERGE_HEAD)는 "abort해도 잃을 것 없음"을 명시하며, 디렉터리가 사라진 worktree 등록을 감지해 prune을 제안한다 — 병렬 agent 환경에서 가장 흔한 stuck 3종.

- **`gk context` — 저장소 오리엔테이션 한 방.** 현재 브랜치·upstream·ahead/behind·변경 개수(staged/unstaged/untracked/conflicts)·진행 중인 rebase/merge(재개·중단 명령 포함)·기준 브랜치 드리프트·worktree·다음 행동 제안을 한 호출로 반환한다. `--json`이면 스키마 버전이 붙은 기계용 문서(필드는 추가-only) — AI 에이전트가 status/branch/log/worktree를 차례로 찔러보던 3~6턴이 1턴이 된다. 별칭 `gk ctx`.
- **`gk agents` — 에이전트 지침 파일에 gk 사용 규약 설치.** `print`(규약 블록 출력)/`install`(repo 루트 `CLAUDE.md`·`AGENTS.md`에 멱등 삽입·갱신)/`check`(버전 일치 점검, 어긋나면 비정상 종료+힌트). 규약 본문이 gk 바이너리에 내장돼 설치된 gk의 실제 표면과 항상 일치하고, 버전 마커 블록 바깥은 절대 수정하지 않는다. Claude·Codex 어느 쪽이든 같은 블록을 읽는다.
- **`gk pull --json` — 결과의 기계 계약.** `result`(updated/up-to-date/ahead-only/fetch-only/conflict)와 움직인 SHA, `--with-base` base 동기화 결과, 충돌 시 파일 목록+재개/중단 명령을 stdout JSON으로 낸다. 사람용 진행 출력은 stderr에 그대로 유지된다.

## [0.77.0] - 2026-06-10

### Added

- **`gk pull --with-base` — base 브랜치까지 한 번에 동기화.** develop에서 pull하면서 로컬 main 같은 base 브랜치를 checkout 없이 원격 끝으로 fast-forward한다(`pull.with_base: true`로 상시 활성, `--with-base=false`로 일회성 해제). 엄격히 FF만 수행: base가 분기됐거나, 다른 worktree에 체크아웃돼 있거나, 로컬에 없으면 자동 처리 대신 NOTE로 건너뛴다 — 로컬 커밋 유실이 구조적으로 불가능하다. 여러 머신을 오가는 아침 동기화가 `gk pull` 한 번으로 끝난다.
- **`gk ship` 릴리스 파이프라인 확장 — 검증부터 사후 확인까지 한 명령.** `ship.watch`(태그 push 후 차단형 CI 추적, 예: `gh run watch`)와 `ship.verify`(태그·tap·CDN 등 산출물 점검) 훅을 config로 등록하면 "Ship complete"가 전체 파이프라인 통과를 의미하게 된다. `ship.version_files`로 버전 파일 목록을 직접 지정할 수 있고(자동 감지 대체), `--dry-run --json`은 계획 전체(버전 추론 근거·changelog 초안·단계 목록)를 도구가 읽을 JSON으로 내보낸다. CHANGELOG의 `[Unreleased]`가 비어 있으면 conventional commit에서 섹션 초안을 만들어 확인 화면에 먼저 보여주고, 0.x에서는 breaking 추론이 관례대로 minor에 머문다(`--major`로만 v1 승급).

### Changed

- **gk 발신 안내를 `█ NOTE` / `█ HINT` 블록으로 통일.** pull/push처럼 git 원문과 gk 안내가 한 스트림에 섞이는 곳에서 발신자가 모호하던 `note:`/`hint:` 한 줄짜리를 섹션 블록으로 바꿨다. Easy Mode에서는 블록 아래에 쉬운 설명 한 줄이 붙는다(예: upstream 미연결 시 "위 명령을 한 번 실행해두면 다음부터 이 안내가 사라져요").
- **pull 결과줄에 브랜치 컬럼.** `--with-base`로 두 브랜치 상태가 한 출력에 나오므로 모든 결과줄이 `main`/`develop` 정렬 컬럼을 달고 나온다 — "already up to date"가 어느 브랜치 얘기인지 더 이상 헷갈리지 않는다.

### Fixed

- **tracking 설정은 있는데 캐시 ref만 없는 브랜치의 오진.** `branch.<name>.remote/merge`가 멀쩡해도 `refs/remotes/origin/<branch>`가 없으면(prune, 미fetch clone) pull이 "no upstream"으로 오진하고 base로 fallback했다. 이제 설정을 직접 읽어 구분하고, 설정된 upstream을 그대로 사용해 fetch가 캐시 ref를 복구한다. `gk log --behind/--ahead`도 같은 상태를 정확히 안내한다.
- **`--easy`/`--no-easy` 플래그가 무시되던 버그.** help 설치 경로가 cobra 플래그 파싱 전에 Easy Mode 엔진을 초기화해 플래그가 전부 zero인 상태로 캐시됐다 — config가 켜둔 Easy Mode를 `--no-easy`로 끌 방법이 없었다. 템플릿 설치를 렌더 시점으로 늦춰 해결.
- **`gk log --graph`에서 사라졌던 push boundary(`↑ N unpushed`)와 태그 룰 복원.** git `--graph` 출력을 빌리던 시절의 억제 결정이 self-drawn renderer 전환 후에도 남아 있었다. 같은 결로 `--graph=false`가 config `log.graph: true`를 못 이기던 것도 수정 — 이제 일회성으로 flat 뷰로 돌아갈 수 있다.
- **깨진 config에서 panic.** `pull:` 섹션이 중복되는 등 yaml 파싱이 실패하면 일부 명령이 nil 참조로 죽고 나머지는 조용히 기본값으로 돌았다. 이제 깨진 레이어만 건너뛰고 계속 동작하며, 어떤 파일의 몇 번째 줄이 왜 무시됐는지 프로세스당 한 번 경고한다(`gk config doctor` 안내 포함). repo 로컬 `.gk.yaml`의 파싱 실패도 더 이상 무음이 아니다.

## [0.76.0] - 2026-06-09

### Added

- **`gk snapshot` 추가 — 작업을 잃지 않는 비파괴 안전망.** 현재 작업트리(추적 변경 + untracked 새 파일, `.gitignore` 존중)를 `refs/wip/<branch>`에 스냅샷한다. `gk wip`과 달리 HEAD에 커밋하지 않아 작업트리·인덱스·브랜치 히스토리를 전혀 건드리지 않는다. shadow ref라 `git branch`에 안 보이고, push되지 않으며, `git gc`에도 살아남는다. 그 ref의 reflog가 곧 스냅샷 이력이다. `gk snapshots`(= `gk snapshot list`)로 시간순 목록을, `gk snapshot restore [n]`으로 복원한다(작업트리가 dirty하면 현재 상태를 먼저 스냅샷으로 백업한 뒤 복원하므로 아무것도 잃지 않는다). `gk snapshot -q`는 Stop hook 등 자동 트리거에서 쓰기 좋다.

## [0.75.0] - 2026-06-08

### Added

- **`gk config setup`이 커스텀 provider(kiro-api 등)를 지원.** 빌트인이 아닌 provider 이름을 고르면 endpoint·모델·API 키를 차례로 묻고 `ai.providers.<name>.*`에 기록한다. wire format은 `openai`로 자동 설정되며, endpoint는 기본값을 강요하지 않는다. `kiro-api`는 provider 모델과 commit 모델 모두 `kiro/claude-haiku-4.5`를 기본값으로 채운 편집 가능한 프롬프트로 보여주고, API 키는 요약 출력에서 마스킹한다. `--endpoint`/`--provider-model`/`--api-key`로 비대화 설정도 가능하다.

## [0.74.0] - 2026-06-08

### Added

- **`gk config`에 `set`·`unset`·`edit`·`path`·`setup`·`doctor` 추가 — 손편집 없이 설정 관리.** dot-key를 `yaml.Node` 기반으로 in-place 수정해 주석과 순서를 보존하며, 스키마에 없는 키는 거부한다. `setup`은 provider·모델·언어를 대화형으로 묻는 마법사이고, `doctor`는 알 수 없는 키와 누락된 provider API 키를 점검한다. 전역(`~/.config/gk/config.yaml`)과 저장소별(`.gk.yaml`)을 `--local`로 구분해 쓴다.
- **`ai.commit.lang` 추가 — commit 메시지 언어를 따로 지정.** 채팅/조언 명령(`do`/`ask`/`explain`)은 `ai.lang`을 따르되 commit만 다른 언어로 둘 수 있다. 우선순위는 `gk commit --lang` > `ai.commit.lang` > `ai.lang` > `output.lang`.
- **`gk ship`이 non-base 브랜치에서 base를 fast-forward 머지한 뒤 릴리스.** `develop` 등에서 ship하면 base(`main`)가 fast-forward 가능할 때 base를 그 브랜치 끝으로 전진시켜 base에서 태그한다. 히스토리가 분기되면 중단하고 통합을 안내하며, `--allow-non-base`로 기존처럼 현재 브랜치에 태그할 수도 있다.

### Fixed

- **git 저장소 밖에서 실행 시 오류 메시지 개선.** raw `fatal: not a git repository` 대신 "git 저장소가 아닙니다"라는 표준 안내와 힌트를 모든 명령에 일관 적용한다.

## [0.73.0] - 2026-06-07

### Added

- **`gk push`와 `gk ship`에 `-n`/`--no-verify` 추가 — 시크릿 스캔 우회.** `gk commit -n`과 일관되게, push될 커밋
  (`<remote>/<branch>..HEAD`)의 시크릿 패턴 스캔을 `-n` 한 글자로 건너뛴다. `gk push`에선 기존 `--skip-scan`과 동일
  동작이고(둘 다 유지), `gk ship`은 그동안 push 직전 시크릿 스캔을 우회할 방법이 전혀 없었는데 이제 `-n`으로 가능하다.
  참고로 `git push -n`은 `--dry-run`이지만 `gk push`엔 dry-run이 없어 충돌하지 않는다. AI 명령(`ask`·`explain`·`pr`
  등)의 privacy gate는 성격이 다른 가드라 기존의 `--skip-privacy`를 그대로 쓴다.

## [0.72.0] - 2026-06-07

### Changed

- **`gk commit --no-verify`(`-n`)가 privacy gate 임계값까지 함께 우회.** v0.71.0에선 `-n`이 노이즈·secret 가드만 꺼서,
  payload에 secret이 임계값(`ai.commit.privacy.max_secrets`, 기본 10)을 넘으면 privacy gate에서 다시 abort돼 "가드 일괄
  우회"라는 의도가 깨졌다. 이제 `-n`이 `--skip-privacy`를 포함해 privacy gate의 abort 임계값까지 끄므로 `gk commit -n`
  한 번으로 커밋 가드를 일괄 우회한다. 원격 provider로 나가는 payload의 redaction은 그대로 적용되어 LLM은 여전히 원본
  secret을 보지 못한다.

## [0.71.0] - 2026-06-07

### Added

- **`gk commit`에 커밋 가드 일괄 우회 — `-n`/`--no-verify`와 `-S all`(`--allow-secret-kind all`).** 지금까진 secret을
  종류별로 `--allow-secret-kind <kind>` 지정해야만 통과시킬 수 있었는데, 진짜 false positive가 여럿 모일 때를 위해
  전체 우회 경로를 더했다. `--no-verify`는 노이즈·secret 가드를, `--allow-secret-kind all`은 secret 가드를 통째로
  끈다. 두 경로 모두 우회된 secret을 stderr에 그대로 보고한 뒤 커밋에 포함하므로(실제 자격증명이면 즉시 폐기·재발급
  대상), 가드 우회를 흔히 누르는 `-f`에 묶지 않고 의도가 분명한 별도 플래그로 분리했다. 개별 `--allow-secret-kind
  <kind>`는 기존대로 조용히 무시한다. 원격 AI로 나가는 payload를 지키는 privacy gate는 우회 대상이 아니다.

## [0.70.0] - 2026-06-07

### Added

- **`gk`를 `git-kit`·`git kit`으로도 호출.** 모든 설치 방식이 같은 바이너리를 두 이름으로
  노출한다(Homebrew cask·`install.sh`는 자동, `go install`·수동 tar는 안내된 symlink 한 줄).
  oh-my-zsh의 `git` 플러그인이 `gk`를 `gitk`로 가리는 흔한 충돌을 alias 제거 없이 우회할 수
  있고, PATH의 `git-kit` 덕분에 `git kit …`이 git 네이티브 서브커맨드로 동작한다. help·usage·
  `--version`은 호출한 이름을 그대로 따른다(`git-kit push --help` → `git-kit push …`). 단,
  git이 인자 없는 `git kit --help`를 man 조회로 바꾸는 건 모든 커스텀 서브커맨드 공통이라,
  최상위 도움말은 `git kit help` 또는 `git-kit --help`를 쓴다.

## [0.69.0] - 2026-06-07

### Added

- **`gk local` 명령 신설 (별칭 `gk lo`).** "내 컴퓨터에만 있는 것"을 한 화면에 모은다 —
  작업 트리 변경(미스테이지·스테이지·충돌), 원격 어디에도 없는 미푸시 커밋, 스태시. 미푸시
  판정은 `@{upstream}` 우선, upstream이 없으면 모든 원격 추적 ref(`--remotes`)로 폴백하므로
  한 번도 push하지 않은 브랜치도 로컬 전용 커밋을 보여준다. 원격이 전혀 없으면
  `no remote to compare against`로 표시한다. `-n N`(섹션별 표시 개수), `--json` 지원.

### Changed

- **`gk status` 기본 출력에 로컬 변경 계층을 노출.** 기본 시각화 세트에 `local`(작업 트리
  변경 뱃지 `· 5 unstaged · 1 staged · 2 conflicts`)과 `since-push`(미푸시 나이·개수
  `· unpushed 2h (3c)`)를 추가했다. `↑A ↓B`와 합쳐 BRANCH 한 줄에서 로컬 변경 세 계층이
  각각 한 번씩 보인다. 둘 다 보일 게 없으면 침묵한다.
- **`gk log --safety`와 `gk status`의 미푸시 판정이 upstream 없이도 동작.** push 상태를
  `@{upstream}` 우선, 없으면 모든 원격 추적 ref(`--remotes`) 기준으로 판정한다. `gk log --safety`는
  이제 첫 pushed 커밋 위에 `──┤ ↑ N unpushed ├──` 경계선을 그려 로컬 전용 블록을 한눈에
  보여주고, `gk status`의 `since-push`는 upstream 없는 브랜치에서 `· unpushed Xh (Nc)`로
  표시한다. 원격이 전혀 없을 때만 판정 불가로 침묵한다.

## [0.68.0] - 2026-06-06

### Added

- **`gk ignore <path>` 명령 신설.** "이 파일을 git에 포함하지 않기"를 AI 없이 결정론으로
  처리한다. 지정한 경로를 `.gitignore`에 기록(디렉터리는 끝에 `/`)하고, 이미 추적 중이면
  `git rm --cached`로 추적만 해제해 작업 트리의 파일은 그대로 남긴다. `--commit`으로 한
  커밋에 마무리하고 `--dry-run`으로 미리본다. 이미 히스토리에 들어간 경로는 `gk forget`이
  담당한다.
- **`gk do` 결정론 패스트패스.** 흔하고 의도가 분명한 요청(파일 추적 제외, 히스토리에서
  제거, 마지막 커밋 취소)은 LLM 왕복 없이 정답 플랜으로 즉시 직행하고, 어느 recognizer도
  못 맞추면 기존 AI 경로로 폴백한다. 한국어 띄어쓰기 변형과 조사가 붙은 경로(`config.json를`)도
  인식한다. "...하고 push" 같은 복합 요청은 부분 플랜을 막기 위해 LLM에 위임한다.
- **`gk pull --ai`.** 통합 중 충돌이 나면 `gk resolve --ai`와 `gk continue`를 끝까지 구동해
  rebase/merge를 자동으로 마친다. `--fetch-only`와는 함께 쓸 수 없다(해결할 충돌이 없음).

### Changed

- **대화형 AI 출력이 `output.lang`을 따른다.** `gk do`/`ask`/`explain`(및 `status --ai`)의
  설명문은 이제 `output.lang`으로 출력되고, `ai.lang`은 git 아티팩트(커밋 메시지·pr·changelog)에만
  적용된다. 두 설정의 목적이 다르므로, `ai.lang: en` + `output.lang: ko`면 커밋은 영어로
  쓰면서 CLI 대화는 한국어로 받을 수 있다.
- **`gk do`가 진행 상황과 플랜 헤더를 보여준다.** provider 응답을 기다리는 동안 spinner가
  돌고(`--debug`에서는 디버그 로그와 겹치지 않도록 억제), 플랜 위에 provider·언어·dry-run
  미리보기 배지를 stderr에 표시한다(stdout은 파이프·`--json`용으로 깨끗하게 유지).
- **`gk forget` 후속 안내**가 `gk push --force`(gk-native, `--force-with-lease` + 시크릿
  스캔)를 우선 제시하고, 모든 커밋 SHA가 바뀐 공유 브랜치는 협업자가 re-clone 또는
  `git reset --hard` 해야 함을 경고한다.
- **`gk pull`**이 base 브랜치를 정하지 못할 때(upstream 미설정 / rewrite 후 diverged) 막연한
  "use --base" 대신 tracking 설정·`--base`·`gk push --force` 등 상황에 맞는 해결법을 안내한다.

## [0.67.0] - 2026-06-05

### Fixed

- **`gk worktree remove`가 locked worktree를 제거하지 못하던 문제 수정.** `--force`는
  git에 `--force`를 한 번만 넘겨 dirty/untracked만 강제하고 lock은 그대로 둔다(git은
  `-f -f`를 요구). 그래서 잠긴 worktree를 gk의 어떤 경로로도 못 지웠고, TUI의 "locked
  → --force" 안내도 실제로는 동작하지 않았다. 이제 lock 이유에 담긴 pid의 생존을
  확인해, 이미 죽은(stale) 잠금은 `--force`로 unlock 후 제거하고, 아직 살아있는 잠금은
  거부하며 새 `--force-locked` 플래그로만 강제한다 — 실행 중인 worktree(예: 동작 중인
  claude agent)를 실수로 지우는 것을 막는다.

## [0.66.0] - 2026-06-05

### Added

- **`gk worktree init`이 중첩 모노레포 매니페스트를 감지한다.** 루트에 매니페스트가
  없는 모노레포(예 `mesh-explorer-web/{frontend,backend}`)에서 설치 명령을 0개
  제안하던 문제를 고쳤다. 루트에 매니페스트가 있으면 그대로 쓰고(workspace 가정),
  없으면 서브디렉토리를 제한 깊이로 스캔(`node_modules`·`.venv`·빌드 디렉토리 제외)해
  각 프로젝트의 설치 명령을 `cd <dir> && …`로 감싸 제안한다. 생태계 억제(uv.lock이
  requirements.txt를 누르는 식)는 디렉토리별로 적용된다.
- **protected 브랜치를 linked worktree로 가져갈 때 확인을 묻는다.** linked worktree
  안에서 `gk sw main`을 하면 main이 그 worktree에 갇혀 다른 worktree에서 쓸 수 없게
  되는데(거의 항상 실수), 이제 확인 프롬프트로 막는다. 비대화형 스트림에서는
  `--detach`(보기만)/`--force`(강제) 힌트와 함께 거부한다. 메인 worktree·`-c`·
  `--detach`·`--force`는 그대로 허용된다.

### Changed

- **`gk sw`가 worktree 점유를 별도 `WORKTREE` 칸으로 분리한다.** 다른 worktree에
  체크아웃된 브랜치가 `wt: ↑ origin/main`처럼 UPSTREAM 칸에 합쳐져 "upstream이
  worktree"인 것처럼 읽히던 표시를, 점유 worktree의 basename을 담는 전용 칸으로
  옮겼다. 덕분에 UPSTREAM은 순수 출처 기술자만 남는다. 점유된 브랜치가 하나도 없으면
  칸이 나타나지 않아 일반 repo는 기존 4칸 레이아웃을 유지한다.

## [0.65.0] - 2026-06-05

### Added

- **`gk worktree init`으로 worktree 환경을 부트스트랩한다.** 새 worktree에는
  tracked 파일만 들어와 `.env`·`node_modules`·`.venv` 같은 gitignore된
  per-checkout 상태가 빈 채로 남는데, 이를 `.gk.yaml`의 `worktree.init`에 선언한
  세 가지로 복원한다 — `link`(main worktree에서 `.env` 등 시크릿을 symlink해 한
  곳에서 관리), `copy`(worktree마다 따로 편집할 파일을 복사), `run`(`npm ci`·`uv
  sync` 등 이 체크아웃의 lockfile 기준으로 의존성을 재설치하는 명령). virtualenv는
  `pyvenv.cfg`·shebang에 절대경로가 박혀 있고 `node_modules`는 브랜치마다 lockfile이
  달라 link/copy하면 깨지므로, 둘을 link/copy 대상에 넣으면 경고하고 `run` 사용을
  권한다. 적용은 멱등이라 재실행 시 누락분만 고치므로 실패한 셋업 단계의 재시도로도
  쓰인다.
- **`gk worktree add --init` / `--no-init`.** worktree를 만든 직후 같은
  부트스트랩을 수행한다. 대화형 환경에서는 적용 여부를 묻고, `--init`/`--no-init`로
  프롬프트를 생략한다. 비대화형에서 플래그 없이 실행하면 아무것도 실행하지 않고
  `gk wt init`을 안내한다.
- **`worktree.init` 미설정 시 패키지 매니페스트 자동 감지.**
  `package-lock.json`·`pnpm-lock.yaml`·`yarn.lock`·`uv.lock`·`requirements.txt`·`go.mod`
  등을 생태계 우선순위(`uv.lock`이 `requirements.txt`를 억제하는 식)로 인식해
  설치 명령과 `.env` link 후보를 제안하고, `--save`로 `.gk.yaml`에 기록한다.
  `--dry-run`은 link/copy/run을 실행 없이 미리 보여준다.

## [0.64.0] - 2026-06-03

### Added

- **`gk log --behind` / `--ahead` upstream 미리보기.** 안 가져온 incoming 커밋은
  `gk log --behind` (=`HEAD..@{u}`), 안 푸시한 outgoing 커밋은 `gk log --ahead`
  (=`@{u}..HEAD`)로 한 명령으로 본다 — 기존 `--graph --cc --impact` 등 시각화와
  그대로 조합된다. `--fetch`를 같이 주면 미리 `git fetch <remote> <branch>`를
  돌려 카운트를 최신 origin 기준으로 맞춘다(기본은 페치 없이 빠른 경로). 두
  플래그는 mutually exclusive이고 upstream이 설정 안 된 브랜치에서는 `git
  branch --set-upstream-to=origin/<branch>` 힌트로 에러를 낸다.
- **`gk status`의 NEXT 힌트가 behind-only 상태에서 `gk log --behind`를 함께
  안내한다.** ↓N 상태에서는 통합 전에 무엇이 들어올지 미리 보는 게 자연스러운
  단계라, `gk log --behind   ·   gk pull` 두 선택지를 같이 보여준다 — 발견
  가능성을 높이면서 한 줄로 유지한다.

## [0.63.0] - 2026-06-02

### Added

- **`gk push`·`gk ship` 비밀정보 스캔 결과에 파일 경로 표시.** 탐지 결과가
  의미 없는 blob 줄 번호(`line 3170`) 대신 `[generic-secret]
  internal/config/app.go:42`처럼 파일 경로와 줄 위치를 함께 보여줘 어떤 파일에서
  걸렸는지 바로 찾을 수 있다. 줄 번호는 `git log -p` diff 블록 기준 상대값이라
  실제 소스 줄과 다를 수 있으나 파일 경로는 정확하다.

### Changed

- **비밀정보 스캔 마스킹을 키워드가 아닌 값 기준으로 변경.** `secret = "..."`
  같이 캡처 그룹이 있는 패턴에서 키워드 앞부분(`SECR****`) 대신 실제 값의
  앞부분(`dev-****`)을 마스킹해 보여줘, 걸린 값이 진짜 비밀인지 오탐인지 한눈에
  판단할 수 있다.

### Fixed

- **하이픈/언더스코어로 표기한 개발용 기본값 오탐 제거.** placeholder 필터가
  구분자를 정규화해 `change-me`·`dev_secret`·`insecure` 같은 분리 표기를
  인식하므로, `_FALLBACK_SECRET = "dev-insecure-secret-change-me"` 류의 개발용
  기본값이 더 이상 `gk push`를 막지 않는다.

## [0.62.1] - 2026-06-02

### Fixed

- **detached HEAD에서 `gk status`의 다음 작업 힌트 수정.** 브랜치에서 분리된
  상태(detached HEAD)일 때 NEXT 칸이 의미 없는
  `git branch --set-upstream-to=origin/<branch>`를 제안하던 문제를 고쳐,
  `gk switch <branch>` / `gk branch <new>`로 브랜치에 다시 붙도록 안내한다.

## [0.62.0] - 2026-05-30

### Added

- **Easy Mode 쉬운 한국어 도움말 전면 적용.** `output.lang`이 `ko`이고 Easy
  Mode일 때 `gk <명령> --help`가 명령 한 줄 설명·`Long` 본문·플래그 설명은 물론
  구조 라벨(사용법/옵션/다른 이름/사용할 수 있는 명령/공통 옵션)까지 비개발자가
  읽을 수 있는 쉬운 한국어로 바뀐다. 전 명령을 덮으며, 브랜치명 같은 고유 명사는
  그대로 두고 "~해요" 류의 친절체 없이 명사형 위주의 간결한 톤을 쓴다.
- **Easy Mode AI 응답·로컬 상태 안내의 쉬운 한국어화.** `gk ask`/`do`/`explain`
  등 AI 응답과 `gk status`의 로컬 상태 조언이 `upstream`·`staged` 같은 git 전문
  용어를 "원격(서버)"·"커밋 준비됨"처럼 풀어 쓴 평이한 한국어로 출력된다. 고유
  명사는 보존한다.
- **commit AI 분류에서 빌드·의존성·캐시 노이즈 제외 + `.gitignore` 제안.**
  `.gitignore`가 없어 `node_modules`·`__pycache__`·`.venv`·`*.db` 등 비소스
  파일이 변경 집합에 대량 유입되면 AI 분류 대상(scope)에서 제외한다. TTY에서는
  감지한 패턴을 `.gitignore`에 추가할지 제안해, 응답이 잘리던 근본 원인을 정리할
  수 있게 한다. `build`/`dist`/`target`/`vendor`처럼 진짜 소스일 수 있는 경로는
  건드리지 않는다.
- **`gk commit --include-noise`.** 위 노이즈 가드를 건너뛰고 빌드 산출물·의존성·
  캐시 파일까지 그대로 커밋에 포함한다. 가드 없이 작업하고 싶을 때 우회용.

### Fixed

- **`gk ask`가 diff 리뷰가 아닌 Q&A로 답하도록 수정.** 질문 의도와 무관하게 변경
  사항을 코드 리뷰하듯 답하던 문제를 고쳐, 질문에 대한 답을 직접 돌려준다.
- **`ai.lang` 미설정 시 `output.lang`을 따르도록 수정.** 기본값 `en`이 강제돼
  한국어로 설정해도 AI가 영어로 답하던 문제. 이제 `ai.lang`이 비어 있으면
  `output.lang`을 따르고, scaffold가 만드는 기본 설정에서도 `ai.lang`을 강제하지
  않는다.
- **classify 응답 잘림 시 명확한 안내.** 변경 파일이 너무 많아 AI의 JSON 응답이
  중간에 끊기면 `invalid character` 같은 파서 원문 오류 대신, 응답이 잘렸음을
  알리고 커밋을 나누거나 `ai.commit.max_tokens`를 올리라고 안내한다.

## [0.61.0] - 2026-05-29

### Added

- **`gk status --ai`의 AI 호출 디버그 로그.** `-d`로 실행하면 캐시 hit("no AI
  call", 캐시 키와 비우는 명령 포함)·miss를 구분해 찍고, 실제 질의 직전
  `querying provider=X model=Y`를 출력한다. 어떤 모델로 요청했는지, 혹은 캐시라서
  호출이 없었는지 즉시 확인할 수 있다. commit 경로의 기존 `provider=… model=…`
  로그와 짝을 이뤄, 명령마다 실제 사용 모델(`ai.commit.model` vs
  `ai.<provider>.model`)을 추적할 수 있다.

### Fixed

- **`--repo` 플래그가 repo-local `.gk.yaml`을 찾도록 수정.** config 탐색이 현재
  작업 디렉터리의 `git rev-parse`로 repo 루트를 구해 `--repo`를 무시했다. 그래서
  `gk --repo /other <cmd>`가 `/other`의 `.gk.yaml`이 아니라 cwd의 설정(또는 없음)을
  읽어, 그 repo의 로컬 오버라이드(`ai.commit.model` 등)가 조용히 누락됐다. 이제
  `--repo`가 가리키는 worktree 루트를 기준으로 `.gk.yaml`을 찾고, `--repo`가 없을
  때만 cwd 루트로 폴백한다.

## [0.60.0] - 2026-05-29

### Added

- **사용자 지정 AI provider 등록.** `ai.providers.<name>` 맵(또는 얕은
  `ai.<name>` 블록)으로 임의 이름의 OpenAI 호환 게이트웨이를 등록할 수 있다.
  `format` 필드가 wire 프로토콜(기본 `openai`)을 결정한다. 예: `provider:
  kiro-api` + `kiro-api: { format: openai, endpoint: ..., model: kiro/auto }`.
  내장 provider 이름에 묶이지 않고 사내 프록시나 멀티모델 게이트웨이를 그대로
  붙일 수 있다.

- **AI 명령별 모델 선택 — `--model` 플래그와 `ai.commit.model`.**
  `gk commit`/`do`/`ask`/`explain`/`changelog`에 일회성 `--model` 플래그가,
  설정에 `ai.commit.model`이 생겼다. 커밋 메시지 생성처럼 기계적인 작업엔
  저렴하고 빠른 모델을 쓰면서 채팅·조언 명령(`do`/`ask`/`explain`,
  `status --ai`)은 큰 `ai.<provider>.model`을 유지할 수 있다. 우선순위는
  `--model` > `ai.commit.model` > `ai.<provider>.model` > 어댑터 기본값이며,
  HTTP provider에만 적용된다(CLI provider는 자체 모델 선택을 따른다).

- **`gk branch clean --worktrees`.** worktree가 점유한 브랜치를 해당 worktree를
  먼저 제거한 뒤 삭제한다. 미커밋·미추적 변경이 있는(dirty) worktree는 git이
  강제 없는 제거를 거부하므로 건너뛰고 경고만 남겨, 작업이 유실되지 않는다.

### Changed

- **`gk branch clean`·`gk switch`가 worktree 점유 브랜치를 인지.** git이 삭제를
  거부하는(다른 worktree가 체크아웃 중인) 브랜치를 `[worktree]` 마커로 표시하고
  기본 선택에서 제외하며, `gk wt remove`로 정리하라는 안내를 띄운다. 이전에는
  후보에 올라가 삭제 시도 후 실패했다.

- **`gk switch` picker가 필터를 유지한다.** 삭제 등 액션으로 picker가 재진입할
  때마다 입력했던 필터가 풀려 전체 목록으로 돌아가던 동작을 고쳤다. 이제 필터로
  좁힌 상태가 유지되어 같은 부분집합을 이어서 정리할 수 있다.

- **브랜치 삭제 시 protected 브랜치 보호.** `gk switch`(`d`/`D`)와
  `gk branch clean`이 `main`/`master`/`develop` 등 protected 브랜치를 기본
  차단한다. 현재 체크아웃된 브랜치는 어떤 경우에도 삭제할 수 없고, protected
  브랜치는 `--force`(switch picker에서는 `D`)로만 지울 수 있다. `gk branch
  clean`에서는 `--force`를 줘도 protected가 자동 선택되지 않고 목록에서 직접
  체크해야 하므로, 배치(`--yes`) 실행이 `main`을 실수로 지우는 사고를 막는다.

## [0.59.1] - 2026-05-28

### Fixed

- **`gk resolve --ai`가 `ai:` 설정이 있는 환경에서 설정 로딩에 실패하던 회귀
  수정.** v0.58.0에서 추가된 `--ai` 플래그 이름이 top-level `ai` 설정 섹션과
  겹쳐, `config.Load`의 `BindPFlags`가 `ai` 섹션(맵)을 플래그의 bool 값으로
  덮어쓰면서 `'ai' expected a map or struct, got "bool"`로 죽었다. `.gk.yaml`
  이나 전역 설정에 `ai:` 블록이 있으면 `--ai` 없이 `gk resolve`만 실행해도
  재현됐다. 이제 이름이 설정 섹션(`ai`, `commit`, `push`, `pull`, `branch`,
  `output` 등)과 충돌하는 플래그는 pflag→viper 바인딩에서 제외한다 — 해당
  플래그는 config 오버라이드가 아니라 명령 로컬 스위치이기 때문이다.

## [0.59.0] - 2026-05-28

### Added

- **HTTP AI provider의 키를 설정 파일에서 지정 가능.** `ai.anthropic`,
  `ai.openai`, `ai.nvidia`, `ai.groq` 블록에 `api_key` 필드가 생겼다. 값이
  있으면 해당 provider의 환경변수(`OPENAI_API_KEY` 등)보다 우선하고, 비어
  있으면 기존처럼 환경변수로 폴백한다. 커스텀 OpenAI 호환 엔드포인트나 개인
  설정(`~/.config/gk/config.yaml`)에서 토큰을 직접 넣을 때 쓴다 — 평문 yaml에
  키가 남으므로 공유/커밋되는 설정에는 환경변수를 권장한다. `gk doctor --ai`는
  설정 키를 인증 소스로 인식하되 값은 출력하지 않는다.
- **`-d` 디버그 로그가 HTTP AI 호출을 계측한다.** nvidia/openai/groq/anthropic
  provider로 나가는 매 요청마다 `[debug +…] ai <provider> model=<model>
  (<소요시간>, <상태>)` 한 줄을 찍는다 — git subprocess 로그와 동일한 형식.
  어떤 provider·model이 얼마나 걸렸는지(타임아웃·에러 포함) `--ai` 호출의
  지연을 한눈에 볼 수 있다. 프롬프트·키·응답 본문은 출력하지 않는다.

## [0.58.0] - 2026-05-28

### Added

- **`gk resolve --ai` shortcut flag.** `--ai`는 `--strategy ai`의 설탕 문법으로,
  모든 충돌을 AI 프로바이더로 한 번에 해소한다. 모순되는 조합은 조용히 한쪽을
  고르지 않고 에러로 막는다 — `--ai --no-ai`와
  `--ai --strategy ours|theirs`는 모두 거부된다.

### Changed

- **`gk update`의 brew 경로가 cask 설치를 인식한다.** 실행 중인 바이너리가
  Caskroom 아래에 있으면 `brew upgrade x-mesh/tap/gk`에 `--cask`를 자동으로
  덧붙인다 — tap이 v0.55에서 formula → cask로 이전된 것과 일치한다. 이 처리가
  없으면 이전된 tap에 대해 `brew upgrade`가 낡은 v0.54 formula를 계속 잡았다.

## [0.57.1] - 2026-05-27

### Fixed

- **`brew install --cask` 사용자가 macOS Gatekeeper 때문에 `gk` 바이너리가
  설치 직후 휴지통으로 사라지던 문제 수정.** GoReleaser가 발행하는 cask에
  `postflight` 훅을 추가해 `#{staged_path}/gk`의 `com.apple.quarantine`
  확장 속성을 제거한다. macOS Sequoia(15+)에서 첫 실행 시 "확인되지 않은
  개발자" 모달이 한 번 뜰 수 있으나, 더 이상 바이너리가 자동 격리되지는
  않는다. 코드사인/공증 없이 unsigned CLI를 brew로 배포하기 위한 우회로,
  `install.sh`로 수동 설치한 경우와 `gk update`의 manual 분기에는 영향이
  없다.
- **`internal/cli` `TestFormatError_*`가 개발자의 `~/.config/gk/config.yaml`에
  따라 결과가 갈리던 테스트 격리 결함 수정.** non-Easy Mode의 `gk:` 접두
  출력을 검증하는 두 테스트가 Easy Mode를 명시적으로 끄지 않아,
  `output.easy: true`가 설정된 환경에서 항상 실패했다. `disableEasyForTest(t)`
  헬퍼를 도입해 두 테스트가 사용자 설정과 무관하게 동작한다.

## [0.57.0] - 2026-05-27

### Added

- **`gk prompt-info` opt-in signals.** New `--include=wip,dirty,ahead,behind,state`
  flag emits space-separated tokens (`wip`, `±N`, `↑N`, `↓N`, `!<state>`)
  alongside the existing worktree marker. JSON output grows matching opt-in
  fields. Each signal is gated because every one adds at least one extra git
  call per prompt render — pick what you need.
- **WIP chain grouping in `gk log` viz output.** Consecutive WIP commits (2+)
  are now bracketed with `┌│└` gutter glyphs. Singletons stay unmarked. A
  faint `┊ ~Nh gap` line appears between adjacent rows whose author times
  differ by 4h+ — commits are never collapsed, only the time discontinuity
  is surfaced.
- **`gk log --full` flag.** Suppresses the default subject-trim. Without
  `--full`, long subjects on narrow TTYs are truncated with a faint `…`
  instead of wrapping, which previously broke gutter and tag-rule alignment.
  Output to a pipe or file is never trimmed, so machine consumers still see
  the full subject.

### Changed

- **`gk log` scope tally now sums to the full commit count.** The header
  line (`scope: N commits · …`) previously listed only Conventional-Commits
  classifications; it now falls back to `wip` / `release` / `merge` /
  `other` for everything else, so the buckets add up to N.

## [0.56.0] - 2026-05-26

### Changed

- **Success messages now lead with a green `✓`.** `gk stash` (push /
  pop / apply / drop), `gk reset`, `gk switch`, `gk branch delete`,
  `gk branch set-parent` / `unset-parent`, `gk init`, `gk wip` /
  `unwip`, `gk undo`, `gk commit` (created / restored), `gk
  timemachine restore`, and `gk config init` now print a single
  consistent shape — `✓ <verb> <target>` — with the verb plain and
  the target in green. NoColor / CI captures degrade to plain text
  the same way the existing cell color helpers do.
- **Post-action `next:` / `also:` / `hint:` nudge lines are
  consistently styled.** Label dimmed, runnable command (`gk …` /
  `git …`) cyan, trailing `(meta)` annotation dimmed. Applies across
  `gk merge --into`, `gk forget`, `gk guard init`, `gk precheck`,
  `gk next`, `gk do`, `gk commit` (abort hint, WIP-chain skip hint),
  and `gk ai` (privacy gate). Advisory prose without an embedded
  command keeps the label dim and leaves the body unstyled.
- **`gk status` sync hints now expose the count in Normal mode.** The
  `try: gk push` / `gk pull` / `gk sync` lines pick up the `↑N` /
  `↓N` annotation the catalog had only been showing in Easy Mode.
  Same wording in EN and KO.

### Fixed

- **`gk merge --into` cleanup hint no longer leaks `%!(EXTRA
  string=…)`.** The i18n `hint.merge.into.cleanup_source` Normal-mode
  template carried fewer `%s` placeholders than the caller passed, so
  `fmt.Sprintf` appended the leftover argument as a visible error
  fragment. Fixed by aligning template and caller arg counts.
- **Same class of mismatch closed for `gk status` sync hints.**
  `hint.status.ahead`, `hint.status.behind`, and `hint.status.diverged`
  Normal-mode templates had 0 `%s` but the caller passed 1–2 counts.
  Currently masked by an upstream guard but a latent fmt leak waiting
  for the guard to change.
- **`gk precheck` ANSI sequences are now cell-safe.** Replaced raw
  `\x1b[0m` full-reset codes with the partial `\x1b[39m` / `\x1b[22m`
  resets the rest of the cell color helpers use, so they compose with
  table backgrounds without breaking the row highlight.

### Internal

- New shared helpers `successLine` / `successLinef` and
  `stylizeHintLine` / `stylizeHintLabel` / `stylizeHintCommand`
  centralize the success-and-hint formatting so future commands pick
  it up without re-inventing ANSI.
- `colorOff()` introduced so `cellGreen` / `cellCyan` / `cellFaint`
  honor both fatih/color's `NoColor` global and gk's `--no-color`
  flag. Test harnesses get a stable plain-text path either way.
- New `TestMain` in `internal/cli` forces `flagNoColor=true` for the
  whole package so substring assertions no longer race with sibling
  tests that toggle color state.

## [0.55.0] - 2026-05-26

### Added

- **`gk commit --force-wip`** bypasses the per-commit "already pushed"
  gate during the WIP-chain auto-unwrap, so a stack of save-point
  commits already on the remote can still be rewritten. A pre-reset
  stderr warning calls out that `git push --force-with-lease` is
  required afterward.

### Changed

- **`gk commit` now unwraps WIP-like chains on protected branches.**
  Previously `develop` / `main` / `master` / `trunk` short-circuited
  the chain detector outright, leaving stacks of `WIP(...)` commits
  unaddressed and the feature looking silently dead. The per-commit
  push detection (`git branch -r --contains`) remains the safety net,
  so already-pushed history is still left untouched by default.
- **Skipped WIP chains now surface a hint.** When the detector finds
  WIP commits but refuses to unwrap (already pushed, detached HEAD,
  merge commit, or `--no-wip-unwrap`), `gk commit` prints a one-line
  `hint:` after the `no working-tree changes to commit` line instead
  of staying silent.

## [0.54.0] - 2026-05-23

### Added

- **`gk refresh` (alias `gk re`)** fast-forwards your long-lived branches
  (main, develop) to their remote counterparts in one command, without leaving
  the branch you are on. Each tracked branch only fast-forwards to its own
  remote — never a cross-branch rebase — so it is safe on shared branches: a
  diverged branch is skipped with a hint instead of being rewritten. The list
  resolves from `refresh.tracked` in `.gk.yaml`, falling back to the repo's
  main plus develop/dev when unset.
- **`gk next --run` (`-r`)** executes the single top recommended next step
  after confirmation. The command comes from gk's deterministic action
  allowlist (never free-form AI output): gk-native commands re-execute the gk
  binary, git commands run directly, and risky or non-TTY cases are refused.
- **`gk review --base <branch>`** reviews the whole branch from its fork point
  (merge-base) so the base branch's own commits don't pollute the review.
- **`gk status --ai --json`** emits the structured status facts (branch,
  counts, recommended commands) for editors and scripts, with no provider call.

### Changed

- **`--ai` output is now advisory, not just a summary.** `gk review` returns
  severity-ordered, actionable findings (`path:line`, what is wrong, why, and a
  concrete fix); `gk status --ai` and `gk next` lead with a single RECOMMEND +
  WHY + ALTERNATIVE instead of a flat menu; `gk pr` opens with the key takeaway
  and adds Reviewer-focus and Risks-&-mitigations sections. The shared system
  prompt now coaches (prioritize, state trade-offs) rather than describe.
- **AI calls are bounded and cheaper to repeat.** Every AI command honours a
  per-call timeout and `max_tokens`, caches results by repository state under
  `.git/gk-ai-cache` (an unchanged tree reuses the answer), and Anthropic
  requests use prompt caching for the fixed system prompt. `gk review` and
  `gk changelog` `--format json` now emit real structured JSON instead of raw
  text, and the provider auto-detect order is unified across commands
  (anthropic → openai → nvidia → groq → gemini → qwen → kiro).
- **`gk status --ai` is grounded and guarded.** It can include the working-tree
  diff (`ai.assist.include_diff`), flags hard-to-undo commands in the answer
  with a caution footer, and in `mode: auto` skips the provider entirely when
  the tree is idle.

### Fixed

- **`gk commit` no longer drops files the AI classifier leaves out.** Files the
  model omitted from every group were silently skipped and never committed, so
  one run could miss changes and force a re-run. The classifier now ignores
  phantom paths the model invents and sweeps any uncovered file into a fallback
  group, so a single `gk commit` covers everything in scope.
- **AI privacy and remote policy now apply to every command.** The privacy gate
  redacts the actual commit diff sent to providers (previously only a summary
  was redacted); `ai.commit.allow_remote=false` is enforced across
  pr/review/changelog/ask/explain/do/status/merge, not just commit; and `gk do`
  is hardened — it re-checks the git subcommand allowlist at execution time,
  treats `rm`/`restore`/`checkout -- <path>`/`stash drop` as dangerous, and
  redacts repository context before it leaves the process.
- **`gk doctor --ai` reports accurately.** It honours configured provider
  endpoints, distinguishes "key set (validity not verified)" from "endpoint
  reachable", and surfaces a provider's stderr (auth/quota) instead of a bare
  "empty response".

### Removed

- **`ai.chat.safety_confirm`** — the config field was a no-op (dangerous
  `gk do` commands always require confirmation), so it was removed rather than
  imply a toggle that never worked.

## [0.53.0] - 2026-05-20

### Changed

- **The `gk switch` picker's action hotkeys (`n`/`d`/`D`/`f`/`r`) now work
  after filtering.** Typing in the `/` filter used to swallow every key, so
  once you narrowed to a branch the only move was Enter (switch). `Esc` now
  stages: the first press leaves the filter box but keeps the narrowed list,
  so the hotkeys act on the highlighted row; a second `Esc` clears the filter
  and restores the full list; a third (or `Esc` with no active filter) cancels
  the picker. `q` and `Ctrl+C` still cancel immediately from any state. This
  applies to every `TablePicker`-based prompt, not just `gk switch`.

## [0.52.0] - 2026-05-20

### Added

- **`gk switch <name>` now offers to track or create when the branch is
  missing**, instead of dead-ending on git's `invalid reference`. On a miss it
  checks the remote: if `<name>` exists there it offers to fetch and track it
  (default yes — the branch demonstrably exists upstream); otherwise it offers
  to create the branch from HEAD (default no, so a typo like `gk sw mian`
  doesn't silently spawn a branch). Off a TTY it prints the matching hint
  (`gk sw --fetch <name>` or `gk sw -c <name>`) rather than prompting.

## [0.51.0] - 2026-05-20

### Added

- **The `gk switch` picker's `r` (remotes) key now fetches when the view is
  stale.** Pressing `r` means "show me the remote", so cached refs that hide a
  teammate's just-pushed branch are a trap. `r` now refreshes first when the
  last successful fetch is older than 60s (or never happened), and toggles
  instantly otherwise — staying offline-friendly: a failed fetch reveals the
  cached branches with a warning rather than blocking. The subtitle shows the
  freshness (`fetched 3m ago`, `never fetched`, or `fetch failed`). Staleness is
  judged from FETCH_HEAD content, not just its mtime, so a failed fetch never
  masquerades as fresh.

## [0.50.1] - 2026-05-20

### Fixed

- **`gk switch` no longer echoes git's `git rebase --quit` advice when it fails
  mid-operation.** v0.50.0 added the `gk continue` / `gk abort` hint but left
  git's own (wrong for gk) suggestion in the error body, and the wrapped
  `ExitError` printed the stderr twice. When gk recognizes the in-progress
  operation, the message is now a single clean line
  (`cannot switch to <branch>: a <op> is in progress`) followed by the hint.

### Docs

- **`gk guard` help no longer claims a "graceful fallback" when gitleaks is
  absent.** Without gitleaks the `secret_patterns` rule is a no-op that emits an
  info note — it does not run a built-in scan. The old wording could read as if
  secrets were still being checked.

## [0.50.0] - 2026-05-20

### Changed

- **`gk reset <ref>` now targets `<ref>` instead of silently ignoring it.**
  Previously a positional argument was dropped, so `gk reset main` ran a
  destructive reset to the *current branch's upstream* while pretending to
  target `main`. The positional ref is now an alias for `--to` (and is
  rejected when combined with `--to` / `--to-remote`).

### Fixed

- **`gk reset` and `gk switch` now point at `gk continue` / `gk abort` when a
  rebase, merge, cherry-pick, or revert is in progress.** On a detached HEAD
  mid-rebase, `gk reset` used to suggest `gk switch` — a dead end, since git
  refuses to switch branches while rebasing — and `gk switch` leaked git's own
  `git rebase --quit` advice. Both now detect the in-progress operation (via
  `gitstate`) and suggest the two real ways out.

## [0.49.0] - 2026-05-18

### Changed

- **`install.sh` now defaults to `~/.local/bin` instead of `/usr/local/bin`.**
  The previous default required a writable system path or a `sudo`
  escalation, then fell back to `~/.local/bin` anyway — so the common
  outcome was an inconsistent install location across machines. The
  user-owned directory is now the default and needs no `sudo`; the
  `sudo` path remains only as a fallback when `GK_INSTALL_DIR` is
  overridden to a system path. The manual `tar` snippet in the README
  was updated to match (`tar -xz -C ~/.local/bin`, no `sudo`).

## [0.47.0] - 2026-05-13

### Added

- **`gk prompt-info --format=segment` for unified prompt labels.** Emits
  `<repo>/<branch>` inside any git repo (and empty outside), designed to
  replace starship's `$directory` + `$git_branch` with a single, dedup-
  friendly segment. The JSON payload also gains a `repo` field on the
  same schema so prompt frameworks that compose their own segments can
  pull the project name without an extra `git rev-parse` round-trip.

- **`make install-gk` / `make uninstall-gk` Makefile targets.** Installs
  the dev build as the canonical `gk` (shadowing the Homebrew binary
  when `~/.local/bin` precedes `/opt/homebrew/bin` in `$PATH`). Wraps
  `make install INSTALL_NAME=gk` so the install logic stays in one
  place. The default `make install` still writes `gk-dev` to keep
  outside contributors safe from accidentally overriding Homebrew.

### Changed

- **`gk status` BRANCH header now identifies the project.** The header
  is prefixed with the repo name (`gk · main`) so captures and logs
  shared elsewhere carry their project context. The `@ <wt-name>`
  annotation is suppressed when it matches the current branch — the
  common case under `~/.gk/worktree/<repo>/<branch>` — and the `wt:`
  path line condenses `$HOME` to `~`.

- **`gk prompt-info` plain output collapses redundant worktree names.**
  When the worktree directory equals the current branch name, the
  output is now `wt` instead of `wt:<name>`. The branch name is already
  next door in the prompt, and `wt:improve-ux` next to a branch segment
  of `improve-ux` was triple-displaying the same token across cwd,
  branch, and worktree marker. The `wt:<name>` form is retained when
  the worktree directory disagrees with the branch (rare but worth
  surfacing).

### Internal

- `--path-format=absolute` (git 2.31+) hardens `detectPromptInfo` and
  `detectRepoName` against cwd vs `runner.Dir` drift, replacing a
  fragile `filepath.Abs` that silently resolved against process cwd
  instead of the runner's working directory.

- Format dispatch in `prompt-info` split out as `formatPromptInfo` so
  table-driven tests can exercise `plain`, `segment`, `json`, and
  unknown-format paths without spinning up a real git repo per case.

## [0.46.0] - 2026-05-13

### Added

- **`gk prompt-info` for shell prompt integration.** Emits a compact
  worktree indicator suitable for prompt themes (starship, p10k, plain
  zsh). Plain output is `wt:<basename>` inside a linked worktree and
  empty in the primary worktree or outside a repo, so PS1 stays clean
  in the common case and flags non-primary sessions when it matters.
  `--format=json` returns `{linked, name, path, branch}` for prompt
  frameworks that consume structured segments. Detection compares
  `git rev-parse --git-dir` against `--git-common-dir` (~30ms per call),
  fast enough for prompts that re-render on every keystroke; a `chpwd`
  cache pattern is documented for zero-overhead integration.

### Changed

- **`gk sw <branch>` blocked by another worktree now offers both paths.**
  The previous hint surfaced only `gk worktree remove` — destructive,
  and the wrong answer when the user just wants to use the branch.
  The hint now shows two options: `work on it there → cd <path>` and
  `bring it here → gk worktree remove <path>`. Dirty worktrees steer
  toward the cd path until the work is committed or stashed. The
  picker keeps its smart-handoff subshell flow, since selecting a
  locked branch in the picker is a clearer "take me there" signal.

- **`gk status -vv` surfaces other worktrees with cd-able paths.** The
  BRANCH block gains a `worktrees: <branch> @ <path>` listing (one per
  other linked worktree, HOME abbreviated to `~`). Gated behind `-vv`
  because the same information is intended to live in the shell prompt
  via `gk prompt-info` — surfacing it on every `gk st` would just be
  duplicate noise. Detached worktrees show `(detached)` in place of
  the branch name.

## [0.45.1] - 2026-05-11

### Added

- **`gk sw --fetch` and picker `f fetch` update remote branch refs before switching.**
  Remote-only rows still come from cached `refs/remotes/*` for fast startup,
  but users can now refresh from inside the switch UX instead of exiting to
  run `git fetch`. The fetch is scoped to the configured remote, prunes stale
  remote-tracking branches, skips tags and submodules, and opens/reopens the
  picker with remote rows visible. Direct usage such as
  `gk sw --fetch feat/new-remote-branch` also works when the branch was just
  created upstream. The switch filter also searches hidden remote-only rows,
  so `/ tmux` can surface `origin/tmux` even before pressing `r`.

## [0.45.0] - 2026-05-11

### Changed

- **`gk worktree list` and the `gk wt` TUI gain `gk sw`-style columns.**
  The legacy three-column layout (`PATH | SHA | BRANCH`) skipped the
  two questions you actually ask when juggling worktrees: where this
  branch came from, and how far it has drifted. The list now renders
  `BRANCH | SOURCE | DIFF | AGE | PATH | FLAGS`, with `★` marking the
  worktree the invocation runs from. `SOURCE` shows `⇄ <upstream>` when
  an upstream is tracked, otherwise `from <parent>@<sha>` — the fork
  point resolved through the same `branchparent` machinery that feeds
  `gk sw`. `DIFF` mirrors the upstream `↑X ↓Y` pair, `AGE` carries the
  compact `5m`/`2h`/`10d` last-commit ribbon, and long paths get a
  middle ellipsis with the basename preserved so the worktree name
  stays readable on narrow terminals. Inside the TUI the SOURCE cell
  uses the in-cell colour helpers (`cellCyan`, `cellFaint`) instead of
  fatih's `\x1b[0m` full-reset variants, so the cursor-row purple
  highlight bar no longer tears mid-cell on the active row. Global
  mode (`gk wt -g`) keeps the previous layout — cross-repo branch
  metadata is out of scope for the cross-project picker.

## [0.44.0] - 2026-05-11

### Changed

- **`gk status -v` now renders a dedicated BRANCH section.** The legacy
  rich-mode path extracted the first line of the captured body and
  shoved it into the section's summary slot, where dim wrapping at the
  section chrome collided with embedded bold/colour escapes — branch
  names regularly disappeared from the section the heading was named
  after, leaving stragglers like `█ BRANCH 22m abc1234` visible without
  any branch identity. A new `renderBranchSection` writes the branch
  line as the section body with full control over styling, and surfaces
  three identity hints the legacy renderer never had: the current
  worktree (`@ <name>` + `wt: <path>`) when running from a linked
  worktree, and the fork parent (`← <branch>`) resolved through
  `branchparent` so per-branch metadata wins over `origin/HEAD`. Both
  annotations are suppressed on the primary worktree / trunk to keep
  the common case terse; detached HEADs render as `⚠ detached at <sha>`.

## [0.43.0] - 2026-05-11

### Changed

- **`gk update` no longer hits the GitHub REST API on the happy path.**
  `brew` and `go-install` installs now short-circuit before any network
  call — both have their own version resolution, so the banner-only
  `current → latest` round-trip was burning the 60 req/hr anonymous
  quota for nothing. Manual installs (and `--check` / `--to`) resolve
  the latest tag from `https://github.com/x-mesh/gk/releases/latest` via
  the standard 302 redirect (the trick `install.sh` already uses); the
  api.github.com JSON endpoint is kept as a quiet fallback for proxied
  environments. Result: `gk update` from a brew install no longer fails
  with `403 rate limit exceeded`.

- **`gk status --watch` is now flicker-free and interactive.** The
  legacy `\033[H\033[2J` clear-then-paint loop produced a visible blank
  flash on every tick. Watch mode now runs as a bubbletea program
  against the alt-screen with full-frame buffered redraws — visually
  identical content costs zero repaint bytes. Adds a header status line
  (`gk watch · every 2s · last 14:23:01 · ● just changed · [keys]`) and
  live keyboard controls: `r` force refresh, `p` / `space` pause,
  `+` / `-` double / halve interval (clamped to `[250ms, 60s]`),
  `q` / `esc` / `Ctrl-C` quit. Lines that are new in the latest frame
  get a cyan `▎` left-gutter marker for ~1.5s after each transition so
  the eye lands on *what* changed; the 2-column gutter is reserved
  unconditionally so the body never shifts horizontally when the pulse
  drops. Hash equality runs on the ANSI-stripped, line-trimmed canonical
  form, so styling reorders no longer fire false-positive pulses.
  Non-TTY stdout (pipes, CI, redirection) keeps the legacy scroll-style
  reprint so `gk status --watch | tee log` still works. Set
  `GK_WATCH_DEBUG=1` to dump the four most recent normalized frames to
  `/tmp/gk-watch-frame-{0..3}.txt` for diagnosing rare false-positive
  pulses.

## [0.42.0] - 2026-05-11

### Changed

- **Rich-mode `gk status` no longer wraps sections in single-line boxes.**
  The legacy box renderer padded each line to a fixed width, which
  misaligned with wide-character content (한글, emoji, coloured glyphs)
  and pushed the right wall onto the next row on narrow or resized
  TTYs. Sections are now framed with a coloured `█` bar (default) or
  bracketed by horizontal rules, neither of which depends on body
  width. Choose between the two via `status.layout: bar | rule` in
  `.gk.yaml`; `bar` is the default. The `gk status -v` rich output
  also gains an inline title-row summary so the headline ("main →
  origin/main · ↑3 ↓0", "53 commits last 7 days", etc.) reads
  immediately without descending into the body.

- **`gk doctor` adopts the same rich-mode section UI.** Environment /
  Repository state / Summary now render as bar sections, with per-section
  pass/warn/fail counts hoisted into the title row and a severity-aware
  Summary chrome (orange when anything fails, mustard for warnings,
  olive when clean).

- **`gk pull` blocked / paused / diverged banners share the section
  vocabulary.** The diverged-refusal hint splits into DIVERGED + PICK
  ONE bar sections, and the in-progress / paused-conflict banners
  expand into PAUSED (or BLOCKED) + RESOLVE + optional BACKUP /
  AUTOSTASH sections. Conflict file lists and the inline conflict
  preview are captured into the parent section's body so they sit
  inside the diagnosis frame.

- **`gk merge` AI / local plan render as MERGE PLAN + VERDICT
  sections.** The target → current direction and conflict count live
  in the title's summary slot; the AI body keeps its
  SUMMARY / RISK / INSPECT / NEXT inline labels but is wrapped in a
  bar frame, and the trailing verdict is its own section whose chrome
  reflects the severity (orange when conflicts/HIGH risk, mustard for
  moderate, olive when clean).

- **`gk sync` STALE BASE warning and SYNCED result use bar sections.**
  Streaming progress lines (`fetching origin/main`,
  `integrating main into feature ...`) stay flat — only the diagnostic
  warning and the final result block carry section chrome.

- **`gk diff` per-file headers use horizontal-rule sections.** The
  legacy 60-char `─` separator is now a `── path ──` rule with
  status-tinted chrome (added → olive, deleted → orange, renamed/copied
  → violet, mode-only → faint).

- **`gk worktree list` gains a section header.** New
  `WORKTREES   N entries · M detached · K locked` summary above the
  table; the table body itself is unchanged.

### Added

- **`status.layout: bar | rule` config option** for rich-mode framing.
  Defaults to `bar`. Ignored when `status.density` is `normal`. Both
  layouts are independent of body width, so wide characters in branch
  names, file paths, or status badges no longer push the chrome out
  of alignment.

- **`status.density` and `status.layout` are now documented in
  `docs/config.md`** with their full value tables.

- **`internal/ui` section helpers** — `RenderSection`,
  `RenderNextAction`, `SectionColor`, plus intent-named colour vars
  (`SectionInfo`, `SectionCaution`, `SectionDiverged`, `SectionHealth`,
  `SectionAction`, `SectionMuted`) and a `KeepCase` opt for paths /
  proper nouns. Reused by status, doctor, pull, merge, sync, diff,
  and worktree so the same section name always means the same colour.

### Internal

- Removed the legacy `renderBox` / `renderNextActionBlock` helpers
  (~120 lines) and the `visibleWidth`-based padding logic that
  misaligned with wide characters. Replaced by `internal/ui/section.go`
  whose chrome is independent of body width.
- Refactored `renderActivityHeatmap` to return
  `(lines, total, ok)` so the total can be hoisted into the section's
  summary slot rather than stitched into the sparkline string.
- 18-case golden test suite for `internal/ui/section.go` covering
  bar / rule layouts, summary slot variants, NoColor, KeepCase, and
  a regression for body-width chrome bleed.

## [0.41.1] - 2026-05-10

### Fixed

- **`gk switch` no longer panics after an empty filter result.** The
  built-in table picker now normalizes a stale negative cursor before
  selecting a row, so filtering branches down to zero matches and then
  selecting a restored match no longer trips an `index out of range [-1]`
  panic.

### Internal

- **Diff color tests now work under `NO_COLOR=1` environments.** The
  test-only `forceColor` helper clears `NO_COLOR` before asserting ANSI
  output, so local shells and CI jobs that export the standard opt-out
  variable no longer fail unrelated release verification.

## [0.41.0] - 2026-05-09

### Added

- **`gk doctor --ai` flag.** Probes optional AI provider integrations
  (anthropic / openai / nvidia / groq API keys, gemini / qwen /
  kiro-cli binaries) without enabling the rest of `--verbose`. The
  existing `--verbose` flag still includes the AI rows, so `--ai`
  is the focused alias for users who only care about provider
  status.
- **Actionable hints on `gk pull` fetch failures.** When the
  underlying `git fetch` errors out, gk now rewrites the message
  with a copy-paste fix tailored to the failure mode: missing
  remote → `git remote add`; wrong remote URL → `git remote set-url`;
  remote ref not found → `git fetch <remote>` plus `gk pull --base`;
  permission/auth → credentials guidance; DNS/timeout → network
  hint with the raw `git fetch` command. The hint flows through
  `WithHint`, so `--json` clients see it in the `hint` field too.

### Changed

- **`gk status` verbose summary now reflects remote state.** The
  refs row used to always say `local refs · pass --fetch to refresh
  upstream`, even on a brand-new repo with no remote configured. It
  now reports `no remotes · add a remote before pull/fetch` for
  fresh repos and `local refs · set upstream or pass --fetch after
  choosing a remote` when a remote exists but the current branch
  has no upstream.

### Internal

- **`internal/cli/remote_hint.go`** centralizes the
  `git remote` / `git remote get-url` lookups shared by the new
  `gk pull` fetch-failure hint and the `gk status` refs summary.
- **`internal/diff/json_test.go`** adds a defensive `return` after
  `t.Fatal` so staticcheck (SA5011) no longer reports a possible
  nil dereference on the post-guard `len(dj.Files)` access.

## [0.40.0] - 2026-05-09

### Added

- **`gk next` command — plain-language status explanation.** Direct
  entry point for "what should I do now?". The assistant receives
  structured repo facts (branch, upstream, ahead/behind counts,
  conflict counts, short path preview) and returns a short plan plus
  recommendations drawn from gk's precomputed safe-command list. It
  does not receive patch contents. Falls back to a local rule-based
  plan when no AI provider is available. `--provider` and `--lang`
  override `ai.provider` / `ai.lang` for a single invocation.
- **`gk status --ai` flag.** Appends an AI explanation of the current
  state and next safe actions to the compact status output, using the
  same fact-only prompt as `gk next`. Not supported with `--json`
  (errors with a pointer to `gk next`) or `--watch`. `--provider` /
  `--lang` overrides mirror the rest of the AI surface.
- **`ai.assist` config section.** New `mode` (`off` | `suggest` |
  `auto`) controls whether AI help is attached to existing commands;
  `status` gates the `gk status` surface; `include_diff` is reserved
  for future richer prompts (the status assistant currently sends
  facts only, never patch contents).

## [0.39.1] - 2026-05-08

### Fixed

- **`gk st` cross-worktree scan now runs probes in parallel** instead
  of serially. Previously each non-current worktree triggered a
  synchronous `git rev-list --left-right --count` call, so a five-
  worktree repo could blow past the 50ms status latency budget. The
  scan now dispatches probes through a bounded worker pool (cap 4),
  preserving result order so the rendered hint is deterministic.
- **`easy.Engine.effectiveHints` no longer rebuilds the fallback
  HintGenerator on every call.** The disabled-mode path used to
  allocate a fresh `i18n.Catalog` and `EmojiMapper` per hint emission;
  it now caches the synthesized generator behind `sync.Once` so
  repeated `MergeIntoNextHint` / `PushSummaryHint` /
  `StatusCrossWorktreeHint` calls reuse the same instance.

### Internal

- **`git.FakeRunner.Run` is now thread-safe.** v0.39.0's parallelized
  cross-worktree scan exposed an unguarded `Calls` slice append in
  the test fake; a `sync.Mutex` now protects the recorder.
- **Tests added for v0.39.0 surface** flagged by post-release review:
  `gk push --json` schema (ahead and up-to-date cases), disabled-mode
  fallback for the three new `Engine` hint methods, and Easy Mode
  variants for all six new i18n keys (en + ko, with a regression
  guard against legacy emoji creeping back in).

## [0.39.0] - 2026-05-08

### Changed

- **`gk merge --into <branch>` prints next-step hints after a successful
  merge.** Both the worktree-bypass path (added in v0.38.0) and the
  worktree-delegated path now append `next: gk push --from <receiver>`,
  plus `also: gk branch delete <source> (fully merged)` when the source
  is fully merged into the receiver. Hints come from the i18n catalog
  (Korean and English shipped) and render in normal mode, not just Easy
  Mode.
- **`gk push` appends a one-line summary** matching other gk commands:
  `pushed N commit(s) to origin/main (abc1234)`, or
  `up-to-date with origin/main (abc1234)` when nothing was uploaded.
  Git's raw output stays above the summary so CI parsers and scripts
  that key off `To <url>` or `<old>..<new>` keep working. A new
  `--json` flag emits `{remote, branch, ahead, head}` instead and
  suppresses git's text output for automation. The ahead-count is
  computed via `git rev-list --count` before the push; if that call
  fails, gk falls back to ahead=0 instead of aborting.
- **`gk st` cross-worktree hint.** When the current worktree is in sync
  and clean, status no longer ends on a "nothing to do" placeholder.
  It scans the other worktrees in the repo and lists up to three with
  pending work (`worktree feat/x: ↑3  ·  worktree feat/y: ↓2  ·  +N more`),
  or prints `all clean across N worktree(s)` when every one is idle.
  Detection is divergence-only (`HEAD@{upstream}...HEAD` per worktree);
  dirty-tree checks are skipped to stay within the status latency budget.
  Per-worktree git failures drop silently so one broken upstream cannot
  blank out the whole hint.

## [0.38.0] - 2026-05-08

### Changed

- **`gk merge --into <branch>` no longer requires the receiver branch to
  be checked out in some worktree.** Previously the command refused with
  `no worktree has branch "X" checked out` whenever `git worktree list`
  did not show the receiver, forcing users to materialize a worktree
  even for routine "land my branch on local main" flows. The receiver
  is now updated directly in two cases:
  1. **Fast-forward** (receiver is an ancestor of the source) — runs
     `git update-ref refs/heads/<receiver> <source>` with no merge
     commit, no worktree, no working-tree mutation.
  2. **Non-fast-forward, conflict-free** — builds the merge tree with
     `git merge-tree`, packages it via `git commit-tree` (two parents:
     receiver, source), then `update-ref`. The receiver advances by one
     merge commit without any worktree being touched.

  Conflicts still require a worktree to resolve interactively, so when
  the precheck reports conflicts gk refuses with a hint pointing at
  `gk worktree add <path> <receiver>`. `--squash` is also gated to the
  worktree path for now (the in-memory squash variant is implementable
  but out of scope for this change). When the receiver *does* have a
  worktree, behavior is unchanged — the existing worktree path runs.

## [0.37.1] - 2026-05-06

### Fixed

- **`gk resolve` no longer refuses to help when the only signal is
  unmerged paths.** `git stash apply`, `git apply --3way`, and a few
  partial-reset paths leave unmerged stages in the index *without*
  writing any of the in-progress op markers (`MERGE_HEAD`,
  `rebase-merge/`, `CHERRY_PICK_HEAD`, etc.) that
  `gitstate.Detect` keys off. The previous gate fired before file
  collection and turned that exact case into a dead end —
  `gk pull`'s new pre-flight pointed users at `gk resolve`, only for
  `gk resolve` to claim "no merge/rebase/cherry-pick conflict in
  progress". Resolver now collects unmerged files first; falls back
  to the "merge" op type when the marker is missing; rejects only
  when both signals are absent (with an updated message that names
  the unmerged-paths half of the gate).
- **`guardWorkingTreeReady`'s remediation hint adapts to whether an
  op is actually in progress.** When `MERGE_HEAD` / rebase-merge /
  CHERRY_PICK_HEAD is set, the hint suggests
  `git merge|rebase|cherry-pick --continue|--abort` as before. When
  none is — the stash-apply case above — it suggests
  `git add <files> && git commit` and `git checkout -- <files>`
  instead, so users following the printed advice don't hit
  `fatal: No rebase in progress`.

## [0.37.0] - 2026-05-06

### Fixed

- **`gk pull` / `gk sync` / `gk merge` no longer mask the real cause
  of a stash failure when the working tree has unmerged paths.** On
  git 2.43, `git stash push` rejects an unmerged tree by exiting 1
  with an empty stderr, so callers that prompted for "stash &
  continue" first surfaced a meaningless `stash push: : exit code 1`
  several seconds after the user committed to the action. The three
  commands now run a `guardWorkingTreeReady` pre-check immediately
  after the dirty probe and refuse outright with a hint that names
  the conflicted files plus the right remediation
  (`gk resolve` / `git rebase --continue` / `git rebase --abort`).
  This is the case `gk doctor` already caught as a FAIL row — the
  pull/sync/merge surfaces now align with that diagnosis instead of
  re-discovering it after a wasted prompt.

### Changed

- **Stash-failure hints are now generated from live repo state
  instead of a fixed string.** When `git stash push` does fail past
  the new pre-check (race conditions, sparse checkouts, partial
  clones), `diagnoseStashFailure` walks the repo and picks the
  highest-priority cause it finds: stale `index.lock`, unmerged
  paths, or an in-progress rebase/merge/cherry-pick/bisect/revert.
  Falls through to a "reproduce directly with `git stash push -m
  gk-debug`" pointer when nothing distinctive is detected. Replaces
  the previous one-line `git failed to write the index. run gk
  doctor to inspect (lock file? in-progress merge?)` placeholder.

## [0.36.0] - 2026-05-06

### Changed

- **`gk doctor` baseline output is quieter and more honest.** The
  `fzf` row was removed — gk hasn't shelled out to the `fzf` binary
  since the bubbletea-based `TablePicker` shipped, so warning users
  to install it was misleading. The seven AI-integration rows
  (`anthropic`/`openai`/`nvidia`/`groq` API keys, plus the
  `gemini`/`qwen`/`kiro-cli` binaries) now surface only under
  `gk doctor --verbose`, leaving the default report focused on
  issues that actually block gk. On a typical machine this drops
  the WARN count from ~13 to ~4.

### Internal

- **Picker plumbing dead-code purge.** The unused `FzfPicker`,
  `FzfAvailable`, `writePreviewMap`, and `shellQuote` symbols in
  `internal/ui` were removed and `internal/ui/fzf.go` renamed to
  `picker.go` to match what is left (the shared `PickerItem` /
  `Picker` types and `FallbackPicker`). Stale `FzfPicker` mentions
  in `internal/cli/switch.go`, `internal/cli/worktree.go`, and
  `internal/ui/table_picker.go` doc comments now point at
  `FallbackPicker`. Drops a never-callable nil check from
  `internal/ui/formatter_test.go` so `staticcheck` stays clean.

## [0.35.0] - 2026-05-06

### Added

- **`gk forget --analyze --json`** for CI / dashboards. Single JSON
  document with `entries[]` (path, unique_blobs, total_bytes,
  largest_bytes, in_head) plus aggregate `total_bytes` and
  `history_only_bytes`. Skips the human header / footer / next-steps
  block when `--json` is set. Stable shape — new fields may be added
  but existing keys never change meaning.

- **`gk forget --analyze --sort <mode>`.** `size` (default) keeps the
  prior ranking; `churn` ranks by unique-blob count, surfacing
  rewrite-heavy paths whose individual blobs are small but whose
  cumulative weight matters (lock files, generated outputs); `name`
  is alphabetical for stable diffs across runs. Tie-breakers always
  fall back to alphabetical so identical inputs render identically.

- **`gk forget --analyze --interactive` / `-i`.** Multi-select picker
  built on the same `internal/ui.MultiSelectTUI` that powers branch
  pick. Toggle with space, enter to continue, esc to cancel. The
  chosen paths are fed straight into the standard rewrite pipeline,
  so the existing dirty-vs-target gate, backup ref, and
  confirmation prompt all still fire — interactive mode adds nothing
  destructive on its own; it just narrows the target list. Requires
  a TTY; non-TTY invocations surface a clear hint instead of
  silently dropping into a different mode.

  Each picker row reuses the path-truncation logic from the bar
  renderer so deeply nested paths stay readable, and the
  `(history-only)` marker is inlined so users can spot the
  highest-leverage rows during selection.

### Changed

- `forget.Audit` gained a `SortMode` parameter (was implicitly
  size-descending). Callers in tree updated; the new `ParseSortMode`
  helper turns the CLI flag string into the enum.

### Added

- **In-bar labels for `gk forget --analyze` output.** Each row now
  reads as a single line where the label (path / blob count / size /
  history-only flag) sits on top of a coloured background that covers
  exactly the entry's share of the heaviest entry. Same idea as `htop`
  CPU bars or `du-dust` size bars: length is the ratio, the text on
  top is always parseable. History-only buckets get a warm red
  background; live entries get navy blue.

  New `--bar=auto|filled|block|none` flag (default `auto`):
  - `auto`: filled on a colour TTY, plain on pipes / `--no-color` /
    redirects (so `gk forget --analyze | grep` stays clean).
  - `filled`: force the in-bar-label style even when stdout is not a
    detected TTY — useful for screenshots.
  - `block`: keep the label as plain text and append a sub-cell-
    precision block-glyph bar (`█▉▊▋▌▍▎▏░`) in a separate column.
    Survives monochrome terminals where backgrounds are not
    distinguishable.
  - `none`: original plain text rows.

  Other improvements alongside:
  - **Path truncation** — long paths are abbreviated mid-string with a
    `…` so the bar column stays aligned (`rca-database/.../pg_wal/000…0009`).
  - **Footer summary** — total bytes shown across visible buckets and
    history-only subtotal, so the user can size the long tail at a
    glance.
  - Terminal width is auto-detected via `golang.org/x/term`; falls
    back to 100 columns when the size lookup fails.

  Lipgloss does the rendering, mirroring `gk status -v` and other
  rich-mode surfaces. Colour is suppressed automatically when stdout
  is not a TTY, so piping the audit output into another command does
  not leak ANSI escapes.

## [0.33.0] - 2026-05-06

### Added

- **`gk forget --analyze` repo-wide audit fallback.** When `--analyze`
  is invoked with no positional targets and no `.gitignore`-derived
  auto-detect hits, gk now switches into an explore-the-landscape
  mode that scans every reachable object on every ref and prints the
  heaviest path buckets:
  - `--depth N` (default 1) groups results by the first N path
    segments. depth=0 lists individual files; depth=2 walks one level
    inside top-level dirs.
  - `--top N` (default 20) caps the result set, sorted by total
    bytes descending.
  - Each row shows `unique blobs / total / largest`, plus a
    `(history-only)` flag when the bucket no longer exists in HEAD —
    those are the highest-leverage forget targets because removing
    them from history reclaims space without affecting current work.
  - Streams `git rev-list --all --objects | git cat-file
    --batch-check` so even multi-million-object repos do not
    materialise the listing in memory.
  - The post-output hint walks the user from "I see what's heavy" to
    a concrete `gk forget --analyze <path>` (exact reclaim estimate)
    or `echo path/ >> .gitignore && gk forget` (rewrite).
  - `--analyze` no longer requires `git-filter-repo` on PATH because
    audit is read-only; the binary check moves into the rewrite
    branch only.

  Targeted `gk forget --analyze <path>` is unchanged.

## [0.32.2] - 2026-05-06

### Fixed

- **`gk forget` rejected the workflow it was designed for.** Adding a
  live-data directory (e.g. a PostgreSQL `pg_data/` checkout) to
  `.gitignore` and running `gk forget` aborted with
  `working tree has uncommitted changes; commit or stash first`,
  because the same files the user wanted to delete from history were
  flagged as M/D in `git status`. Telling the user to "stash first" is
  exactly wrong: the changes were going to be erased anyway.

  Fix: split the dirty-tree gate from the structural gate. Rebase /
  merge / cherry-pick still hard-block. Dirty entries are partitioned
  by location:
    - paths inside any forget target → ignored (filter-repo will erase
      them);
    - paths outside any target → still abort, with a hint surfacing up
      to five offending paths and suggesting commit/stash/narrow-target
      remediation.

  New `--force-dirty` flag lets users override the outside-target gate
  when they have reviewed the loss; filter-repo will reset those
  changes. The interactive review and backup steps are unchanged.

  `pathUnderAny` matches a target with or without a trailing slash and
  treats it as a directory cover, mirroring filter-repo's own path
  argument semantics.

## [0.32.1] - 2026-05-06

### Fixed

- **`gk pull` and `gk sync` could fail with "No stash entries found"
  after auto-stashing a dirty tree.** Trigger: the working tree was
  dirty for a reason `git stash push` silently skips by default —
  submodule pointer mismatch or a file-mode-bit-only diff. In those
  cases stash push exits 0 with `No local changes to save` printed to
  stdout, but our pre-check (`git status --porcelain -uno`) already
  considered the tree dirty, so the caller marked the stash as
  successful and tried to pop it minutes later, after fetch had
  finished. The pop blew up with the misleading "No stash entries
  found" error.

  Fix: a new `stashIfChanged` helper compares `refs/stash` before and
  after the push and reports the actual outcome. When stash created
  no entry, callers skip the pop and emit a debug line identifying
  the most likely cause via `describeDirtyButNotStashed`, which
  inspects `git submodule status` for `+`/`-` lines and `git diff
  --raw HEAD` for mode-bit changes. Applied at all four `git stash
  push` call sites: `gk pull --autostash`, `gk pull` interactive
  prompt, and the two `gk sync --autostash` paths.

  In practice this turns the most common failure mode after
  `gk sw <remote-only-branch>` (where the new branch's submodule
  pointer differs from the prior branch's) from a confusing pop
  error into a clean no-op with an actionable hint.

## [0.32.0] - 2026-05-06

### Added

- **`gk forget --analyze`.** Walks `git log --all --raw` for each target,
  collects unique post-image blob OIDs, and pipes them through
  `git cat-file --batch-check` so the cost of a forget can be estimated
  without rewriting anything. Output reports per-path unique blob count,
  total bytes, and largest single blob, plus a grand total. Implies
  `--dry-run`. Useful for asking "is the rewrite worth it?" before
  paying the SHA-churn tax.
- **`gk forget --keep <glob>` exclusions.** Repeatable flag using
  `filepath.Match` syntax (the same dialect as `ai.commit.deny_paths`).
  A keep pattern matches the path itself or any parent directory, so
  `--keep db/keep` strips `db/keep/seed.sql` and everything beneath it.
  Invalid patterns surface a clean diagnostic up front instead of
  silently failing to match.

### Changed

- **Forget backup refs are now shaped as
  `refs/gk/forget-backup/<branch>/<unix>`** (one ref per source
  branch/tag, with tags written as `tag-<name>`). The previous
  `refs/gk/forget-backup/<unix>/refs/heads/<name>` shape did not match
  the gitsafe `<kind>-backup/<branch>/<unix>` grammar, so backups were
  invisible to `gitsafe.ListBackups` and to `gk timemachine list`.
  The flat-text manifest under `.git/gk/forget-backup-<unix>.txt` is
  unchanged.
- **`gitsafe.ListBackups` now scans `refs/gk/forget-backup/`.** Combined
  with the ref shape change above, `gk timemachine list` surfaces
  forget rewrites alongside undo, wipe, and timemachine entries with no
  caller-side branching.

## [0.31.0] - 2026-05-06

### Added

- **`gk forget` removes paths from the entire git history.** New
  destructive command that delegates to `git filter-repo` for the actual
  rewrite, wrapped with gk-flavour safety:
  - **Auto-detect targets from `.gitignore`.** With no positional args,
    `gk forget` runs `git ls-files -i -c --exclude-standard` to find
    tracked files that are now covered by `.gitignore`, then filters
    those down to entries that actually appear in history. Turns the
    common `echo db/ >> .gitignore && gk forget` workflow into a
    one-line cleanup.
  - **Explicit path mode.** `gk forget db/ secrets.json` skips the
    auto-detect step and feeds the listed paths to filter-repo.
  - **Dual backup before rewriting.** Every branch and tag is mirrored
    to `refs/gk/forget-backup/<unix>/<original-ref>` and to a flat-text
    manifest at `.git/gk/forget-backup-<unix>.txt`. Rollback with
    `git update-ref --stdin < manifest` or pluck a single branch with
    `git update-ref refs/heads/main <backup-sha>`.
  - **Origin URL preserved.** `git filter-repo` deliberately wipes the
    origin remote to make accidental force-pushes harder; gk re-adds it
    after the rewrite so `git push --force-with-lease` works straight
    away. The exact force-push command is printed in the post-run hint.
  - Standard preflight: refuses on dirty trees and mid-rebase/merge,
    requires a TTY confirmation unless `--yes`, supports `--dry-run`.
  - filter-repo is required and not bundled. Missing-binary errors
    surface the install hint up front: `brew install git-filter-repo`
    or `pip install git-filter-repo`. We deliberately do not fall back
    to the deprecated `git filter-branch`.

## [0.30.1] - 2026-05-06

### Fixed

- **`gk update` aborted with "permission denied" when the install dir was
  not user-writable.** When the running binary lived at `/usr/local/bin/gk`
  (the install.sh default), the very first download step tried to create a
  sibling temp file via `os.CreateTemp(install.Dir, ...)` and failed before
  the sudo-escalating rename step ever ran. Stage downloads in the install
  dir only when it is writable for the current user, otherwise stage in
  `os.TempDir()` and let `AtomicReplaceWithSudo` move the file across
  filesystems via `sudo install -m 0755`. Added `update.PickStagingDir` so
  callers do not need to track which path was chosen.

## [0.30.0] - 2026-05-06

### Added

- **`gk update` self-update.** New command that detects how the running
  binary was installed and dispatches accordingly:
  - **brew** (binary lives under `/opt/homebrew`, `/usr/local/Cellar`,
    `/usr/local/Homebrew`, or `/home/linuxbrew/.linuxbrew`) → forwards to
    `brew upgrade x-mesh/tap/gk`.
  - **manual** (anything else, typically `/usr/local/bin/gk` or
    `~/.local/bin/gk` from `install.sh`) → fetches the latest release tag
    from GitHub, downloads `gk_<os>_<arch>.tar.gz` and `checksums.txt`,
    verifies sha256, extracts into a sibling `gk.new`, and renames in
    place. The previous binary is preserved at `<target>.bak`. When the
    install dir is not user-writable, `sudo install -m 0755 …` is invoked
    with stdin/stdout/stderr passed through so the password prompt works.
  - **go-install** (binary lives under `$GOPATH/bin` or `$HOME/go/bin`) →
    prints `go install github.com/x-mesh/gk/cmd/gk@latest` rather than
    overwriting the user's Go-managed bin.

  Flags: `--check` exits 0 when up-to-date or 1 when newer is available
  (no download, suitable for cron/CI gates); `--force` reinstalls even at
  the latest version; `--to vX.Y.Z` pins a specific release for manual
  installs. Honours the global `--dry-run`.

  Tar extraction rejects entries whose basename is not `gk` or that
  contain `..`, so a hostile mirror cannot drop arbitrary files next to
  the running binary. Archive size is capped at 64 MiB and `checksums.txt`
  at 64 KiB.

## [0.29.1] - 2026-05-06

### Fixed

- **`gk commit` and other git-driven commands could fail with "Author identity
  unknown" inside containers and other minimal environments.** The internal
  `ExecRunner.buildCmd` was overwriting the child process environment with
  only the guard variables (`LC_ALL`, `LANG`, `GIT_OPTIONAL_LOCKS`,
  `GIT_TERMINAL_PROMPT`), dropping `HOME`, `USER`, `PATH`, and
  `SSH_AUTH_SOCK`. Without `HOME`, git could not locate `~/.gitconfig`, so
  on hosts where `hostname` is `(none)` (typical for unprivileged
  containers) git fell back to a synthetic identity like
  `user@host.(none)` and aborted the commit. The runner now layers
  `os.Environ()` first, then the guard variables, then any caller-supplied
  `ExtraEnv`, so guard semantics still win for duplicate keys while parent
  state is preserved.

## [0.29.0] - 2026-05-06

### Added

- **POSIX install script.** `curl -fsSL https://raw.githubusercontent.com/x-mesh/gk/main/install.sh | sh`
  auto-detects OS and architecture, downloads the matching archive from the
  latest release, verifies the published `sha256`, and installs the binary
  to `/usr/local/bin` (falling back to `~/.local/bin` when the default is
  not writable). Pin a specific release with `GK_VERSION=v0.29.0` and
  override the install path with `GK_INSTALL_DIR=$HOME/.local/bin`.

### Changed

- **Stable archive URLs.** `.goreleaser.yaml` now produces archives named
  `gk_<os>_<arch>.tar.gz` instead of `gk_<version>_<os>_<arch>.tar.gz`, so
  `https://github.com/x-mesh/gk/releases/latest/download/gk_linux_amd64.tar.gz`
  resolves consistently across releases. Homebrew users see no change
  because goreleaser regenerates the formula from the same template, but
  scripts that hardcoded versioned download URLs need an update. The new
  `install.sh` relies on this naming, so `GK_VERSION` pins only work for
  v0.29.0 and later.
- **README prose pass.** Both `README.md` and `README.ko.md` were rewritten
  for naturalness (denser bullet headers, fewer em-dashes, less AI-toned
  vocabulary) and a misstatement about AI provider transport was corrected:
  `anthropic`, `openai`, `nvidia`, and `groq` call their respective APIs
  directly over HTTP, while `gemini`, `qwen`, and `kiro-cli` are driven as
  external CLI subprocesses.

## [0.28.0] - 2026-05-04

### Added

- **`gk status -v` divergence diagram** — when the current branch is
  ahead/behind its upstream, the rich-mode output now includes a
  small ASCII branch graph showing both rays meeting at the merge
  base. Up to six commits per side are drawn explicitly; counts
  beyond that collapse to a `…` ellipsis. The block is omitted when
  there is no upstream or both counts are zero (`↑0 ↓0` would render
  as two empty rays).

  ```
  ┌─ divergence ────────────────────────────┐
  │    o─o─o   ↑3 you                       │
  │   /                                     │
  │ ──●  merge-base 86d3aac                 │
  │   \                                     │
  │    o─o     ↓2 origin                    │
  └─────────────────────────────────────────┘
  ```

- **`gk status -v` 7-day activity heatmap** — a sparkline + day-of-
  week strip summarising commits over the last seven local days,
  scaled to the busiest day's count. Today is rightmost so the eye
  lands on "now" first; an empty range renders as flat `▁` cells
  with `0 commits`. Fetch-free (`git log` only) so the block adds
  no network cost.

  ```
  ┌─ activity 7d ───────────────────────────┐
  │ ▂ ▅ █ ▄ ▁ ▂ ▂   23 commits              │
  │ T W T F S S M                           │
  └─────────────────────────────────────────┘
  ```

### Internal

- New file `internal/cli/status_richblocks.go` with
  `renderDivergenceDiagram` (uses `git merge-base HEAD <upstream>`
  for the SHA label) and `renderActivityHeatmap` (uses `git log
  --since=7.days.ago --pretty=format:%cd --date=unix`).

## [0.27.0] - 2026-05-04

### Added

- **`gk status` rich density mode** — `gk status -v` (or
  `status.density: rich` in `.gk.yaml`) wraps the branch line and the
  working-tree body in square boxes (`┌─ branch ─┐` / `┌─ working
  tree ─┐`) and appends a highlighted next-action strip with a
  one-line "why" beneath. The next-action selector covers the full
  steady-state matrix — conflicts, dirty + diverged, dirty + behind,
  dirty alone, ahead, behind, diverged, no-upstream, in-sync — and
  emits a single concrete command for each. Rich mode is opt-in: the
  default `gk status` output is unchanged, JSON output is unchanged,
  and `--json` always wins. Verbose-summary diagnostics that used to
  fire on `-v` are now gated behind `-vv` so the visual layer and the
  technical-detail layer stop fighting for the same screen.

### Changed

- **`gk status` always shows the last commit age + SHA**. The
  previous code suppressed the `· last commit Nm/Nh` tail when the
  HEAD commit was under 24 hours old on the assumption that "active
  branches commit multiple times per day, so it's noise". User
  feedback: status is the "current state at a glance" command — the
  exact case where the user just committed is the *most* relevant
  moment to see the SHA and freshness, not the least. The 24h gate
  is removed; `lastCommitAgo` now renders unconditionally.

### Internal

- New helper `internal/cli/status_box.go` (`renderBox`,
  `renderNextActionBlock`) plus `flushRichStatus` /
  `suggestNextAction` / `filterLegacyNextHints` /
  `stripANSIEscapes` in `status.go` for the rich-mode pipeline.
  `StatusConfig.Density` is the new mapstructure key.

## [0.26.0] - 2026-05-04

### Added

- **`gk do`, `gk explain`, `gk ask` — natural-language assist commands**
  built on the existing AI provider plumbing (`nvidia → gemini → qwen
  → kiro-cli`). `gk do "<intent>"` turns Korean/English natural
  language into a vetted git/gk command sequence, dry-runs by default,
  and gates dangerous ops (force push, hard reset, history rewrite)
  behind an extra confirmation prompt. `gk explain "<error>"` parses
  the error text, surfaces likely cause, recovery steps, and a
  prevention tip; `--last` repurposes the helper to walk the user
  through the previous command they ran. `gk ask "<question>"` answers
  git/gk concept questions with concrete examples drawn from the
  current repo state (real branch names, commit shas, file paths).
  Provider resolution mirrors `gk commit`: `--provider` flag → 
  `ai.provider` config → auto-detect. Lives under `internal/aichat/`
  with safety classifiers, repo-context collection, and full unit
  coverage; the CLI surface is `internal/cli/ai_{do,explain,ask}.go`.

### Changed

- **`internal/aichat` cleanup** — dropped two unused `dbg` helpers on
  `ErrorAnalyzer` / `QAEngine` and ran `gofmt -w` over the package so
  `golangci-lint run` is clean.

## [0.25.0] - 2026-05-03

### Changed

- **`gk pull` upstream resolution prefers same-name remote ref over the
  base branch**. When the current branch had no `@{u}` configured, gk
  previously fell straight back to the repo's base branch — so running
  `gk pull` on `develop` silently fetched `origin/main` and the user
  saw an unrelated ref being updated. Now gk first checks whether
  `<remote>/<currentBranch>` exists in the local ref cache; if so,
  that ref is used as the fetch target and stderr suggests
  `git branch --set-upstream-to=<remote>/<branch>`. When neither
  tracking nor a same-name cached ref is available, the fallback to
  the base branch is preserved but stderr now spells out exactly what
  is happening, including the `git fetch && git branch
  --set-upstream-to` command pair to recover.

### Fixed

- **`gk status` raw, locale-leaking error in non-git directory**.
  Running `gk status` outside a repository printed the literal
  porcelain command and git's translated stderr (e.g. `git status
  --porcelain=v2 -z --작업 갈래 (branch): exit code 128: fatal: not
  a git repository`). The error is now caught at the call site and
  rendered as `gk status: git 저장소가 아닙니다` with a hint to run
  `git init` or change directory. Detection lives in a shared
  `isNotAGitRepoError` helper (`internal/cli/errhint.go`) that walks
  the error chain plus `git.ExitError`'s stderr, so other commands
  can adopt the same friendly treatment without duplicating the
  string match.

## [0.24.2] - 2026-05-03

### Fixed

- **`gk commit` secret-gate misreports markdown headings as filenames**.
  When the staged payload included a markdown `### Foo` line (e.g. a
  `### 첫 호출` heading inside a README), the file-boundary parser
  treated it as a new file marker, so finding output rendered as
  `[builtin] generic-secret @ 첫 호출:21 — toke***` instead of
  pointing at the actual source path. The aggregated payload now
  uses a `>>> gk-file <path> <<<` sentinel that cannot collide with
  H3 headings (`internal/secrets.PayloadFileHeader`), and
  `renderFindings` falls back to `(unknown file, payload line N)` if
  the header parser fails. Same sentinel is shared by `gk push`'s
  `scanDiffAdditions` for consistent reporting.

## [0.24.0] - 2026-04-30

### Removed

- **Korean subcommand aliases** (`gk 상태` / `gk 저장` / `gk 갈래` / …).
  Registration ran inside `PersistentPreRunE`, but cobra resolves the
  subcommand name *before* PreRun fires, so the aliases never reached
  the dispatch table — they appeared in docs but always failed with
  `unknown command "상태"`. Dropping the dead code (`internal/easy/
  alias.go` + tests + the `easy.RegisterAliases` call). Easy Mode
  itself is unaffected; only the never-functional alias surface is
  gone.

### Added

- **More Korean Easy Mode hints in `gk status`** — when the working
  tree is otherwise clean, the status footer now surfaces a contextual
  next-step hint based on upstream divergence: `✨ 작업 폴더가
  깨끗합니다` (in sync), `📤 서버에 올릴 커밋이 N개 있습니다 → gk
  push` (ahead), `📥 서버에 새 커밋이 N개 있습니다 → gk pull`
  (behind), `🔀 양쪽에 새 커밋 있음 → gk sync` (diverged). Driven
  off the same `output.hints` knob (`verbose` / `minimal` / `off`).

## [0.23.0] - 2026-04-30

### Added

- **Easy Mode** — opt-in beginner-friendly output layer. Translates a
  curated set of git terminology to Korean equivalents wrapped with the
  English original in parens (`commit` → `변경사항 저장 (commit)`),
  prefixes status sections with emoji (`📋` / `❌` / `💡` / etc.), and
  appends contextual next-step hints from a fallback-chained i18n
  catalog. Off by default. Activation precedence: `--no-easy` flag >
  `--easy` flag > `output.easy` in config > `GK_EASY` env. Disabled
  paths short-circuit before any catalog or term-mapper construction
  so the cold-start cost is a single boolean check.
- **`gk guide [<workflow>]`** — standalone interactive walkthrough of
  common git workflows (init / first commit / push / merge conflict /
  undo). Renders steps with title, description, and run-able command
  in cyan. Independent of Easy Mode — works with any output config.
- **Korean command aliases under Easy Mode** — `gk 상태` / `gk 저장` /
  `gk 올리기` / `gk 가져오기` / `gk 동기화` / `gk 되돌리기` /
  `gk 갈래` / `gk 검사` / `gk 안내`. Registered via cobra's native
  `command.Aliases` field, so the entire subcommand tree (e.g.
  `gk 갈래 list`) resolves through to the original command without
  duplication. English-priority conflict guard refuses to register an
  alias that would shadow an existing English subcommand.
- **`internal/i18n` package** — message catalog with English and
  Korean tables, mode-aware lookup (`ModeEasy` / `ModeMinimal` /
  `ModeOff`), and a fallback chain (requested-lang → en → key
  passthrough). Format-string args propagate via `Getf`.
- **`output.*` config keys** — `output.easy` (bool, default false),
  `output.lang` (BCP-47 short code, default "ko"), `output.emoji`
  (bool, default true), `output.hints` (`verbose` | `minimal` | `off`,
  default `verbose`). Matching env shortcuts: `GK_EASY`, `GK_LANG`,
  `GK_EMOJI`, `GK_HINTS`.
- **`--easy` / `--no-easy` global flags** — per-invocation override
  of the config / env activation. `--no-easy` wins over `--easy` so
  scripts that hardcode disable can survive a globally-enabled config.

### Fixed

- **Easy Mode hint commands no longer get rewritten by term
  translation**. `status.go` and `errhint.go` previously ran
  `TranslateTerms` over already-translated catalog hints, so
  `→ gk commit` rendered as `→ gk 변경사항 저장 (commit)` —
  `\bcommit\b` matched the literal command token in the hint string,
  defeating the very suggestion the hint was supposed to surface.
  Hints now bypass `TranslateTerms`; only raw error text and
  unstructured git output flow through it.
- **`TermMapper.Translate` is idempotent**. The wrapping format
  `<translated> (<term>)` left `<term>` exposed to `\b<term>\b`
  on a second pass because `(` and `)` are non-word characters that
  count as word boundaries; double-applying the function nested the
  parentheticals (`(((commit)))…`). The replacement now uses
  position-aware substitution that skips matches surrounded by parens.
- **Korean aliases no longer reparent the English subcommand tree**.
  `RegisterAliases` previously built a fresh `*cobra.Command` per alias
  and called `aliasCmd.AddCommand(sub)` for every child of the
  original — cobra's `AddCommand` sets `sub.parent = aliasCmd`, which
  silently broke `CommandPath()` and completion for the original
  (running `gk branch list --help` would print the path as
  `gk 갈래 list`). Aliases are now appended to `original.Aliases`,
  the cobra-native pattern that keeps the subtree intact and is
  idempotent on re-registration.
- **Easy Mode error formatter wires emoji**. `errhint.go` previously
  built `ui.NewEasyFormatter(nil, ...)` twice inside a no-op
  conditional, so `FormatError` could never prefix the error / hint
  with `❌` / `💡` — Easy Mode's error output was missing the
  emoji it was advertising. New `Engine.Emoji()` accessor exposes
  the underlying mapper; the dead branch is gone.

### Internal

- **`RegisterAliases` idempotent on re-registration** — safe to call
  multiple times during tests or alternate cobra-tree boots.
- **Lint cleared** — gofmt (alias.go, hints_test.go), staticcheck
  SA5011 (alias_test.go added defensive `return` after `rapid.Fatalf`),
  errcheck (guide.go `bold.Fprintf` / `cyan.Fprintf` returns
  explicitly discarded with a comment documenting the
  best-effort-stdout-write contract).

## [0.22.0] - 2026-04-30

### Added

- **`gk diff`** — terminal-friendly diff viewer with color, line numbers,
  word-level highlights, and an optional interactive file picker
  (`-i`/`--interactive`). Honors `--staged`, `--stat`, `-U <n>`,
  `--no-pager`, `--no-word-diff`, and `--json`. Pager auto-invoked when
  output is a TTY; positional args (`<ref>`, `<ref>..<ref>`, `-- <path>`)
  pass through to `git diff`.
- **`gk diff` "no changes" banner** — when nothing matches the selected
  comparison, gk prints which trees were compared (`(working tree ↔
  index · 기본)`) and probes the *other* side: shows
  `staged 변경 N 파일 — gk diff --staged` when default-mode finds
  nothing but staging has work, or `unstaged 변경 있음 — gk diff` when
  `--staged` is empty but the working tree dirty. Universal alternates
  `gk diff HEAD` and `gk diff <ref>` always rendered.
- **`gk pull --rebase` / `--merge`** — shorthand for `--strategy rebase`
  / `--strategy merge`, and explicit consent for diverged-history pulls
  (see "Changed" below).
- **`gk pull --fetch-only`** — preferred name for fetch-without-integrate;
  `--no-rebase` retained as a deprecated alias.
- **`gk sync --fetch`** — opt-in one-shot: fetch `<remote>/<base>`,
  fast-forward `refs/heads/<base>`, then integrate. Combines the
  network-refresh and rebase-onto-base steps that previously required
  two commands.
- **Backup ref before history-rewriting integrations** — `gk pull
  --rebase` / `--merge` writes `refs/gk/backup/<branch>/<unix-ts>`
  pointing at the pre-integration tip and prunes entries older than
  30 days (preserving the newest 5). `git reset --hard <ref>` restores.
- **Inline conflict region preview in `gk pull` / `gk continue`** —
  paused integrations show the first conflict region with file line
  numbers, side markers (`◀` HEAD / `▶` incoming / `·` context), and
  a one-line summary of remaining regions. The same inline preview
  fires when `gk continue` is invoked while markers are still in the
  working tree.
- **`gk pull` early refusal on paused operations** — invoking `gk pull`
  while a rebase / merge / cherry-pick is in progress now refuses with
  the same banner instead of forwarding into the autostash path (where
  it produced an opaque "could not write index" error from git).
- **`gk resolve` TUI improvements** — line numbers, side labels with
  branch name / commit subject, region progress
  (`region 1/4 · lines 188–200`), and option labels with line counts
  (`ours — keep HEAD (5 lines)`,
  `theirs — accept cd98609 (subject) (5 lines)`). The legacy `-/+`
  diff formatter (`FormatHunkDiff`) stays as a fallback for callers
  without parsed regions.
- **Conflict-recovery banner surfaces `gk resolve`** — `gk pull`,
  `gk continue`, and the in-progress refusal banner now lead with
  `gk resolve` (AI-assisted) and `gk resolve --strategy ours|theirs`
  shortcuts before the manual edit recipe.
- **`gk sync` stale-base hint** — when `refs/heads/<base>` differs
  from `<remote>/<base>`, both `gk sync` and `gk status` surface
  `⚠ local main differs from origin/main (↑N local · ↓M origin)` with
  remediation hints (`git checkout main && gk pull` or
  `gk sync --fetch`).

### Changed

- **`gk sync` integrates against local `<base>` by default**. The
  v0.21 default was `<remote>/<base>` (silent fetch + integrate). Now
  sync is offline-by-default; the user's local base is the integration
  source. `gk sync --fetch` is the explicit one-shot opt-in.
  `--no-fetch` retained as a no-op alias for old scripts.
- **`gk pull` refuses to auto-rebase on diverged histories without
  explicit consent**. Previously the default strategy was `rebase`,
  which silently rewrote local SHAs when local commits hadn't been
  pushed yet. Now divergence triggers a refusal banner listing the
  at-risk local commits and the three resolution paths
  (`--rebase` / `--merge` / `--fetch-only`); explicit `--rebase` /
  `--merge` flags or `pull.strategy` config bypass the gate.
- **`Pull.Strategy` default value is empty** in `Defaults()`. The
  previous `"rebase"` default masked the resolver's `default` source
  signal that the new diverged-refusal logic relies on. The effective
  strategy when nothing is set remains `rebase`.

### Fixed

- **Submodule entries no longer leak into `gk commit` groupings**.
  `parsePorcelainV2` drops every `S<c><m><u>` sub-field record across
  ordinary, rename, and unmerged categories. Submodule pointer commits
  stay deliberate — the user must `git add <path>` them explicitly.
- **`gk pull` works when `@{u}` is set but `origin/HEAD` is not**.
  `runPullCore` now tries the branch's tracking ref first and only
  falls back to `DefaultBranch` detection when no upstream is
  configured. Previously a missing `origin/HEAD` (and no
  `develop`/`main`/`master`) failed with "could not determine default
  branch" even though `git rev-parse @{u}` would have answered.
- **CJK / multibyte labels no longer corrupt the conflict banner**.
  `renderConflictSide` truncated `displayLabel` via byte slicing
  (`displayLabel[:57]`), which split mid-codepoint for Korean /
  Japanese / Chinese / emoji branch names and emitted invalid UTF-8.
  Replaced with a rune-aware truncation; `headerRule` width also
  switched from `len()` to `utf8.RuneCountInString`.
- **AI strategy whitespace tolerated**. `buildResolveOptions` now
  trims `ai.Strategy` before lowering, so `"theirs "` / `" Theirs"`
  no longer silently miss the default-highlight check.
- **`gk sync --no-fetch --fetch` rejected as contradictory** instead
  of silently fetching. Three combinations now error:
  `--fetch-only + --fetch`, `--no-fetch + --fetch`,
  `--no-fetch + --fetch-only`.
- **`gk sync` integration count separates self-FF from base**. The
  summary's `+N commits` line previously absorbed the self-FF delta
  (commits picked up from `origin/<self>`) into the rebase-onto-base
  count. `preHEAD` is now captured after self-FF, and the count uses
  `pre..base` (commits brought in from base) so rebase no longer
  inflates it with rewritten local SHAs.

### Internal

- **`internal/diff` package** — unified-diff parser (round-trippable),
  renderer with word-diff, diffstat, JSON output. ~1700 lines impl +
  ~3600 lines tests (parse / render / format / stat / json / worddiff
  / property).
- **Word-diff LCS DP table bounded** — `wordDiffMaxLineBytes` (4 KB) +
  `wordDiffMaxCells` (1 M cells) prevent OOM on minified-bundle diffs
  that would otherwise allocate gigabytes. `buildSpans` switched from
  per-call `map[int]bool` to a two-pointer walk for zero-alloc span
  construction.
- **Diff scanner cap raised** to 64 MB (was 1 MB), absorbing realistic
  generated lockfiles / minified bundles without falling back to
  raw-byte output.

## [0.21.1] - 2026-04-30

### Fixed

- **릴리스 바이너리에 `-dirty` 마커가 박히던 문제**. v0.21.0이 태그 커밋에서
  깔끔하게 빌드됐는데도 `gk --version` 출력이 `commit <sha>-dirty`로 표시.
  - `.goreleaser.yaml`: `builds[].flags`에 `-buildvcs=false`, `-trimpath`
    추가. goreleaser의 `go mod tidy` before-hook이 빌드 샌드박스의 go.sum을
    일시적으로 변경해 `vcs.modified=true`가 BuildInfo에 임베드되던 경로 차단.
  - `cmd/gk/main.go`: `vcsFallback`이 ldflags로 채워진 commit에도 BuildInfo의
    `vcs.modified`를 보고 `-dirty`를 붙이던 가드 결함 수정.
    `vcsFallbackFromSettings`로 순수 함수 분리 + `fromVCS` bool 가드 추가 —
    `vcs.modified`는 같은 호출에서 `vcs.revision`으로 commit을 채운 경우에만
    적용.
  - 단위 테스트 6건 (`cmd/gk/main_test.go`)으로 v0.21.0 회귀 시나리오 + ldflags
    precedence + plain `go build`의 dirty 마킹을 모두 커버.

## [0.21.0] - 2026-04-30

### Added

- **`gk status` — base 출처 라벨**. `from <base>` 라인에 `default` /
  `configured` / `guessed` 라벨이 붙어 base 브랜치가 어디서 결정됐는지 한눈에
  보입니다. 내부 source 상수(`origin/HEAD`, `git config`, `.gk.yaml`,
  `GK_BASE_BRANCH`, `fallback`)는 그대로 유지되며, `-v` /
  `--explain-base`에서 기술 라벨로 노출됩니다.
- **`gk status --explain-base`** — base 결정 근거 다층 진단 블록. 모든 config
  layer + 캐시된 `origin/HEAD` + (옵션) live origin + 로컬 fallback 후보를
  나열하고 채택된 행에 ✓ 마커, 불일치 시 action hint를 표시합니다.
- **`gk status --explain-base --fetch-default`** — `git ls-remote --symref`
  한 번 호출로 라이브 origin/HEAD를 조회해 캐시본과 비교합니다.
  `SSH_ASKPASS=` / `GCM_INTERACTIVE=never`로 강화된 runner에서 실행돼 인증
  다이얼로그로 status가 멈추지 않습니다.
- **Base mismatch footer** — `cfg.BaseBranch`(.gk.yaml/git config/env)가
  캐시된 `origin/HEAD`와 다르면 `⚠ base 'X' (configured) ≠ origin default
  'Y'`와 `git remote set-head origin -a` 힌트가 출력됩니다.
- **Tracking mismatch footer** — `branch.<name>.merge`가 `refs/heads/Y`를
  가리키는데 로컬 이름이 `X`면 `⚠ tracking mismatch: local 'X' pushes to
  'origin/Y'` 경고와 `git branch --set-upstream-to=…` / `git push -u …` fix
  힌트, 그리고 per-branch 억제 방법을 함께 표시합니다.
- **`branch.<name>.gk-tracking-ok=true`** — triangular workflow / personal
  fork 등 트래킹 비대칭이 의도된 경우 per-branch로 tracking warning을 끕니다.
  대소문자 구분 없음 (`true`/`True`/`TRUE`).
- **`gk status -v`에 `[base]` 진단 라인** — `resolved=… source=…
  origin/HEAD=… cfg=…` key=value 한 줄. 미스매치 / origin/HEAD unset 시 ⚠
  꼬리표가 붙습니다.

### Changed

- **`gk status` base 해석을 단일 호출로 hoist**. 이전에는 `runStatusOnce`가
  `resolveBaseForStatus`를 최대 3회 호출하던 것을 `BaseResolution`을 1회 계산
  후 `renderBaseDivergence` / `renderStatusVerboseSummary`에 인자로 전달하도록
  refactor. 매 status 4-10개 git subprocess가 줄었습니다.
- **Tracking 검출이 단일 `git config --get-regexp`로 통합**. 이전에는 3개
  별도 lookup(`gk-tracking-ok`, `merge`, `remote`)이었으나 1회 spawn으로
  줄였습니다.
- **`--legend` "base" 섹션** — 새 라벨 어휘(`default` / `configured` /
  `guessed`)와 mismatch footer 설명을 반영합니다.

## [0.20.0] - 2026-04-29

### Added

- **`gk status --json`** — 머신 판독용 JSON 출력. `repo`/`branch`/`upstream`/
  `ahead`/`behind`/`clean`/`next` 헤더, `counts`(committable/split/staged/
  modified/untracked/conflicts/dirty_submodules), `entries[]`, `submodules[]`.
  모든 사람-가독 문자열은 `stripControlChars`로 sanitize됩니다.
- **`gk status --exit-code`** — 셸 스크립트용 종료 코드: 0=clean, 1=dirty,
  2=submodule-only, 3=conflicts, 4=behind. 우선순위는 conflict > dirty >
  submodule-only > behind > clean. `--watch`와 동시 사용은 거부됩니다.
- **`gk status --watch [--watch-interval D]`** — 인터럽트 전까지 N초 간격으로
  상태를 갱신. 기본 2s. `--json`/`--exit-code`와 충돌 시 거부.
- **서브모듈 worktree-only dirtiness 분류 (`KindSubmodule`).** porcelain v2의
  `.M S.M.` / `.M S..U` 레코드(superproject `git add`로 commit 불가능한 nested
  변경)를 감지해 별도 카테고리로 표시합니다. `gk commit`도 분류 결과에서
  drop합니다. `IsSubmoduleWorktreeDirtinessOnly` 헬퍼는 `internal/git`에서
  export되며 `internal/aicommit/gather.go`도 이를 호출합니다.

### Changed

- **`compactUpstreamSuffix`가 항상 `<remote>/<branch>` 전체를 표시.** 이전에는
  로컬 브랜치 이름과 upstream 브랜치 이름이 일치하면 `→ origin`으로 줄였으나,
  `main → origin` 같은 모호한 출력을 막기 위해 dedup 로직을 제거했습니다.
- **`StatusEntry`에 `Sub` 필드 추가.** porcelain v2의 submodule 필드(`N...` /
  `S.M.` 등)를 보존합니다. `parseRenamedEntry`/`parseUnmergedEntry`도
  `Sub`를 읽어 rename·unmerged 서브모듈도 `KindSubmodule`로 분류합니다.
- **`renderSubmoduleSection` 시그니처에서 `ctx`가 첫 인자로 이동.** Go convention
  준수.
- **`runStatus`의 `os.Exit` 호출이 `statusExitFunc` 인디렉션으로 분리됨.**
  테스트에서 종료 코드를 검증할 수 있도록.

## [0.19.0] - 2026-04-29

### Fixed

- **Rename groupings now stay in a single commit.** `gk commit`이 staged
  rename(`git mv` 등)을 처리할 때, AI grouper가 새 경로만 그룹에 emit하면
  원본 삭제 측이 `git commit -- <pathspec>`에 포함되지 않아 인덱스에
  dangling staged deletion으로 남던 버그를 수정. `ApplyMessages`는 이제
  commit 루프 진입 전 `git diff --cached --name-status -z -M`로 staged
  rename pair(`new → orig`)를 한 번 수집하고, 각 그룹의 commit pathspec을
  expand해 원본 삭제 측 경로를 함께 커밋합니다. 새 헬퍼는
  `internal/aicommit/apply.go`의 `stagedRenamePairs`/`expandRenamePairs`.

### Changed

- **AI 분류 prompt와 Gemini diff 헤더에 rename 원본 경로가 노출됩니다.**
  `provider.FileChange`에 `OrigPath` 필드 추가 — classifier prompt는
  `- new.go [renamed from old.go]`, diff 헤더는
  `--- new.go (renamed from old.go)`로 출력. LLM이 rename을 delete+add
  페어로 오해해 그룹을 분리하는 빈도를 줄이는 것이 목적입니다.

## [0.18.0] - 2026-04-29

### Added

- **브랜치별 fork-parent 메타데이터 (`gk branch set-parent`/`unset-parent`).**
  Stacked workflow 사용자가 `git config branch.<name>.gk-parent <parent>`로
  실제 부모 브랜치를 등록하면, `gk status`가 main 대신 parent 기준으로
  ahead/behind를 출력합니다 (`from feat/parent ↑2 ↓0 → ready to merge into feat/parent`).
  - Write-time 검증: self/cycle (depth ≤10)/non-branch/tag/존재 안 함 모두 거부.
    오타는 Levenshtein 기반 fuzzy 제안 ("did you mean 'main'?").
    Remote-tracking ref 거부는 실제 `git remote` 목록 기반 — 휴리스틱 아님.
  - parent 가리키는 브랜치가 삭제된 경우 stderr에 1-line 경고 후 base로
    silent fallback — status 출력 자체는 base 라인으로 유지됩니다.
  - 신규 패키지 `internal/branchparent/`. Phase 1은 storage + status 통합만;
    추론 알고리즘 (reflog 기반 자동 parent 감지) 및 `gk switch`/`gk worktree`
    parent 인지는 Phase 2 예정. sync/merge/ship은 의도적으로 제외 — 변경
    명령에는 명시적 `--base` 인자가 더 안전합니다.
- **`gk status`의 `base` 시각화 레이어 기본 활성화.** 이전에는 `--vis base`로
  opt-in해야 했던 `from <trunk> ↑N ↓M [hint]` 라인이 기본 출력. 액션 힌트도
  추가됐습니다 — `→ ready to merge into main` (ahead-only, clean tree),
  `→ behind main: gk sync` (behind-only), `→ main moved: gk sync` (diverged).
  - **Perf 영향:** 일반 사용자의 `gk status` baseline이 약 +6-12ms 증가합니다
    (`git rev-list --left-right` 1회 + `git config --get` 1회 추가 spawn).
    parent metadata가 설정된 브랜치에서는 추가로 `git rev-parse --verify` 1회
    더 호출됩니다 (~+1-2ms). 기존 ≤10ms budget을 약간 넘기지만, 머지 판단
    신호의 가시성 향상이 비용을 정당화합니다. opt-out하려면 `.gk.yaml`의
    `status.vis`에서 `base`를 제외하세요.

### Changed (BREAKING)

- **`gk sync`가 "현재 브랜치를 base로 따라잡기"로 재정의됨.** 기본 전략은 rebase.
  v0.6의 `gk sync`는 "fetch + 현재 브랜치를 `origin/<self>`로 FF"였는데, 이는
  사용자가 가장 흔히 원하는 인텐트(피처 브랜치를 trunk로 따라잡기)와 어긋나
  있었습니다. 재설계로 gk의 통합 커맨드 3개가 서로 겹치지 않게 정리됩니다:
  `sync`(base → 현재, 기본 rebase), `pull`(`@{u}` ↔ 현재), `merge <x>`(머지
  커밋을 동반한 의도적 통합).
  - 신규 플래그: `--base`, `--strategy rebase|merge|ff-only`.
  - `.gk.yaml`의 `sync.strategy`는 신규 키 — `pull.strategy`와 분리.
  - **Self-FF (always-on):** `origin/<self>`가 로컬보다 strictly ahead일 때,
    base 통합 전에 자동 FF. diverge 시 조용히 스킵.
  - **`--upstream-only` (deprecated, v0.8 제거):** v0.6 동작을 한 사이클
    유지. stderr에 한 줄 deprecation 안내. CI 로그용 무음화는
    `GK_SUPPRESS_DEPRECATION=1`. v0.8 이후엔 `gk pull`을 사용.
  - **`--all` 제거.** 모든 로컬 브랜치를 base로 rebase하는 동작은 위험하고
    드물게 의도된 것이라 제거. 필요하면 shell 루프로 수동 처리.
  - 충돌 처리는 동일 — `gk continue` / `gk abort` / `gk resolve`로 재개.
  - 자세한 내용은 `docs/commands.md#gk-sync` 및 `docs/rfc-sync-redesign.md`.

## [0.15.0] - 2026-04-28

### Added

- **`gk ship` release automation.** 새 명령은 `status`, `dry-run`, `squash`, `auto`, `patch|minor|major` 모드를 지원하고, clean/base-branch 확인, 최신 tag 기준 SemVer bump 추론(`feat` → minor, breaking → major, 그 외 patch), local-only squash, configured preflight 실행, `VERSION`/`package.json`/`marketplace.json` version bump, `CHANGELOG.md [Unreleased]` 승격, release commit, annotated tag 생성, branch/tag push까지 묶습니다. `v*` tag push는 기존 GitHub Actions release workflow를 트리거하므로 GoReleaser 기반 GitHub Release/Homebrew tap 배포까지 이어집니다.
- **`gk merge <target>` AI-planned guarded merge.** 실제 `git merge` 전에 `merge-tree` 기반 precheck를 실행하고 AI-assisted merge plan을 기본 출력합니다. Provider가 없으면 동일 git facts 기반 fallback plan을 출력합니다. 충돌이 예측되면 plan을 보여주고 merge를 차단하며, `--plan-only`, `--no-ai`, `--provider`, `--ff-only`, `--no-ff`, `--no-commit`, `--squash`, `--skip-precheck`, `--autostash`를 지원합니다.

## [0.14.1] - 2026-04-27

### Internal

- **Dead code 제거.** `internal/cli/init.go`의 미사용 `//go:embed templates/ai/{CLAUDE,AGENTS,kiro-*}.md` directive 16줄, `internal/initx/aictx.go`의 미사용 `claudeMDTemplate` / `agentsMDTemplate` raw string 변수 약 160줄 (`kiro*Template` 3종은 v0.13.0의 `gk init --kiro`에서 사용 중이므로 유지), `internal/cli/log.go`의 미사용 `must` 제네릭 헬퍼, `internal/cli/status.go`의 미사용 `colorXY` 한 줄 함수가 모두 v0.13.0 redesign 이후 호출처가 사라진 dead code였습니다. 외부 동작에 영향 없음.
- **`golangci-lint --fix` 적용.** `staticcheck QF1001`(De Morgan 단순화)을 `internal/cli/log.go:resolveLogVis`, `internal/cli/status.go:454`, `internal/cli/ai_commit_test.go:64`에 적용 (semantic equivalent). gofmt 정렬을 `internal/aicommit/privacy_gate{,_test}.go`, `internal/ai/provider/{groq,nvidia,fallback_test,summarizer_test}.go`, `internal/cli/{log,status,worktree,ai_review,init,ai_commit_test,ai_changelog_test,ai_pr_test,status_test}.go`, `internal/initx/{aictx,configgen,writer,writer_test,analyzer_test}.go`, `internal/policy/policy_test.go`에 일괄 복원 — 이전 formatter run으로 드리프트했던 struct field 주석 정렬을 canonical 형태로 통일.

### Tooling

- **`/release` skill을 defaults-first single-gate 흐름으로 재작성** (`.claude/skills/release/SKILL.md`). Phase 1-6 (PREFLIGHT / PROPOSE / CONFIRM / EXECUTE / VERIFY / REPORT) 구조로 정리하고, 이전에 4번 호출되던 `AskUserQuestion`(release 전략 / 버전 / CHANGELOG / 커밋 구조)을 Phase 3 단일 게이트로 통합. 버전 bump · CHANGELOG 본문 · 커밋 구조를 working tree와 `[Unreleased]` 상태에서 자동 추론하고 사용자는 한 번만 확정합니다. 또한 `golangci-lint`를 hard preflight requirement로 추가. binary에는 포함되지 않는 개발 도구 변경입니다.

## [0.14.0] - 2026-04-27

### Changed

- **`gk ai <subcommand>`가 `gk <subcommand>`로 평탄화되었습니다 (breaking).** `commit`, `pr`, `review`, `changelog`이 root command에 직접 위치합니다 — `gk commit`, `gk pr`, `gk review`, `gk changelog`. 4개 명령은 non-AI counterpart가 없어 namespacing 이득이 없었고 `ai` 글자의 마찰만 남았기 때문입니다. `--show-prompt` flag도 root persistent flag로 이동되어 모든 상위 명령에서 redacted-payload audit를 그대로 사용 가능합니다. 에러 메시지 prefix도 개정되었습니다 (`"ai commit: ..."` → `"commit: ..."`). `README.md`, `README.ko.md`, `docs/commands.md`, `docs/config.md` 모두 새 명령 형태로 갱신되었습니다.

### Removed

- **`gk ai` parent command 및 `AICmd()` exported accessor.** alias는 제공하지 않습니다 — `gk ai commit` 등을 쓰던 스크립트/CI는 새 top-level 형태로 수정해야 합니다. rename은 mechanical하므로 sed 수준 교체(`gk ai ` → `gk `)로 충분합니다.

## [0.13.1] - 2026-04-26

### Fixed

- **Secret-gate false positives on `generic-secret`.** The catch-all `key/secret/token=...` regex was firing on obvious placeholders in checked-in samples and templates. The scan now skips lines containing `your_`, `your-`, `<your`, `example`, `placeholder`, `xxx`, `changeme`, `replace_me`, `todo`, `fixme`, `dummy`, `sample`, `test_key`, `test_secret`, `fake_key`, or `fake_secret`. Real-key patterns (AKIA, ghp_, sk-…) are unaffected — they ride dedicated kinds, not `generic-secret`.
- **`gk ai commit` aborting on test fixtures.** The `isTestFile` check used by the secret gate now recognizes `_test.rs`, `_test.py`, `_spec.rb`, `*.test.tsx`, `*.test.jsx`, plus any path under `testdata/`, `tests/`, `__tests__/`, `fixtures/`, or `test_fixtures/`. Files whose basename contains `test`, `mock`, `fake`, `fixture`, `example`, `redact`, `sample`, `stub`, or `dummy` are also treated as fixtures. Mock data and redaction examples no longer block commit runs.

### Changed

- **`gk init` default IDE gitignore patterns include `.claude/`** alongside `.idea/`, `.vscode/`, `.cursor/`, `.kiro/`, `.xm/`, `.omc/`. New repos scaffolded with `gk init` won't accidentally check in their per-IDE Claude Code settings.

### Docs

- **Linux manual-download instructions** added to both `README.md` and `README.ko.md`. Homebrew remains the recommended path on macOS, but Linux users now have a copy-pasteable curl-and-tar one-liner (amd64 + arm64) plus a manual three-step fallback.
- **`README.ko.md` synced with v0.13.0.** Adds the Groq provider row, updates the auto-detect order to `nvidia → groq → gemini → qwen → kiro-cli`, and lists the `ai.groq:` block in the example `.gk.yaml`. The `--provider` flag enumeration is also brought into line.
- **`/release` skill (`.claude/skills/release/SKILL.md`) auto-syncs README + docs/commands.md by default** when the CHANGELOG promotion exposes a missing command or flag. The skill drafts entries from structured sources (`gk <cmd> --help`, the promoted CHANGELOG section, Cobra `Use`/`Short`/`Long` strings, recent commits) and surfaces the diff for review before the release commit. The previous "ask first, never auto-generate prose" rule is replaced with transcription guidance — match flag descriptions to `--help`, mark uncertainty with `<!-- review: ... -->` instead of guessing, and never invent flags that have no source backing. Auto-drafting stays scoped to structured surface; tutorials and rationale narratives still belong to a human editor.

## [0.13.0] - 2026-04-26

### Added

- **`gk init` redesigned as a one-shot project bootstrap.** Running `gk init` now analyzes the repository (language stack, frameworks, build tools, CI configs) and scaffolds three artifacts in a single pass: a `.gitignore` baseline (language/IDE/security rules, optionally augmented by AI-suggested project-specific patterns via the new `GitignoreSuggester` capability), a repo-local `.gk.yaml` with sensible defaults including the `ai.commit.deny_paths` baseline, and (with `--kiro`) `.kiro/steering/{product,tech,structure}.md` for Kiro-compatible assistants. An interactive [huh](https://github.com/charmbracelet/huh) form previews the analysis result and the planned writes before anything touches the filesystem; non-TTY callers (CI, piped output) fall back automatically. Use `--only gitignore|config|ai` to run a single target, `--dry-run` to preview, `--force` to overwrite. `CLAUDE.md` and `AGENTS.md` are no longer scaffolded — Claude Code and Jules generate (and continually refresh) their own context files, so a static template would be stale before its first commit.
- **`internal/initx` package** — `analyzer.go` (filesystem-driven detection of language stack / frameworks / build tools / CI configs), `configgen.go` (`.gk.yaml` rendering from `AnalysisResult`), `gitignore.go` (language/IDE/security baseline), `ai_gitignore.go` (provider-suggested augmentation), `aictx.go` (Kiro steering files), and `writer.go` (atomic write with skip-if-exists semantics). Each module is independently testable and consumed by `gk init`.
- **`gk config init`** — relocated `gk init config` under the canonical `config` namespace. Same flags (`--force`, `--out <path>`), same auto-init behavior on first `gk` run. `gk init config` is preserved as a backward-compatible alias and now delegates to this command.
- **Groq AI provider** (`internal/ai/provider/groq.go`) — HTTP provider talking to the Groq Chat Completions API (OpenAI-compatible). Reads `GROQ_API_KEY` from the environment; default model `llama-3.3-70b-versatile`. Slotted into the auto-detect order **after** `nvidia` and **before** the CLI-shelling providers: `nvidia → groq → gemini → qwen → kiro-cli`. Implements `Classifier`, `Summarizer`, and `GitignoreSuggester` capabilities by sharing the HTTP invoke path with `Nvidia`.
- **`GitignoreSuggester` optional capability** (`internal/ai/provider/gitignore.go`) — providers can suggest project-specific `.gitignore` patterns from a filesystem snapshot. Implemented for `nvidia`, `groq`, `gemini`, `qwen`, and `kiro`. The system prompt is conservative — only patterns that are NOT already covered by the standard language/IDE/security baseline. Detected via type assertion, mirroring the `Summarizer` pattern, so providers without the capability are skipped silently.

### Changed

- **Secret-gate findings now carry the originating file path and a file-relative line number** for built-in scanner hits. The aggregated diff payload is parsed for `### path` and `diff --git a/X b/X` headers and each builtin finding is mapped back to its file. Brings parity with the `gitleaks` adapter, which already reported per-file location. Output is now navigable when the gate aborts a `gk ai commit` run.
- **Auto-detect provider order** is now `nvidia → groq → gemini → qwen → kiro-cli` (was `nvidia → gemini → qwen → kiro-cli`). HTTP providers come first because they have no install-time prerequisites beyond an environment variable.
- **`AIConfig` gains an `AIGroqConfig` block** (`model`, `endpoint`, `timeout`) parallel to `AINvidiaConfig`. Default timeout is 60s; defaults are written into `Defaults()` so the field is always present even when the user has not configured it.
- **README provider table and config snippets** now list `groq` alongside `nvidia` as a no-binary HTTP option, with the corresponding `ai.groq:` block in the example `.gk.yaml`.

### Internal

- The `gk init ai` subcommand survives as a hidden alias for backward compatibility, but no longer emits `CLAUDE.md` / `AGENTS.md` — those files are now self-managed by the assistants themselves.
- `init_config.go` is reduced to a one-line backward-compat shim (`var runInitConfig = runConfigInit`) so existing tests continue to compile.

## [0.12.0] - 2026-04-26

### Added

- **`gk ai pr`** — generate a structured PR description (Summary, Changes, Risk Assessment, Test Plan) from the commits on the current branch. `--output clipboard` copies the result directly via the platform clipboard; `--dry-run` previews the redacted prompt without invoking the provider; `--lang` controls the output language. Pulls the same provider/privacy-gate plumbing as `gk ai commit` so secrets and `deny_paths` matches never leave the machine.
- **`gk ai review`** — AI-powered code review on the staged diff (`git diff --cached`) or an arbitrary range (`--range ref1..ref2`). Returns a per-file finding list with severity (`error` / `warn` / `info`), a one-line rationale, and an optional fix suggestion. `--format json` emits NDJSON for CI consumption; the default human format groups findings under their file headers.
- **`gk ai changelog`** — generate a Keep-a-Changelog-style block grouped by Conventional Commit type from a commit range. Defaults to `<latest-tag>..HEAD`; override via `--from` / `--to`. Useful for drafting release notes — the output is meant as a starting point for human editing, not the final word.
- **NVIDIA provider** (`internal/ai/provider/nvidia.go`) — first-class HTTP provider that calls the NVIDIA Chat Completions API directly. No external binary required; reads `NVIDIA_API_KEY` from the environment. Now the **default** in the auto-detect chain (`nvidia → gemini → qwen → kiro-cli`), so a fresh install with the API key set works out of the box. Implements both `Classifier` and the new `Summarizer` capability.
- **Privacy Gate for remote providers.** Every payload routed to a `Locality=remote` provider passes through the gate, which redacts `internal/secrets` matches and `deny_paths` glob hits with tokenized placeholders (`[SECRET_1]`, `[PATH_1]`) before the prompt leaves the machine. Aborts when more than 10 secrets are detected (signal that something is fundamentally wrong). Use the new global `--show-prompt` flag on any `gk ai` subcommand to inspect the exact redacted payload that would be sent.
- **Provider Fallback Chain.** When no explicit `--provider` is given, gk tries each available provider in auto-detect order and moves to the next on failure (network error, missing API key, CLI not installed, exhausted quota). The chain is short-circuited only by user-cancelable errors (e.g. user denies the privacy-gate confirmation). Restored after the v0.11.x revert; `internal/ai/provider/fallback.go` is now covered by dedicated tests.
- **Summarizer capability.** Providers that opt in (currently only `nvidia`) can pre-summarize oversized diffs before classification, so very large working trees no longer overflow the model's context window. Other providers will gain support in future releases.
- **`--show-prompt`** — global flag on the `gk ai` command tree. Prints the exact (privacy-gate-redacted) payload that would be sent to the provider and exits without making the network call. Useful for auditing what gk is about to share and for debugging prompt regressions.

### Changed

- **`gk ai commit` classifier prompt prefers fewer groups.** The system instruction now explicitly tells the classifier to keep related changes (implementation + its config + its docs) in a single group and to split only when files serve clearly different purposes. Reduces the rate of overzealous splits where a single coherent change was sliced into 3-4 noise commits.
- **Secret scan skips test files.** `summariseForSecretScan` now ignores files matching `_test.go`, `*.test.ts`, `*.test.js`, `*.spec.ts`, `*.spec.js`. Unit tests for the scanner itself contain intentional fake secrets (e.g. `AKIA…` strings as test fixtures), and the previous behavior aborted `gk ai commit` whenever those files appeared in the working tree. The files are still passed to the AI classifier — only the gate skips them.
- **`gk doctor` now reports an `nvidia` provider row** alongside `gemini`, `qwen`, and `kiro-cli`. Detects whether `NVIDIA_API_KEY` is set in the environment and surfaces a one-line auth hint when it is not.

### Performance

- **AI provider call path tightened.** `internal/ai/provider/httpclient.go` consolidates request construction and response parsing for HTTP-backed providers (currently nvidia), trimming a hot allocation per call. CLI-shelling providers (`gemini`, `qwen`, `kiro`) had their `runner` factored out so subprocess spawn + stdin pipe + stdout drain reuse a single `runner.Exec` path instead of duplicating boilerplate per provider.

### Fixed

- **Privacy gate now applies to all remote providers**, not just `gk ai commit`. Earlier, `gk ai pr` / `gk ai review` / `gk ai changelog` could route raw diffs straight to a remote model on certain code paths. Every `gk ai` subcommand now goes through the same gate.

### Internal

- `internal/ai/provider/factory.go` — provider construction unified behind a single factory; covers nvidia, gemini, qwen, kiro, fake, and the fallback wrapper.
- `internal/aicommit/privacy_gate.go` — extracted from `ai_commit.go` so the gate is shared by every `gk ai` subcommand.
- Test coverage: new tests for `factory`, `fallback`, `httpclient`, `nvidia`, `summarizer`, `privacy_gate`, `ai_changelog`, `ai_pr`, `ai_review`, and a top-level `ai_integration_test.go` that wires a fake provider through the full `commit/pr/review/changelog` paths.
- `gopkg.in/yaml.v3` and related dependencies vendored via `go.mod`; `Makefile` gains a property-based-test build target.
- Repo-local `.gk.yaml` — ships an explicit `ai.commit.deny_paths` baseline (`.env*`, `*.pem`, `id_rsa*`, `credentials.json`, `*.pfx`, `*.kdbx`, `*.keystore`, `service-account*.json`, `terraform.tfstate*`) so the gate has a sensible default even before users edit their config.

## [0.11.0] - 2026-04-23

### Added

- **Global `-d, --debug` flag (and `GK_DEBUG=1` env var).** Every subcommand gains a diagnostic log channel to stderr, rendered in dim gray so the stream visually recedes behind real command output. Lines are tagged with `[debug +N.NNNs]` showing elapsed time since the first debug call, so wall time attribution is immediate — e.g. `[debug +0.042s] ai commit: classify ok — 3 groups` vs `[debug +2.815s] ai commit: compose ok — 3 message(s) in 2.773s` tells you the model call is the hot path. Root-level `PersistentPreRunE` installs two subprocess hooks (`git.ExecHook` and `provider.ExecHook`) on every invocation, so every git command and every AI CLI call is logged with its argv, duration, and exit status — no per-command opt-in. Stage boundaries are annotated in `pull` (base/upstream/strategy resolution, dirty check, ff-optimization), `push` (protected/secret-scan/argv), `clone` (spec→URL→target), `worktree add` (raw→resolved→managed layout), and `ai commit` (provider/preflight/gather/gate/classify/compose).
- **Spinner feedback for long stages in `gk ai commit`.** Previously the command sat silently while the classifier or composer waited on an external AI CLI. Now each stage (secret-gate scan, classify, compose) prints a status line and starts a 150ms-delayed braille spinner on stderr, reusing the pattern from `gk status`'s quiet fetch. Non-TTY stderr (CI, piped output) stays clean — the status lines remain but the animation is suppressed. Spinner code lives in `internal/ui/spinner.go` and is available for future long-running commands.

## [0.10.0] - 2026-04-23

### Added

- **`gk init config` + first-run auto-init.** A fully-commented YAML template now lands at `$XDG_CONFIG_HOME/gk/config.yaml` (fallback `~/.config/gk/config.yaml`) the first time any `gk` command runs, so users have a single, discoverable file to edit instead of guessing field names from `gk config show`. The auto-init prints one `gk: created default config at <path>` line to stderr on creation and is silent on every subsequent run. Explicit `gk init config [--force] [--out <path>]` is the discoverable counterpart — regenerate the template, write a repo-local `.gk.yaml`, or opt into `--force` for a clean reset. Disable the auto-init entirely with `GK_NO_AUTO_CONFIG=1`; write failures (read-only home, sandbox, bad XDG path) are swallowed so gk always runs. Template covers every supported section including the new `ai:` block.
- **`gk ai commit`** — cluster working-tree changes (staged + unstaged + untracked) into semantic commit groups via an external AI CLI (`gemini`, `qwen`, `kiro-cli`) and apply one Conventional Commit per group. Provider resolves via `--provider` → `ai.provider` in config → auto-detect (`gemini → qwen → kiro-cli`); each adapter calls the CLI over stdin (`-p` / positional / `--no-interactive`) so no LLM API keys live inside `gk`. Interactive TUI review by default, `-f/--force` skips review, `--dry-run` previews only, `--abort` restores HEAD to the latest `refs/gk/ai-commit-backup/<branch>/<unix>` ref. Safety rails run on every invocation: `internal/secrets` + `gitleaks` (when installed) gate every payload and abort on findings; `deny_paths` globs keep `.env*`, `*.pem`, `id_rsa*`, `credentials.json`, `*.kdbx`, lockfiles, and `terraform.tfstate` out of provider prompts; `gitstate.Detect` refuses to run mid-rebase / merge / cherry-pick; `commit.gpgsign=true` without a `user.signingkey` aborts before the LLM is ever invoked; a path-based classifier (`_test.go`, `docs/*.md`, CI yamls, lockfiles) overrides the provider's type pick to prevent "test classified as feat" hallucinations; and every generated message is validated with `internal/commitlint.Lint` with up to two retries threading the lint issues back into the prompt. Provider/version recording via `AI-Assisted-By` trailer and `.git/gk-ai-commit/audit.jsonl` logging are both opt-in (`ai.commit.trailer` / `ai.commit.audit`, default off). Flags: `-f/--force`, `--dry-run`, `--provider`, `--lang`, `--staged-only`, `--include-unstaged`, `--allow-secret-kind`, `--abort`, `--ci`, `-y/--yes`. `gk doctor` now reports a row per provider (install + auth hint) and explicitly distinguishes the `kiro-cli` headless binary from the `kiro` IDE launcher.

## [0.9.0] - 2026-04-23

### Added

- **`gk wt` interactive TUI.** Running `gk wt` (or `gk worktree`) without a subcommand opens a loop over the worktree list with actions for cd / remove / add-new.
  - **cd** spawns a fresh `$SHELL` inside the selected worktree (like `nix-shell`) — type `exit` to return to the original shell at its original cwd. Inside the subshell `$GK_WT` and `$GK_WT_PARENT_PWD` expose the path contract. Pass `--print-path` to opt into the shell-alias pattern instead: `gwt() { local p="$(gk wt --print-path)"; [ -n "$p" ] && cd "$p"; }`.
  - **remove** understands dirty/locked/stale states: dirty/locked worktrees get a follow-up "force-remove anyway?" prompt; stale admin entries auto-prune; after a clean remove gk offers to delete the orphan branch.
  - **add new** resolves orphan-branch collisions inline with a three-way choice (reuse / delete-and-recreate / cancel), so a prior failed `worktree add -b` no longer leaves users locked out.
  - Non-TTY callers get the usual help output.
- **`gk worktree add` managed base directory.** Relative name arguments now land under `<worktree.base>/<worktree.project>/<name>` (default `~/.gk/worktree/<basename>/<name>`) instead of the caller's cwd. Absolute paths still passthrough. Two clones with the same basename (e.g. `work/gk` and `personal/gk`) can disambiguate via `worktree.project` in `.gk.yaml`. Intermediate directories are created automatically; subdir names like `feat/api` are preserved under the managed root.
- **`gk status --xy-style labels|glyphs|raw`** — per-entry state column is now self-documenting by default. The cryptic two-letter porcelain code (`??`, `.M`, `MM`, `UU`) is replaced with word labels (`new`, `mod`, `staged`, `conflict`) on every row. Pass `--xy-style glyphs` for a compact one-cell marker (`+` `~` `●` `⚔` `#`), or `--xy-style raw` / `status.xy_style: raw` to restore the previous git-literate rendering. Glyph mode collapses states into five broad categories for dashboard density; label mode preserves per-action granularity. Also fixes a latent bug where `DD`/`AA` unmerged conflicts were colored yellow instead of red.
- **`gk pull` post-integration summary.** Previously `gk pull` ended with a terse `integrating origin/main (ff-only)...` line even when it pulled in a dozen commits — the user had to run `git log` separately to see what actually changed. The new summary prints the pre/post HEAD range, commit count, a one-line listing of each new commit (SHA, subject, author, short age; capped at 10 with a `+N more` footer), and a `--shortstat` diff summary. When nothing changed, a single `already up to date at <sha>` line confirms HEAD. `gk pull --no-rebase` (fetch-only) now reports how many upstream commits are waiting and whether HEAD has diverged, replacing the opaque `done (fetch only)` message.
- **`gk clone <owner/repo | alias:owner/repo | url> [target]`** — short-form URL expansion for cloning. Bare `owner/repo` expands to `git@github.com:owner/repo.git` (SSH by default; configurable via `clone.default_protocol`/`clone.default_host`). `--ssh`/`--https` flip protocol for a single invocation. Scheme URLs (`https://`, `ssh://`, `git://`, `file://`) and SCP-style `user@host:path` strings pass through unchanged. New config:
  - `clone.hosts` — alias table so `gk clone gl:group/svc` resolves to `git@gitlab.com:group/svc.git` (per-alias `host` + optional `protocol`).
  - `clone.root` — opt-in Go-style layout; when set, bare `owner/repo` lands at `<root>/<host>/<owner>/<repo>`.
  - `clone.post_actions` — run `hooks-install` and/or `doctor` inside the fresh checkout once the clone succeeds. Failures warn but never fail the clone.
  - `--dry-run` prints the resolved URL + target and exits without touching the network.
- **`gk status -f, --fetch`** — opt-in upstream fetch. Debounced, 3-second hard timeout, silent on failure (all safety bounds from the previous auto-fetch path remain intact).
- **narrow-TTY adaptation for `gk status` and `gk log`**: tree compresses 3-cell indent to 2-cell under 60 cols and drops the `(N)` subtree badge under 40 cols; types-chip budget-truncates tail tokens with a `+N more` suffix; heatmap directory column caps at `ttyW-22` with rune-aware ellipsis (fixes mid-codepoint truncation on CJK path names); `gk log --calendar` caps weeks at `(ttyW-4)/4`.

### Changed

- **`gk status` fetch is now opt-in.** The quiet upstream fetch introduced in v0.6.0 used to run on every invocation, which surfaced confusing noise (and `fatal: ...` fallout) on repos with no remote, detached HEAD, or an unreachable remote. New default: zero network activity — `gk status` reads only local state. Pass `-f` / `--fetch` to refresh the upstream ref for the ↑N ↓N counts. To restore the old always-fetch behavior, set `status.auto_fetch: true` in `.gk.yaml`.
- **Removed**: `--no-fetch` flag and `GK_NO_FETCH` env var — both existed only as opt-outs for the now-removed default.

## [0.8.0] - 2026-04-23

### Added

- **`gk init ai`** — scaffolds `CLAUDE.md` and `AGENTS.md` in the repository root so AI coding assistants (Claude Code, Jules, Copilot Workspace, Gemini CLI, etc.) have immediate project context. Pass `--kiro` to also scaffold `.kiro/steering/product.md`, `tech.md`, and `structure.md` for Kiro-compatible assistants. Files are skipped (not overwritten) when they already exist; `--force` opts in to overwrite. `--out <dir>` writes to a custom directory instead of the repo root.
- **`gk log --legend`** — prints a one-time glyph/color key for every active log visualization layer (`--vis cc`, `--vis safety`, `--vis impact`, etc.) and exits. Mirrors `gk status --legend`.

## [0.7.0] - 2026-04-23

### Added

- **`gk timemachine`** — new command tree that surfaces every recoverable HEAD state (reflog + `refs/gk/*-backup/`) and lets you restore any of them safely.
  - `gk timemachine restore <sha|ref>` — mixed/hard/soft/keep reset with an atomic backup ref written first. Flags: `--mode soft|mixed|hard|auto` · `--dry-run` · `--autostash` · `--force`. In-progress rebase/merge/cherry-pick states are refused even with `--force`. Full safety invariants live in [`docs/roadmap-v2.md`](docs/roadmap-v2.md#tm-18-runner-call-map).
  - `gk timemachine list` — unified timeline (`reflog` + `backup` + opt-in `stash` + opt-in `dangling`) newest-first, with `--kinds`, `--limit`, `--all-branches`, `--branch`, `--since`, `--dangling-cap`, and `--json` (NDJSON) for scripting. The `dangling` source runs `git fsck --lost-found`; the default cap is 500 entries so large repos do not hang.
  - `gk timemachine list-backups` — just the gk-managed backup refs, with `--kind` filter and `--json`.
  - `gk timemachine show <sha|ref>` — commit header + diff stat (or `--patch`) for any timeline entry; auto-prepends a `gk backup: kind=… branch=… when=…` line when the ref is under `refs/gk/*-backup/`.
  - Every restore prints the backup ref + a ready-to-paste `gk timemachine restore <backupRef>` revert hint.
- **`internal/gitsafe`** — new shared package that centralizes the "backup ref + reset" dance. `gitsafe.Restorer` implements a 6-step atomic contract (snapshot → backup → autostash → reset → pop → verify) with structured `RestoreError` stages for precise failure reporting. `gitsafe.DecideStrategy` codifies the hard-reset decision table so CLI and TUI consume one contract. Used internally by `gk undo`, `gk wipe`, and `gk timemachine restore`.
- **`internal/timemachine`** — unified `Event` stream type and source readers (`ReadHEAD`, `ReadBranches`, `ReadBackups`) plus `Merge` / `Limit` / `FilterByKind` utilities. Consumed by `gk timemachine list`.
- **`gk guard check`** — first policies-as-code surface. Evaluates every registered rule in parallel and prints sorted violations (error → warn → info) in human or `--json` NDJSON format. Ships one rule (`secret_patterns`) that delegates to gitleaks when installed and emits an info-level no-op violation otherwise. Exit codes: 0 clean / 1 warn / 2 error.
- **`gk guard init`** — scaffolds `.gk.yaml` in the repo root with a fully-commented `policies:` block.
- **`gk hooks install --pre-commit`** — new hook that wires `gk guard check` as a git `pre-commit` hook so policy rules run automatically before every commit. `selectHooks` was refactored to iterate `knownHooks()` generically so future hooks only need a `hookSpec` entry and a flag — no branch edits. Every rule stub (`secret_patterns`, `max_commit_size`, `required_trailers`, `forbid_force_push_to`, `require_signed`) is commented-out so the file is valid YAML from day one and users opt in explicitly. Also documents the `.gk/allow.yaml` per-finding suppression convention. Flags: `--force` (overwrite) · `--out <path>` (custom destination).
- **`internal/policy`** — new package hosting the `Rule` interface, `Registry`, and `Violation` schema. Rules declare `Name()` + `Evaluate(ctx, Input)`; the Registry runs them in parallel and sorts results deterministically.
- **`internal/policy/rules.SecretPatternsRule`** — the first rule. Thin adapter: calls `scan.RunGitleaks` and maps `GitleaksFinding` → `policy.Violation`.
- **`internal/scan`** — new package for secret-scanner adapters. Ships `FindGitleaks`, `ParseGitleaksFindings`, `RunGitleaks(ctx, opts)` (exit 1 = findings, not error), and `ErrGitleaksNotInstalled` sentinel. Per the 2026-04-22 probe, gk prefers the industry-standard gitleaks over a rebuilt scanner.

### Changed

- **`gk wipe` now runs a preflight check.** A repo with a rebase/merge/cherry-pick in progress used to let `gk wipe --yes` plough ahead and leave a half-broken state; it now refuses with the same `in-progress … run 'gk continue' or 'gk abort' first` message `gk undo` has always produced.
- **`gk undo` preflight refactored** to use `internal/gitsafe`. No user-visible behavior change; the old `*git.ExecRunner` type-assertion (which silently disabled in-progress detection under `FakeRunner` in tests) was replaced with an explicit `WithWorkDir` option.
- **`gk doctor` gains a `gk backup refs` row.** Counts refs under `refs/gk/*-backup/`, breaks down by kind (`undo`/`wipe`/`timemachine`), and surfaces the age of the oldest/newest — so a repo accumulating stale backup refs is visible at a glance.
- **`gk doctor` gains a `gitleaks` row.** Detects the `gitleaks` binary and its version. Lays groundwork for the gk-guard secret-scanner evaluator (post-probe decision: prefer the industry-standard gitleaks over a rebuilt scanner). WARN when absent with a brew/go install suggestion.

### Removed

- Private `backupRefName` / `wipeBackupRefName` / `safeBranchSegment` / `updateRef` / `resolveRef` helpers in `internal/cli/` — callers now use the exported `gitsafe.BackupRefName` / `gitsafe.Restorer` / `gitsafe.ResolveRef` equivalents. Ref naming format and stdout hints are byte-compatible with v0.6.

### Docs

- [`docs/commands.md`](docs/commands.md) gains a full **gk timemachine** section covering `list`, `list-backups`, and `restore` with flag tables, JSON schema, and examples.
- [`docs/roadmap-v2.md`](docs/roadmap-v2.md) remains the canonical design reference for the v2 surface (62 leaves, ship slices, Restorer runner call map, TM-14 decision table, kill criteria from the probe).
- TODO: document `gk push`, `gk sync`, `gk precheck`, `gk preflight`, `gk doctor`, `gk hooks`, `gk undo`, `gk restore`, `gk edit-conflict`, `gk lint-commit`, `gk branch-check` in `docs/commands.md` (pre-existing gaps inherited from 0.2.0 / 0.3.0).

## [0.6.0] - 2026-04-22

### Added

- `gk status` default rendering is now tree-based with a staleness-aware branch line. The shipped `status.vis` default is `[gauge, bar, progress, tree, staleness]`, so bare `gk status` already looks distinctly un-like `git status`: ahead/behind becomes a divergence gauge, file state becomes a stacked composition bar, cleanup reads as a progress meter, the file list is a path trie with collapsed single-child chains, and `· last commit 3d ago` plus `(14d old)` markers surface abandoned WIP automatically. The classic sectioned output is still one flag away (`gk status --vis none`).
- `gk status --vis base` — appends a second `from <trunk> [gauge]` line on feature branches showing divergence from the repo's mainline (resolved via `base_branch` config → `refs/remotes/<remote>/HEAD` → `main`/`master`/`develop`). Suppressed on the base branch itself. One `git rev-list --left-right --count` call (~5–15 ms).
- `gk status --vis since-push` — appends `· since push 2h (3c)` to the branch line when the current branch has unpushed commits. Age is the oldest unpushed commit; count is total unpushed. One `git rev-list @{u}..HEAD --format=%ct` call (~5 ms).
- `gk status --vis stash` — adds a `stash: 3 entries · newest 2h · oldest 5d · ⚠ 2 overlap with dirty` summary when the stash is non-empty. Overlap warning intersects the top stash's files with current dirty paths so the common `git stash pop` footgun is visible before you trigger it. 1–2 git calls (~5–10 ms total).
- `gk status --vis heatmap` — 2-D density grid above the entry list: rows are top-level directories, columns are `C` conflicts / `S` staged / `M` modified / `?` untracked, each cell scales ` `→`░`→`▒`→`▓`→`█` with the peak count. Purpose-built for 100+ dirty-file states where the tree scrolls off-screen. Zero extra git calls (pure aggregation over porcelain output).
- `gk status --vis glyphs` — prepends a semantic file-kind glyph to every entry (flat + tree): `●` source · `◐` test · `◆` config · `¶` docs · `▣` binary/asset · `↻` generated/vendored · `⊙` lockfile · `·` unknown. Classification is pure path matching (lockfile > generated > test > docs > config > binary > source) so a `package-lock.json` is `⊙` not `◆ JSON` and `foo_test.go` is `◐` not `●`. Zero file I/O, zero git calls.
- `gk status --top N` — truncates the entry list to the first N rows, sorted alphabetically for stable output, and emits a faint `… +K more (total · showing top N)` footer so the truncation is never silent. Composes with every viz layer; default `0` means unlimited.
- `gk status --no-fetch` — skip the quiet upstream fetch for this invocation. Also honored via `GK_NO_FETCH=1` or `status.auto_fetch: false` in `.gk.yaml`. The fetch itself was introduced in v0.6.0: by default `gk status` does a short, strictly-bounded fetch of the current branch's upstream so ↑N ↓N reflects the live remote (see "Changed" below for the full contract).
- `gk log` default rendering switches to a viz-aware pipeline. The shipped `log.vis` default is `[cc, safety, tags-rule]`, so bare `gk log` now shows a Conventional-Commits glyph column (`▲` feat · `✕` fix · `↻` refactor · `¶` docs · `·` chore · `◎` test · `↑` perf · `⊙` ci · `▣` build · `←` revert · `✧` style) with an inline-colored subject prefix and a trailing `types: feat=4 fix=1` tally, plus a left-margin rebase-safety marker (`◇` unpushed / `✎` amended / blank when already pushed), plus `──┤ vX.Y.Z (3d) ├──` rules before tagged commits.
- `gk log` relative age column is now compact (`6d` / `3m` / `1h` / `now` / `3mo` / `2y`) instead of git's verbose `6 days ago`. Saves 8–10 characters per row and disambiguates minutes (`m`) from months (`mo`).
- `gk log --impact` — appends an eighths-bar scaled to per-commit `+adds -dels` size.
- `gk log --hotspots` — marks commits that touch the repo's top-10 most-churned files from the last 90 days with `🔥`.
- `gk log --trailers` — appends a `[+Alice review:Bob]` roll-up parsed from `Co-authored-by:` / `Reviewed-by:` / `Signed-off-by:` trailers.
- `gk log --lanes` — replaces the commit list with per-author horizontal swim-lanes on a shared time axis; top 6 authors keep their own lane, the rest collapse into an `others` lane.
- `gk log --pulse` — prints a commit-rhythm sparkline above the log (one cell per day, `▁▂▃▄▅▆▇█` scaled to the peak, `·` for zero).
- `gk log --calendar` — prints a 7-row × N-week heatmap above the log (`░▒▓█` scaled to the busiest bucket, capped at 26 weeks).
- `gk log --tags-rule` — inserts a cyan `──┤ v0.4.0 (3d) ├────` separator line before any commit whose short SHA matches a tag. Handles annotated tags via `%(*objectname:short)`.
- `gk log --cc` / `--safety` — can be combined or subtracted via append semantics: `gk log --impact` keeps the default set and adds impact; `gk log --cc=false` peels cc off the default; `gk log --vis cc,impact` replaces the default entirely.
- `gk sw` with no argument now lists both local AND remote-only tracking branches in the picker. Local entries render with `●` in green; remote-only entries render with `○` in cyan and auto-run `git switch --track <remote>/<name>` when chosen, creating the local tracking branch in one step. `refs/remotes/*/HEAD` aliases are filtered; remote entries whose short name matches a local branch are hidden.
- Auto-fetch progress spinner on stderr. When `gk status` fetches and the call is slow enough to notice (>150 ms), a single-line braille-dot spinner (`⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏`) animates on stderr with a `fetching <remote>...` label. Non-TTY stderr (pipes, CI, `2>file`) disables it so pipelines stay clean.
- `make install` / `make uninstall` targets. Default `INSTALL_NAME=gk-dev` writes to `$(PREFIX)/bin/gk-dev` so a local build never shadows the Homebrew-managed `gk`. Override with `make install INSTALL_NAME=gk` to replace both.
- Config: `log.vis`, `status.vis`, `status.auto_fetch` keys. Both viz defaults are fully configurable via `.gk.yaml` — projects can pin their own layer set.

### Changed

- `gk status` now auto-fetches the current branch's upstream before reading porcelain output so `↑N ↓N` counts reflect the actual remote state, not the last-cached view. Scope is strictly bounded: single upstream ref only (no `--all`, no tags, no submodule recursion, no `FETCH_HEAD` write); 3-second hard timeout via context; `GIT_TERMINAL_PROMPT=0` + empty `SSH_ASKPASS` block credential prompts from hijacking the terminal; stderr discarded so remote chatter never interleaves with output; silent on every error path. Debounced with a per-repo marker file (`$GIT_COMMON_DIR/gk/last-fetch`) — subsequent invocations within a 3-second window skip the network round-trip entirely. Fast path checks `.git/gk/last-fetch` directly with zero git spawns, so warm calls measured at ~17 ms (vs ~60 ms cold). Opt out with `--no-fetch`, `GK_NO_FETCH=1`, or `status.auto_fetch: false`.
- `gk status` default visualization expanded from `[gauge, bar, progress]` (v0.5.0) to `[gauge, bar, progress, tree, staleness]`. Bare `gk status` now looks distinctly un-like `git status` — see Added above.
- `gk log` auto-detects viz intent: when the default `log.vis` is active, rendering switches from git's raw pretty-format to gk's layered pipeline. Explicit `--format <fmt>` alone suppresses the default (so the raw pretty-format stays in control); `--format` combined with an explicit viz flag preserves the viz (the user explicitly asked for both).
- Log CC glyphs redesigned to be uniformly single-cell geometric Unicode (`▲✕↻¶·◎↑⊙▣←✧`) instead of gitmoji (`✨🐛♻📝🧹🧪🚀🤖🏗↩💄`). Emoji varied in cell width across fonts, broke column alignment, and felt tonally at odds with the rest of the CLI. Geometric glyphs stay 1 cell wide in every modern monospace font and avoid collision with the safety column's `◆/◇/✎/!` markers.
- Log safety column no longer prints a glyph for the `already pushed` state — only `◇` (unpushed), `✎` (amended-in-last-hour), and blank. On an active branch virtually every commit is already pushed, so the old `◆` filled every row and drowned out the signal. The column width is preserved so alignment stays intact.
- `log` viz flag semantics are append-by-default: an individual flag like `--impact` stacks on top of the configured default; `--vis <list>` replaces it entirely; `--vis none` empties the baseline. This matches user intuition ("add impact to my normal view") over v0.5.0's "explicit = replace" semantics.
- `--vis gauge` on a clean tree now renders `[·······│·······] in sync` instead of nothing. Same for `--vis bar` → `tree: [·················] (clean)` and `--vis progress` → `clean: [██████████] 100% nothing to do`. Previously these layers silently skipped on clean trees, making users unsure whether the flag took effect.
- `--vis safety` on a pushed commit now renders a blank column (not `◆`) so only notable push-states draw attention.

### Performance

- `gk status` warm-call latency improved from ~60 ms to ~17 ms via a two-step optimization: (1) upstream + git-common-dir lookup collapsed into a single `git rev-parse --abbrev-ref HEAD@{u} --git-common-dir` call, and (2) a fast-path `os.Stat` on the debounce marker that skips every git spawn when the last fetch is under 3 s old. Repeated `gk st` invocations within the debounce window now run faster than the previous no-fetch path (~21 ms) because the upstream lookup is also skipped.

### Tooling

- Release workflow (this skill) now runs documentation-sync verification in Step 3b before cutting the tag. Extracts every `gk <cmd>` / `--flag` token from the promoted version section and checks both `README.md` and `docs/commands.md` for coverage; missing tokens trigger an `AskUserQuestion` to either document now or track via a TODO line.

## [0.5.0] - 2026-04-22

### Added

- `gk status --vis <list>` — opt-in visualizations for the working-tree summary. Accepts a comma-list or repeated flags; all are composable on top of the existing sectioned output.
  - `gauge` — replaces `↑N ↓N` with a fixed-width divergence gauge `[▓▓│····]`, green ahead blocks and red behind blocks anchored at the upstream marker. Narrows to 3 slots/side under 80-col TTYs.
  - `bar` — stacked composition bar of conflicts/staged/modified/untracked counts, each segment using a distinct block glyph (`▓█▒░`) so the bar stays readable under `--no-color`.
  - `progress` — one-line "how close to clean" meter (staged / total) plus a remaining-verb list (`resolve N · stage N · commit N · discard-or-track N`).
  - `types` — one-line extension histogram (`.ts×6 .md×2 .lock×1`). Collapses `package-lock.json` / `go.sum` / `Cargo.lock` / `Gemfile.lock` / `Pipfile.lock` / `poetry.lock` / `composer.lock` / `pnpm-lock.yaml` / `yarn.lock` into a single `.lock` kind; falls back to basename for extensionless files (`Makefile`, `Dockerfile`). Dims binary/lockfile kinds. Suppressed above 40 distinct kinds.
  - `staleness` — annotates the branch line with `· last commit 3d ago` and appends `(14d old)` to untracked entries older than a day. Ages collapse to the largest unit with 1–3 digits (`45s`, `12m`, `3h`, `11d`, `6w`, `4mo`, `2y`).
  - `tree` — replaces the flat sections with a path trie. Single-child directory chains collapse (`src/api/v2/auth.ts` renders as one leaf) to avoid deep indentation. Directory rows carry a subtree-count badge `(N)`.
  - `conflict` — appends `[N hunks · both modified]` (or `added by them`, `deleted by us`, etc.) to each conflicts entry. Hunk count is derived from `<<<<<<<` markers in the worktree file; conflict kind maps from the porcelain XY code.
  - `churn` — appends an 8-cell sparkline to each modified entry showing per-commit add+del totals for its last 8 commits, oldest-left / newest-right. Suppressed when the dirty tree has more than 50 files.
  - `risk` — flags high-risk modified entries with `⚠` and re-sorts the section so the hottest files are on top. Score is `current diff LOC + distinct-author-count-over-30d × 10`, threshold 50.

- `gk log` visualization flags — all composable and independent of each other; they layer on top of the default pretty-format log.
  - `--pulse` — commit-rhythm sparkline strip printed above the log, bucketed per day across the `--since` window. Zero-activity days render as `·`, active days scale to `▁▂▃▄▅▆▇█` relative to the peak, followed by `(N commits, peak Tue)`.
  - `--calendar` — 7-row × N-col heatmap (Mon..Sun by ISO week) using `░▒▓█` scaled to the busiest bucket. Capped at 26 weeks for terminal sanity.
  - `--tags-rule` — post-processes log stdout and inserts a cyan `──┤ v0.4.0 (3d ago) ├───` rule before any commit whose short-SHA matches a tag. Handles annotated tags via `%(*objectname:short)`.
  - `--impact` — eighths-bar `████▊ +412 −38` scaled to the run's peak diff size. Numstats come from a second `git log --numstat --format=%H` pass to keep the primary record stream simple.
  - `--cc` — Conventional-Commits glyph prefix (`✨` feat · `🐛` fix · `♻` refactor · `📝` docs · `🧹` chore · `🧪` test · `🚀` perf · `🤖` ci · `🏗` build · `↩` revert · `💄` style) + a `types: feat=4 chore=1` footer tallying the types in the visible range.
  - `--safety` — `◆` already-pushed · `◇` unpushed · `✎` amended-in-last-hour. Batched via `git rev-list @{upstream}` and a reflog scan; no per-commit git calls.
  - `--hotspots` — `🔥` on commits that touch any of the repo's top-10 most-touched files from the last 90 days (minimum 5 touches to qualify as a hotspot).
  - `--trailers` — `[+Alice review:Bob]` roll-up parsed from `Co-authored-by:` / `Reviewed-by:` / `Signed-off-by:` trailers in the commit body.
  - `--lanes` — alternate view: one horizontal swim-lane per author with `●` markers on a shared time axis. Top 6 authors keep their own lane; the tail collapses into a synthetic `others` lane. Width follows TTY (floor 10 cols), name column capped at 15 chars.

- `ui.TTYWidth()` exported from `internal/ui` so subcommands can adapt layouts to the terminal width.

### Changed

- `gk status` branch line no longer emits `↑N ↓N` when `--vis gauge` is active — the gauge carries the same information in a richer form.

## [0.4.0] - 2026-04-22

### Added

- `gk wipe [--yes] [--dry-run] [--include-ignored]` — discard ALL local changes and untracked files (`git reset --hard HEAD` + `git clean -fd`, or `-fdx` with `--include-ignored`). Before wiping, gk records a backup ref at `refs/gk/wipe-backup/<branch>/<unix>` so local commits remain recoverable (untracked files are not). Requires TTY confirmation or `--yes`; `--dry-run` prints the plan without touching the tree. Absorbs the oh-my-zsh `gpristine` / `gwipe` pattern with a safety net.
- `gk wip` / `gk unwip` — quick throwaway commit for context switching. `gk wip` stages every tracked change (`git add -A`) and commits with subject `--wip-- [skip ci]`, skipping hooks and signing for speed. `gk unwip` refuses unless HEAD's subject starts with `--wip--`, then runs `git reset HEAD~1` so the changes return to the working tree. Mirrors oh-my-zsh's `gwip` / `gunwip` with an explicit refusal guard.
- `gk reset --to-remote` — hard-reset the current branch to `<remote>/<current-branch>` regardless of the configured upstream. Useful when a branch has drifted from origin but has no `branch.<name>.merge` set. Mutually exclusive with `--to`. Absorbs oh-my-zsh's `groh` (`git reset origin/$(git_current_branch) --hard`) with the same confirm + dry-run safety as `gk reset`.
- `gk branch list --gone` — filter to branches whose upstream has been deleted on the remote. Detects the `[gone]` track state via `for-each-ref --format='…%00%(upstream:track)'`. Complements the existing `--stale <N>` / `--merged` filters.
- `gk branch list --unmerged` — mirror of `--merged`; lists branches NOT merged into the base (`git branch --no-merged <base>`). Mutually exclusive with `--merged`.
- `gk branch clean --gone` — delete local branches whose upstream is gone while respecting the protected list (current branch, configured `branch.protected`). Pairs with `--force` to use `branch -D` when a gone branch carries unmerged commits. Absorbs oh-my-zsh's `gbgd` / `gbgD`.
- `gk switch -m` / `--main` and `-d` / `--develop` — jump to the repo's canonical main or develop branch without typing its name. `--main` resolves via `client.DefaultBranch` first (honors `refs/remotes/<remote>/HEAD`) then falls back to local `main` or `master`; `--develop` tries `develop` then `dev`. Mutually exclusive; incompatible with a branch argument or `--create`. Absorbs `gcm` / `gcd` / `gswm` / `gswd`.
- `gk push` — when the current branch has no configured upstream, push now auto-adds `--set-upstream` so the first push wires it up. Removes the `fatal: The current branch has no upstream branch` speed bump without needing a separate alias. Absorbs oh-my-zsh's `ggsup` behavior.
- README: Install section documents the oh-my-zsh `git` plugin alias conflict (`alias gk='\gitk --all --branches &!'`, `alias gke='\gitk --all ...'`) and points to `unalias gk gke 2>/dev/null` as the resolution.
- Release skill (`.claude/skills/release/SKILL.md`): new **Step 3b — Documentation sync verification** between the CHANGELOG rewrite and the tag push. Parses `gk <cmd>` / `gk <cmd> --flag` tokens out of the just-promoted version section and requires each one to appear in `README.md` and `docs/commands.md`; a binary-vs-docs drift pass using `gk --help` is offered as an optional sanity check. Gaps block the release by default; the skill asks before proceeding with TODOs.

## [0.3.0] - 2026-04-22

### Changed

- Error output now includes a `hint:` line when the command can suggest a concrete next step. Implemented via `cli.WithHint(err, hint)` + `cli.FormatError(err)`; hint is extracted through `errors.Unwrap` chains so wrapping with `fmt.Errorf("%w")` still surfaces the hint. `cmd/gk/main.go` renders both lines. Initial hint sites: `gk precheck` unknown target (suggests `git fetch` / typo), `gk sync` dirty tree (`gk sync --autostash`), `gk pull` dirty tree (`gk pull --autostash`).

### Added

- `gk hooks install [--commit-msg] [--pre-push] [--all] [--force]` / `gk hooks uninstall` — write/remove thin POSIX shim scripts under `.git/hooks/`. Installed hooks carry a `# managed by gk` marker; the installer refuses to overwrite any hook missing the marker unless `--force` is passed (which writes a timestamped `.bak` backup first). Honors `core.hooksPath` and worktree `--git-common-dir`. Currently installs `commit-msg` → `gk lint-commit` and `pre-push` → `gk preflight`. Updates `gk doctor`'s remediation hint so it points at the installer.
- `gk doctor [--json]` — non-invasive environment report. Seven checks with PASS/WARN/FAIL status and copy-paste fix hints: git version (>= 2.38 required, >= 2.40 preferred), pager (delta → bat → less), fzf, editor ($GIT_EDITOR/$VISUAL/$EDITOR resolution), config (validates all load layers + reports repo-local `.gk.yaml`), and hook install state for `commit-msg` and `pre-push`. Exit 0 unless any FAIL row is present. `--json` emits machine-readable output for CI/onboarding scripts.
- `gk sync [--all] [--fetch-only] [--no-fetch] [--autostash]` — fetch remotes and fast-forward local branches to their configured upstreams. Never creates merge commits, never rebases. Current branch uses `git merge --ff-only`; other branches (`--all`) are advanced via `git update-ref` after an `is-ancestor` check. Diverged branches return a new `DivergedError` (exit 4) with a clear hint to use `gk pull`. Default fetch scope is `--all --prune`; narrows to a configured `remote` when set and `--all` is not passed.
- `gk precheck <target>` — dry-run a merge without touching the working tree. Runs `git merge-tree --write-tree --name-only --merge-base` and reports conflicted paths. Exit 0 clean, exit 3 on conflicts, exit 1 on unknown target. Supports `--base <ref>` to override the auto-computed merge-base and `--json` for CI consumption. Rejects refs starting with `-` to prevent argv injection.
- `internal/cli/precheck.go` — new `scanMergeConflicts` helper, shared with preflight's `no-conflict` alias. Prefers `--name-only` on git ≥ 2.40; falls back to `<<<<<<<` marker parsing for git 2.38/2.39 (reports paths as non-enumerable on that path).

### Fixed

- `runBuiltinNoConflict` (preflight's `no-conflict` step) — migrated to the shared `scanMergeConflicts` helper, which passes `--merge-base <oid>` as a flag. Latent bug: the prior 3-positional form (`merge-tree <base> <ours> <theirs>`) was removed in recent git and failed with a usage dump. Now reports the specific conflict count in the error message.

## [0.2.0] - 2026-04-21

### Added

**Safer rebasing**

- `gk undo` — reflog-based HEAD restoration. Shows recent reflog entries in a picker (fzf when available, numeric fallback otherwise) and runs `git reset --mixed <sha>` to the chosen point. Working tree is always preserved.
- Automatic backup ref at `refs/gk/undo-backup/<branch>/<unix>` before every undo. The command prints `git reset --hard <ref>` to revert the undo trivially.
- Preflight guards: blocks undo when the tree is dirty or a rebase/merge/cherry-pick is in progress, steering the user to `gk continue` / `gk abort`.
- Flags: `--list` (script-safe, print only), `--limit N`, `--yes` (skip confirmation), `--to <ref>` (skip picker, for automation).

- `gk restore --lost` — surfaces dangling commits and blobs from `git fsck --lost-found --unreachable`, sorted newest-first with subject + short SHA. Prints ready-to-paste `git cherry-pick` / `git branch <name> <sha>` hints.

- `gk edit-conflict` / `gk ec` — opens `$EDITOR` at the first `<<<<<<<` marker. Editor-aware cursor jump for vim / nvim / vi / emacs / nano / micro (via `+N`), VS Code / Code-Insiders (via `--goto file:N`), sublime / helix (via `file:N`). Falls back to bare path for unknown editors. `--list` mode prints paths only for scripting.

**Preflight & conventions**

- `gk lint-commit [<rev-range>|--file PATH|--staged]` — validates commit messages against Conventional Commits. Installable as a commit-msg hook (`gk lint-commit --file $1`). Six rules: header-invalid, type-empty, type-enum, scope-required, subject-empty, subject-max-length.

- `gk branch-check [--branch NAME] [--patterns REGEX,...]` — enforces branch-naming patterns. Default pattern: `^(feat|fix|chore|docs|refactor|test|perf|build|ci|revert)/[a-z0-9._-]+$`. Branches on the protected list (main/master/develop) bypass the check. Prints an example branch name when the pattern has a clear prefix group.

- `gk push [REMOTE] [BRANCH] [--force] [--skip-scan] [--yes]` — guarded push wrapper.
  - Scans the commits-to-push diff (`<remote>/<branch>..HEAD`) with built-in secret patterns: AWS access/secret keys, GitHub classic + fine-grained tokens, Slack tokens, OpenAI keys, private-key PEM headers, and generic `key/secret/token/password` literal assignments.
  - Protected-branch force pushes require typing the exact branch name at the prompt (`--yes` skips it only when a TTY is available).
  - `--force` routes through `--force-with-lease` to avoid clobbering upstream.

- `gk preflight [--dry-run] [--continue-on-failure] [--skip NAME,...]` — runs the configured step sequence. Built-in aliases: `commit-lint`, `branch-check`, `no-conflict` (pre-merge scan via `git merge-tree --write-tree`). User-defined steps execute as `sh -c` commands and surface output on failure.

**CLI ecosystem hooks**

- `internal/ui/pager.go` — pager detection library. Priority: `GK_PAGER` → `PAGER` → PATH lookup (`delta` → `bat` → `less`). Tuned default args per binary, respects `NO_COLOR`, auto-passes TTY width to delta.
- `internal/ui/fzf.go` — reusable `Picker` interface with `FzfPicker` (stdin pipe + `--preview`) and `FallbackPicker` (numeric prompt). `NewPicker()` auto-selects based on `fzf` availability and TTY state. Consumed by `gk undo`.
- `internal/reflog` — Conventional Commits-independent reflog parser. `Read()` pulls via `git reflog --format=...`, `Parse()` handles the NUL/RS-delimited raw bytes, and `classifyAction()` maps messages into 11 coarse-grained actions (reset/commit/merge/rebase/checkout/pull/push/branch/cherry-pick/stash/unknown).

**Config extensions**

- `commit.{types, scope_required, max_subject_length}` — Conventional Commits rule set.
- `push.{protected, secret_patterns, allow_force}` — push safety rails.
- `preflight.steps[{name, command, continue_on_failure}]` — ordered check list with built-in aliases.
- `branch.{patterns, allow_detached}` — naming policy alongside the existing `stale_days` / `protected`.
- Sensible defaults ship in `config.Defaults()` so every new command works out of the box without a `.gk.yaml` file.

### Changed

- `internal/git/client.go` — fixed off-by-one in `parsePorcelainV2` for untracked entries (`tok[3:]` → `tok[2:]`); the path's first character was being dropped.
- `.goreleaser.yaml` — removed placeholder comments now that the tap repo is real.

### Fixed

- `internal/ui/fzf_test.go` — `TestFzfPicker_SkipWhenNoFzf` no longer hangs on non-TTY environments. Now skips when stdout/stdin are not a TTY and wraps the Pick call in a 2-second context timeout as a safety net.

### Tooling

- `.claude/skills/release/SKILL.md` — `/release` slash command automates: prerequisite checks → version bump prompt → local validation → CHANGELOG migration → tag + push → GitHub Actions monitoring → Homebrew tap verification. Diagnostic matrix for 401 / 403 / 422 failure modes with concrete recovery actions.

[Unreleased]: https://github.com/x-mesh/gk/compare/v0.76.0...HEAD
[0.76.0]: https://github.com/x-mesh/gk/compare/v0.75.2...v0.76.0
[0.75.0]: https://github.com/x-mesh/gk/compare/v0.74.0...v0.75.0
[0.74.0]: https://github.com/x-mesh/gk/compare/v0.73.0...v0.74.0
[0.73.0]: https://github.com/x-mesh/gk/compare/v0.72.0...v0.73.0
[0.72.0]: https://github.com/x-mesh/gk/compare/v0.71.0...v0.72.0
[0.71.0]: https://github.com/x-mesh/gk/compare/v0.70.0...v0.71.0
[0.70.0]: https://github.com/x-mesh/gk/compare/v0.69.0...v0.70.0
[0.69.0]: https://github.com/x-mesh/gk/compare/v0.68.0...v0.69.0
[0.68.0]: https://github.com/x-mesh/gk/compare/v0.67.0...v0.68.0
[0.67.0]: https://github.com/x-mesh/gk/compare/v0.66.0...v0.67.0
[0.66.0]: https://github.com/x-mesh/gk/compare/v0.65.0...v0.66.0
[0.65.0]: https://github.com/x-mesh/gk/compare/v0.64.0...v0.65.0
[0.64.0]: https://github.com/x-mesh/gk/compare/v0.63.0...v0.64.0
[0.63.0]: https://github.com/x-mesh/gk/compare/v0.62.1...v0.63.0
[0.62.1]: https://github.com/x-mesh/gk/compare/v0.62.0...v0.62.1
[0.62.0]: https://github.com/x-mesh/gk/compare/v0.61.0...v0.62.0
[0.61.0]: https://github.com/x-mesh/gk/compare/v0.60.0...v0.61.0
[0.60.0]: https://github.com/x-mesh/gk/compare/v0.59.1...v0.60.0
[0.59.1]: https://github.com/x-mesh/gk/compare/v0.59.0...v0.59.1
[0.59.0]: https://github.com/x-mesh/gk/compare/v0.58.0...v0.59.0
[0.58.0]: https://github.com/x-mesh/gk/compare/v0.57.1...v0.58.0
[0.53.0]: https://github.com/x-mesh/gk/compare/v0.52.0...v0.53.0
[0.52.0]: https://github.com/x-mesh/gk/compare/v0.51.0...v0.52.0
[0.51.0]: https://github.com/x-mesh/gk/compare/v0.50.1...v0.51.0
[0.50.1]: https://github.com/x-mesh/gk/compare/v0.50.0...v0.50.1
[0.50.0]: https://github.com/x-mesh/gk/compare/v0.49.0...v0.50.0
[0.49.0]: https://github.com/x-mesh/gk/compare/v0.48.0...v0.49.0
[0.48.0]: https://github.com/x-mesh/gk/compare/v0.47.0...v0.48.0
[0.47.0]: https://github.com/x-mesh/gk/compare/v0.46.0...v0.47.0
[0.20.0]: https://github.com/x-mesh/gk/compare/v0.19.0...v0.20.0
[0.19.0]: https://github.com/x-mesh/gk/compare/v0.18.0...v0.19.0
[0.18.0]: https://github.com/x-mesh/gk/compare/v0.17.5...v0.18.0
[0.14.1]: https://github.com/x-mesh/gk/compare/v0.14.0...v0.14.1
[0.14.0]: https://github.com/x-mesh/gk/compare/v0.13.1...v0.14.0
[0.13.1]: https://github.com/x-mesh/gk/compare/v0.13.0...v0.13.1
[0.13.0]: https://github.com/x-mesh/gk/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/x-mesh/gk/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/x-mesh/gk/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/x-mesh/gk/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/x-mesh/gk/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/x-mesh/gk/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/x-mesh/gk/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/x-mesh/gk/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/x-mesh/gk/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/x-mesh/gk/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/x-mesh/gk/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/x-mesh/gk/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/x-mesh/gk/releases/tag/v0.1.0

## [0.1.0] - 2026-04-20

### Added

- `gk pull` — fetch + rebase with auto base-branch detection (`origin/HEAD` → `develop` → `main` → `master`). Supports `--base`, `--no-rebase`, and `--autostash`.
- `gk log` / `gk slog` — customizable short log with `--since` shortcuts (`1w`, `3d`, `12h`), `--graph`, `--limit`, and `--format`.
- `gk status` / `gk st` — concise working tree status using `git status --porcelain=v2 -z`. Shows staged, unstaged, untracked, and conflicted files plus ahead/behind counts.
- `gk branch list` — list local branches with `--stale <N>` and `--merged` filters.
- `gk branch clean` — delete merged branches while respecting the configured protected list. Supports `--dry-run` and `--force`.
- `gk branch pick` — interactive branch picker (TUI prompt with plain-list fallback for non-TTY).
- `gk continue` — continue an in-progress rebase, merge, or cherry-pick after conflict resolution. Supports `--yes` to skip prompt.
- `gk abort` — abort an in-progress rebase, merge, or cherry-pick and restore previous state. Supports `--yes` to skip prompt.
- `gk config show` — print the fully resolved configuration as YAML.
- `gk config get <key>` — print a single config value by dot-notation key.
- Config loading priority: built-in defaults → `~/.config/gk/config.yaml` (XDG) → repo-local `.gk.yaml` → `git config gk.*` → `GK_*` environment variables → CLI flags.
- Global automation flags: `--dry-run`, `--json`, `--no-color`, `--repo`, `--verbose`.
- Per-command automation flags: `--yes` (continue/abort), `--autostash` (pull).
- Safety: `LC_ALL=C` and `GIT_OPTIONAL_LOCKS=0` enforced on all git calls; `core.quotepath=false` set; user-supplied refs validated with `git check-ref-format` and separated by `--` to prevent argv injection.
- Exit code convention: 0 success, 1 general error, 2 invalid input, 3 conflict, 4 config error, 5 network error.
- goreleaser configuration for cross-platform builds (darwin/linux × amd64/arm64) and Homebrew tap distribution.
