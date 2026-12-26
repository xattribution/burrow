# CI

For developers. `.github/workflows/connect.yml` builds and tests the apps, the pages and the image, `channel.yml` gives people the image named in `deploy/netspline-image`, and the rest of this page is about `release.yml`.

`.github/workflows/release.yml` runs on every push to main, on `v*` tags and on pull requests.

## What runs on a pull request

`ci/jobs.sh` picks the jobs whose part of the program changed since the last run that passed. So a fix in the phone app doesn't start Windows and Mac, and what a failed or canceled run left untested is made up for by the next one. When it can't tell, everything runs, and so it does on main and for tags.

Put `[full]` in the first line of the commit message to run everything. Do that before an image goes into `deploy/netspline-image` and before an app is released: `preview` builds that image from the same commit.

Artifacts are for trying things out and are deleted after a day or two. What people get is on the releases page and in the container registry.

## Where jobs run

- **Pushes and tags** run on three self-hosted runners on the maintainer's desktop, in WSL Ubuntu (label `burrow`). The Android SDK, Rust, Go and Gradle caches stay on that machine, so a run skips most downloads. Three runners let the Go tests, the app tests and the emulator tests run at the same time.
- **Pull requests** run on GitHub's own runners. The repository is public, so code from a fork never runs on the desktop.
- Only the first one has the `emulator` label. Emulator runs use fixed ports, so they run one at a time.
- On the desktop, jobs hand the native build (the bridge and the app's library) to each other in `~ghrunner/ci-artifacts/<run id>` instead of uploading it to GitHub and downloading it again, which took minutes. Folders older than two days are deleted. The Android test reports are uploaded only when a job fails.
- Each runner has its own Samba folder and port for the SMB tests (`BURROW_SMB_DIR`, `BURROW_SMB_PORT` in the runner's `.env`).

When the desktop is off, push and tag runs wait in the queue until it is back.

## Setting up the runners

1. In Windows, sign in the GitHub CLI: `gh auth login`.
2. In PowerShell, from the repository folder, run:
   ```powershell
   $env:RUNNER_TOKEN = gh api -X POST repos/xattribution/netspline/actions/runners/registration-token --jq .token
   $env:WSLENV = "RUNNER_TOKEN"
   wsl -u root bash ci/runner-setup.sh
   Remove-Item Env:RUNNER_TOKEN
   ```

The script installs Docker, Samba and the build tools, creates a `ghrunner` user, installs the Android SDK, NDK and emulator, and installs Rust. It then registers the three runners and starts them as systemd services. Running it again updates the runners to the newest version and registers them again.

A scheduled task named "Burrow CI runners" starts WSL when the maintainer signs in to Windows and keeps it running, so the runners stay online.
