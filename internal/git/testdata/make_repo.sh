#!/bin/sh
# Builds the repository the working-tree fixture cases run in: two commits, then an unstaged
# edit, a staged edit, a deleted file, a staged rename, untracked files, and an ignored file.
# Usage: make_repo.sh EMPTY-FOLDER
set -e
cd "$1"
git init -q .
git config user.email test@example.com
git config user.name Test
git config commit.gpgsign false
export GIT_AUTHOR_DATE=2020-01-01T00:00:00Z GIT_COMMITTER_DATE=2020-01-01T00:00:00Z
mkdir -p sub
printf 'one\ntwo\n' > a.txt
printf 'keep\n' > sub/b.txt
printf 'gone\n' > c.txt
printf 'move me\na line long enough to be found again\n' > old.txt
printf 'ignored.log\n' > .gitignore
git add -A
git commit -qm first
printf 'one\nTWO\n' > a.txt
printf 'x\n' > sub/new.txt
git add -A
git commit -qm second
printf 'one\nTWO\nthree\n' > a.txt
printf 'keep\nstaged\n' > sub/b.txt
git add sub/b.txt
rm c.txt
git mv old.txt renamed.txt
printf 'u\n' > untracked.txt
printf 'u2\n' > sub/u2.txt
mkdir -p .ribbon
printf '{}' > .ribbon/notes.json
printf 'i\n' > ignored.log
