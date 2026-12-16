# Antigravity handoff — MC Panel

This document is for the next coding agent taking over the project. It is intentionally separate from the end-user `README.md`; do not replace the install guide with this file. Keep it under 10,000 tokens when updating.

## Project and deployment

- Public source repo: https://github.com/WorkTrackerFor/mc-panel-backend
- Release: https://github.com/WorkTrackerFor/mc-panel-backend/releases/tag/v0.1.0 (`MC-Panel-CachyOS.tar.gz`)
- Purpose: each owner runs their own Minecraft Java server panel on Arch Linux/CachyOS. The public repo/release does **not** host, expose, or connect to the maintainer's live server.
- Security boundary: Go binds to `127.0.0.1:8787`; remote administration is intended through **Tailscale Serve only**. Never add Funnel, public binds, router forwarding, or a public proxy.
- Installer package: extract the whole `MC-Panel-CachyOS` folder onto the Linux Desktop. From a terminal run `cd ~/Desktop/MC-Panel-CachyOS && chmod +x ./mc-panel ./scripts/install-cachyos.sh && ./scripts/install-cachyos.sh`. The installer needs the binary and adjacent `scripts/` and `systemd/` directories.
- Existing user's CachyOS files are not accessible from this coding workspace. Do not claim a change has been installed on that machine. For updates, stop Minecraft gracefully in the panel, verify it is offline, then stop/restart the panel service and replace the binary. Never update the service while Minecraft is still running; the Java process is in the service cgroup.

## Stack and layout

- Backend: Go 1.22 module `mc-panel-backend`, Gorilla WebSocket. Entry point `cmd/panel/main.go`; API/process/files/backups in `internal/api`; process stats in `internal/stats`; embedded SPA in `internal/webui`.
- Frontend: React + TypeScript + Vite + Tailwind + Lucide icons under `web/src`.
- Important files: `internal/api/api.go`, `servers.go`, `server_management.go`, `players.go`, `console_logs.go`, `minecraft_logs.go`, `runtime_metrics.go`; UI `App.tsx`, `ServersPage.tsx`, `PlayersPage.tsx`, `LogsPage.tsx`, `FileManager.tsx`, `style.css`.
- Runtime config/password: `~/.config/mc-panel/config.json`. Aggregate JSONL console history: `~/.config/mc-panel/config.json.console.log`. Per-run text files: `~/.config/mc-panel/logs/`.
- Fresh install defaults are home-relative: `$HOME/Desktop/server`, `server.jar`, Java `java`, heap `-Xms1G -Xmx2G`; managed new-server folders are under `$HOME/Desktop/servers`.

## Current features

- Authenticated local panel, CSRF-protected writes, server lifecycle/console, file manager, settings, ZIP backups, and embedded frontend.
- Animated blue/lilac server hub. Create makes a dedicated directory. Auto-detect scans **direct child folders** of the configured managed servers root for a JAR directly inside each folder. Per-server logo accepts PNG/JPEG up to 200 KB and 1024×1024; the data URL is stored in the config.
- Delete is intentionally limited to stopped, inactive server profiles whose folders are direct children of the managed servers root. The user confirms by typing the exact name. The active server and legacy paths outside the managed root are not deletable through this action.
- Players combines names/stats from `usercache.json`, `stats/`, current/rotated Minecraft logs, and stored console history. A clickable profile offers confirmed OP/deop/ban/pardon/kick console commands; actions require a running server. OP/ban badges are read from `ops.json` and `banned-players.json`.
- Overview requests Paper/Spigot `tps` every 30 seconds while running and displays parsed 1m TPS (plus 5m/15m in status). Servers without a supported `tps` command show no TPS.
- Aggregate console history is uncapped, imports available Minecraft `logs/*.log` and `*.log.gz`, and is shown on Console and Log pages with severity coloring. Each panel-managed run gets a separate UTC start-to-stop file listed/downloadable on Log page.
- File manager supports multiple individual files and whole-folder uploads, preserving relative paths.

## Build and verification

From repo root:

