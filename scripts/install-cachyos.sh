#!/usr/bin/env bash
set -euo pipefail
[[ "$(uname -s)" == Linux && "$(uname -m)" == x86_64 ]] || { echo 'Requires Linux x86_64.' >&2; exit 1; }
command -v java >/dev/null || { echo 'A full Java JDK is required; install it with: sudo pacman -S jdk-openjdk' >&2; exit 1; }
command -v javac >/dev/null || { echo 'A full Java JDK is required (javac is missing); install it with: sudo pacman -S jdk-openjdk' >&2; exit 1; }
command -v systemctl >/dev/null || { echo 'systemd user services are required.' >&2; exit 1; }
[[ -x ./mc-panel ]] || { echo 'Run from project root with ./mc-panel already built for linux/amd64.' >&2; exit 1; }
install -Dm755 ./mc-panel "$HOME/.local/bin/mc-panel"
install -Dm644 systemd/mc-panel.service "$HOME/.config/systemd/user/mc-panel.service"
mkdir -p "$HOME/.config/mc-panel" "$HOME/Desktop/servers"
if [[ ! -s "$HOME/.config/mc-panel/config.json" ]]; then
  echo 'Set a strong panel password (12+ characters). Input is hidden.'
  read -r -s -p 'New password: ' PW; echo
  printf '%s\n' "$PW" | "$HOME/.local/bin/mc-panel" -set-password
  unset PW
fi
systemctl --user daemon-reload
systemctl --user enable --now mc-panel.service
printf '\nMC Panel started on 127.0.0.1:8787.\n'
if command -v tailscale >/dev/null && tailscale status >/dev/null 2>&1; then
 echo 'For private access, run: tailscale serve --bg http://127.0.0.1:8787'
 echo 'Then browse to the CachyOS machine MagicDNS name shown by: tailscale status'
 echo 'Do NOT use Funnel, public exposure, or router port forwarding.'
else
 echo 'Install/login to Tailscale on this CachyOS host and the client PC, then use Tailscale Serve.'
fi
