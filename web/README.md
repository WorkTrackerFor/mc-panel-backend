# MC Panel web frontend

React + TypeScript + Vite frontend. Build output is `dist/`; Node is needed only to develop/build, not to run it in production.

## Development

```sh
npm install
npm run dev
npm run build
```

Vite binds to `127.0.0.1:5173`. Set `VITE_API_BASE_URL` in a `.env.local` file when the API is on a different origin, for example `http://127.0.0.1:8787`; leave it empty for same-origin production. Cookies are sent with `credentials: include`. Avoid cross-origin deployments without matching backend CORS and cookie/CSRF configuration.

## Backend integration

Production should serve this `dist/` from the Go process and access the API under `/api/v1` on the same origin. Do not expose Vite's development server through Tailscale Serve. Tailscale Serve should point only to the localhost-bound Go service; do not use Funnel or port forwarding.

The frontend calls the documented auth, status, server, files, config, backup, and `/api/v1/ws` paths. The current backend prototype does not implement several of those integrations (notably WebSockets, dashboard/statistics, and some file/backup operations); corresponding UI features will report backend errors or lack live updates until the backend contract is completed. No demo data is substituted for backend responses.