```sh
cd web && npm ci && npm run build
cd ..
rm -rf internal/webui/dist && mkdir -p internal/webui/dist && cp -a web/dist/. internal/webui/dist/
gofmt -w cmd internal
go test ./...
go vet ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o mc-panel-linux-amd64 ./cmd/panel
```

After a UI change, always rebuild and sync `internal/webui/dist` before building the binary; otherwise the release executable may serve stale UI. The last recorded checks passed frontend build, Go tests, vet, and Linux x86_64 cross-build. Cross-build is not a native CachyOS smoke test.

## Known mistakes, limitations, and things not to regress

1. **Do not reintroduce `/home/h` defaults.** That was an earlier hard-coded path that prevented other Arch users from installing. New default paths now use `os.UserHomeDir()` in both `api.New` and password provisioning. Existing config is authoritative and must not be rewritten on updates.
2. **Do not reset or lower an existing heap.** Older installs can contain `-Xms6656M -Xmx6656M`; fresh installs now default to 1G/2G, but existing non-empty `jvm_args` are preserved. The UI warns about high memory use.
3. **Do not treat public source as a public panel.** Runtime must remain loopback-bound and tailnet-only. Never include runtime config, password hashes, worlds, backups, local handoff notes, or credentials in commits/releases.
4. **Do not use the first-install script for updates.** Existing installations should replace the binary/service only after Minecraft has stopped gracefully. Preserve `config.json`, aggregate logs, worlds, and backups.
5. **History can be large.** Aggregate console history is deliberately uncapped and currently loaded/sent as a full collection. This meets the user's “all history” request but can use significant RAM and make UI rendering slow on very large logs. Scanner limits also mean exceptionally large single lines can stop reading a source file; test before changing limits/retention.
6. **Past player history is only as complete as the files available.** Deleted/rotated-away logs, missing `usercache.json`, or deleted stats cannot be reconstructed. `usercache.json` itself is not an unlimited lifetime ledger.
7. **TPS is implementation-dependent.** The `tps` console command works on Paper/Spigot-like servers; vanilla may not support it. Do not claim universal TPS measurement. The periodic request appears in console history.
8. **Session logs need a normal process exit to finalize the filename.** An abrupt backend/system shutdown may leave a `*_to-running.log` file. Do not overwrite/delete those files during routine updates.
9. **Auto-detect is scoped.** It does not scan the entire disk or recurse. It scans direct managed-server subfolders and looks for a JAR in each folder; explain this limitation in UI/help text.
10. **Deletion is destructive by design but guarded.** Keep exact-name confirmation, active-server protection, and managed-root path checks. Never broaden it to arbitrary configured directories or delete anything during development without explicit user consent.
11. Filesystem checks still have a known symlink TOCTOU race in parts of the file API; this remains a prototype, not security-audited production software. Sessions are memory-only and require login again after backend restart.
12. Local-only files `GEMINI.md` and `CHAT_HANDOFF.md` are intentionally ignored by Git. Do not publish or copy their personal environment notes into public docs.

## Release/update workflow

- User-facing install instructions are in `README.md` and package `READ-ME-FIRST.txt`; update safety steps are in `UPDATE-INSTALL.txt`.
- The public release asset is `MC-Panel-CachyOS.tar.gz`. When publishing a new release, rebuild/sync the embedded frontend, cross-build the binary, stage only `mc-panel`, `scripts/install-cachyos.sh`, `systemd/mc-panel.service`, user instructions, and checksum, then upload the archive. Do not package `mc-panel.previous*` files.
- Keep descriptions explicit: Arch Linux/CachyOS self-hosting only; Tailscale Serve private access; not a hosted/public control panel.
- Current repo visibility is public by the owner's request, but the user's live server remains private and tailnet-only.

## UI/product follow-ups

- Test the first-install steps on a clean Arch/CachyOS user account, especially Desktop folder paths and first password setup.
- Test server discovery, logo upload, typed delete, permission commands, session-log finalization/download, and TPS on Paper/Spigot in a real playtest.
- Consider paginated/virtualized logs without losing full backend retention; consider a true online-player source and removal/reset of a custom logo if requested.
- Keep UI text original; use colorful, readable styling and reduced-motion support rather than copying another panel's assets/layout.

