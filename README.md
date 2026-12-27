# Heimwright

Build Ansible playbooks from friendly blocks in the browser, then preview and run them from a desktop app.

- **Server** (`cmd/heimwright-server`): the web app and API. It stores playbooks and machine names. It never runs Ansible and never sees SSH keys or secrets.
- **Desktop app** (`desktop`): signs in to a server, downloads playbooks and runs them with your local Ansible. Linux and macOS.

## Development

Needs Go, Node, and Docker or Podman. Ansible is optional for the server; tests that need it look in `.venv`, then on your `PATH`:

    uv venv .venv && uv pip install --python .venv/bin/python ansible-core
    npm install

Run the server on http://localhost:8080, signing in as `ada@example.com` with the password `password`:

    make dev-oidc web dev

Checks: `make check test`. Browser test, with the server running: `npm run e2e -w web` (set `PW_CHANNEL=chrome` to use your own Chrome).

After changing Go types that the API uses, run `make generate`.

To test real runs over SSH, build the machine in `dev/testhost` with your public key as `authorized_keys`, start it with port 2222, and set `HEIMWRIGHT_TEST_KEY` to the private key's path.

### Desktop app

    sudo dnf install gtk4-devel webkitgtk6.0-devel   # Fedora
    make desktop && bin/heimwright

`CGO_ENABLED=0 go build -tags server ./desktop` builds the same app as a local web page, without the GUI libraries. It has no sign-in of its own, so use it only for testing.

## Server settings

| Variable | Default | Meaning |
|---|---|---|
| `HEIMWRIGHT_OIDC_ISSUER`, `_OIDC_CLIENT_ID`, `_OIDC_CLIENT_SECRET` | required | Your OIDC provider. Its redirect URL is `<URL>/auth/callback` |
| `HEIMWRIGHT_URL` | `http://localhost:8080` | Public address. Use HTTPS outside development |
| `HEIMWRIGHT_ADDR` | `127.0.0.1:8080` | Address to listen on |
| `HEIMWRIGHT_DATA` | `data` | Folder for the database and workspaces |
| `HEIMWRIGHT_SIGNUPS` | `closed` | `open`, `allowlist` or `closed`. The first account also needs `open` or `allowlist` |
| `HEIMWRIGHT_ALLOWLIST` | | Email addresses, separated by commas |
