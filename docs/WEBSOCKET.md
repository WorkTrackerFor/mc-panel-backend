# WebSocket API (implemented)

Connect to same-origin `/api/v1/ws` with the authenticated `mc_panel_session` cookie. The server validates the session and request Origin. The socket is read-only: commands continue to use `POST /api/v1/server/command` with `X-CSRF-Token`. Connections are closed/reconnected by the frontend with backoff.

Events use `{ "type": string, "timestamp": RFC3339Nano string, "data": object }`.

Implemented event names:
- `server.status`: initial event after connection, data includes `running`, `pid`, `uptime_seconds`.
- `server.started`: process PID.
- `server.stopped`: process PID after graceful exit.
- `server.crashed`: PID and process error after unexpected/nonzero exit.
- `console.log`: `{message, level}` streamed from stdout/stderr.
- `stats.update`: `/proc` snapshot every 10 seconds (Linux only).

The server applies a write deadline to event delivery; very slow clients are disconnected. No server-side client-command channel is accepted. Session validity is checked on upgrade; active sockets are not proactively revoked immediately at session expiry.
