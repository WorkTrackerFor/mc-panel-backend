# MC Panel — self-hosting only

This is a **self-hosted Minecraft Java server panel for Arch Linux and Arch-based distributions such as CachyOS**. The public repository shares the software and installer; it does not host or connect to anyone else's server. Each person runs their own copy. The backend binds to `127.0.0.1:8787`; use Tailscale Serve for private remote access. Never use Funnel, public binds, router port forwarding, or a public reverse proxy.

New installs default to `$HOME/Desktop/server`, `java`, `server.jar`, and a conservative `-Xms1G -Xmx2G` heap. Existing config and JVM settings are preserved on update.

## Install on Arch Linux / CachyOS

The runtime requires a **full Java JDK**, compatible with the Minecraft server (for Java 21, install OpenJDK 21; the current installer checks for both `java` and `javac`). On CachyOS:

```sh
sudo pacman -S jdk-openjdk
java -version
javac -version
```

Download the latest `MC-Panel-CachyOS.tar.gz` from the repository’s **Releases** page and extract it. Copy the whole `MC-Panel-CachyOS` folder to the Linux Desktop. The installer needs the binary and the `systemd/` folder beside it, so do not copy only the script. Optionally verify the binary with `sha256sum -c SHA256SUMS.txt`. Open a terminal and run:

```sh
cd ~/Desktop/MC-Panel-CachyOS
chmod +x ./mc-panel ./scripts/install-cachyos.sh
./scripts/install-cachyos.sh
```

The installer sets up the user service, asks for a 12+ character panel password on first install, and starts the panel. If you already have a server at `~/Desktop/server/server.jar`, it is used as the Main Server. Otherwise, open the panel, create a world folder, select it, and upload your server JAR through File Manager.

The installer keeps the backend bound to `127.0.0.1:8787`. For private remote access, use Tailscale Serve only:

```sh
tailscale serve --bg http://127.0.0.1:8787
```

Do not use Funnel, public binds, router forwarding, or a public reverse proxy.

For an update, copy the latest release folder to the Desktop, stop Minecraft gracefully from the panel, and verify it is offline. Then:

```sh
cd ~/Desktop/MC-Panel-CachyOS
systemctl --user stop mc-panel
install -Dm755 ./mc-panel "$HOME/.local/bin/mc-panel"
install -Dm644 ./systemd/mc-panel.service "$HOME/.config/systemd/user/mc-panel.service"
mkdir -p "$HOME/Desktop/servers"
systemctl --user daemon-reload
systemctl --user start mc-panel
systemctl --user status mc-panel
```

Refresh the existing Tailscale HTTPS/MagicDNS page and sign in again. Never delete or replace `~/.config/mc-panel/config.json`, the Minecraft server directory, or its backups. The installer prepares an empty `~/Desktop/servers` directory for future server profiles. The executable contains the website; Go and Node are build-time tools only and are not needed on CachyOS.

## Features

An animated server hub creates isolated server folders, auto-detects JARs under the managed servers folder, supports per-server PNG/JPEG logos, and can delete inactive managed servers after a typed confirmation. The panel includes a persistent full console history with error coloring, imported previous Minecraft logs, named per-run start-to-stop log files, a live Paper/Spigot TPS tile, and a player roster with clickable OP/deop/ban/unban/kick actions. It also supports multi-file and whole-folder uploads, safe ZIP extraction, text editing, Java/JVM settings, and full-server ZIP backups. Aggregate logs survive browser reloads and panel restarts and have no retention cap.

The Players page combines names from `usercache.json` and available current/rotated server logs with the Minecraft `stats/`, `ops.json`, and `banned-players.json` files. TPS is obtained by periodically querying the `tps` console command; this requires Paper/Spigot or another server implementation that supports that command. If old Minecraft logs, user-cache entries, or player stats were deleted before the panel was installed, those missing records cannot be reconstructed. Auto-detect scans direct child folders of the configured managed `servers` directory and adds folders containing a JAR.

## Maintainer handoff

For the next AI/developer, see [ANTIGRAVITY_HANDOFF.md](ANTIGRAVITY_HANDOFF.md) for architecture, build/release steps, known mistakes, limitations, and safety notes.

## Development checks

```sh
cd web && npm ci && npm run build
cd ..
./scripts/sync-web.sh
gofmt -w cmd internal
go test ./...
go vet ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o mc-panel-linux-amd64 ./cmd/panel
```

Use `scripts/install-cachyos.sh` only for the first install. This is a self-hosted prototype, not a security-audited production product; filesystem race resistance and independent security review remain outstanding. Keep your runtime private behind localhost/Tailscale. Never commit panel credentials, server data, worlds, or backups. Default install paths are based on the Linux user's home directory, not a specific username.
