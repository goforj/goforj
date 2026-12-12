# Lighthouse URL

The framework serves the dashboard and API at `/lighthouse` on the HTTP App. Open `http://localhost:3000/lighthouse` or substitute the App's configured port. The stock dashboard uses `/lighthouse/` as its asset base.

`LIGHTHOUSE_URL` selects the agent's WebSocket destination. For example, an agent on the same host can use `ws://127.0.0.1:3000/lighthouse/ws/agent`. Use `LIGHTHOUSE_SECRET` on both processes. To connect a remote agent or serve the dashboard behind a proxy, enable remote access on the server. See [Connect to Lighthouse](upgrades/lighthouse-ui.md#connect-to-lighthouse).
