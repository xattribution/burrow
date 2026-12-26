#!/bin/sh
# Which jobs a pull request needs: those whose part of the program changed since the last
# run of this workflow that passed. Not since the last upload: a run that failed or was
# canceled has tested nothing. When anything is unclear, all of them. A commit whose
# first line has [full] asks for all; an image or an app is only released after such a run.
#   ci/jobs.sh FILE...            the jobs for these files (for the test)
#   WORKFLOW=x.yml BRANCH=y ci/jobs.sh     in a run, writes jobs=[...] for $GITHUB_OUTPUT
set -u
ALL="linux web upgrade container windows mac server preview native test android android-device"

files() { # one path a line -> jobs
  while IFS= read -r f; do
    case "$f" in
      android/*) echo native android android-device test ;; # test: the help is checked against the phone's words
      internal/drive/*_windows*.go|internal/drive/cloudfiles/*) echo windows linux ;;
      internal/drive/*_darwin*.go|desktop/package/*mac*.sh) echo mac linux ;;
      apple/*.md) echo server ;;
      apple/*) echo mac ;;
      desktop/*) echo linux windows mac ;;
      web/*|internal/help/*) echo web server container preview native test ;;
      docs/*|README.md|LICENSE|.github/*.md|.github/ISSUE_TEMPLATE/*|deploy/*.md|deploy/netspline-image|.github/workflows/channel.yml) echo server ;;
      '') ;;
      *) echo "$ALL" ;;
    esac
  done | tr ' ' '\n' | sort -u | paste -sd' ' -
}
json() { printf '["%s"]\n' "$(echo "$1" | sed 's/ /","/g')"; }

if [ $# -gt 0 ]; then printf '%s\n' "$@" | files; exit; fi
all() { echo "all jobs: $1" >&2; echo "jobs=$(json "$ALL")"; exit; }
[ "${GITHUB_EVENT_NAME:-}" = pull_request ] || all "not a pull request"
git log -1 --format=%s | grep -qF '[full]' && all "asked for"
last=$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/$WORKFLOW/runs?branch=$BRANCH&event=pull_request&status=success&per_page=1" --jq '.workflow_runs[0].head_sha // ""') || all "GitHub didn't say what passed last"
[ -n "$last" ] || all "nothing passed yet"
git merge-base --is-ancestor "$last" HEAD 2>/dev/null || all "$last isn't part of this"
changed=$(git -c core.quotePath=off diff --name-only "$last" HEAD) || all "no comparison"
jobs=$(printf '%s\n' "$changed" | files)
echo "since $last: ${jobs:-nothing}" >&2
echo "jobs=$(json "$jobs")"
