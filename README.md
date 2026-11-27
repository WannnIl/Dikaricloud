# Dikaricloud — Self-Hosted Personal Cloud Storage

**Dikaricloud** is a lightweight, fast, and secure self-hosted personal & family cloud storage platform. It bundles a **Go** backend, **SQLite WAL** database, and **React PWA** frontend into a single container (~20–30 MB idle RAM), making it easy to run on any VPS, Linux server, homelab / Mini PC, NAS, or local machine.

---

## Key Features

- **Lightweight Single-Container Architecture:** Powered by Go (`chi`), CGO-free SQLite 3 (`WAL` mode), and React 19 / TypeScript / Tailwind CSS (PWA) with zero external database dependencies.
- **Resilient Chunked Uploads (`WriteAt`) & Folder Drag-and-Drop:** Upload multi-gigabyte files without hitting reverse-proxy body limits or timeouts, with Pause/Resume/Cancel support, per-chunk `SHA-256` verification, and automatic folder hierarchy creation.
- **`HTTP 206` Media Streaming & Rich Previews:** Built-in video and audio player with instant seeking, automatic thumbnail generation (pure Go for images, optional `FFmpeg` for videos), PDF viewer, image lightbox, inline text & Markdown editor, and streaming multi-file `.zip` downloads.
- **Multi-User, Shared Storage Pool & Flexible Sharing:** Supports per-user quotas or a dynamic shared family storage pool, invite codes for self-registration, internal *Shared with Me* access (`Viewer` / `Editor`), and public share links with password protection, expiration, download limits, and `View Only` / `Allow Download` modes.
- **Human-Readable Disk Storage:** Files are stored in a plain directory tree under `/data/users/<user_id>/files/...` without proprietary encapsulation, keeping backups and direct host recovery straightforward.
- **Security-by-Design & Built-in Maintenance:**
  - Strict directory isolation (*JailFS* `EvalSymlinks` against path traversal and symlink escapes).
  - **Argon2id** password hashing, two-factor authentication (**2FA TOTP** + recovery codes), active session management, rate limiting & account lockout, CSRF protection, and Stored-XSS mitigations.
  - Admin console for user management, Audit Logs, duplicate file detection, database optimization, and zero-downtime `VACUUM INTO` online SQLite backups.

---

## Installation (Docker Compose)

**Prerequisites:** Docker and Docker Compose v2.

1. **Clone the repository:**
   ```bash
   git clone https://github.com/<username>/dikaricloud.git
   cd dikaricloud
   ```

2. **Create your environment file:**
   ```bash
   cp .env.example .env
   ```
   Review `.env` and update the key settings as needed:

   | Variable | Purpose | Default |
   | --- | --- | --- |
   | `HOST_PORT` | Host port exposed by the web UI & API | `8080` |
   | `INITIAL_ADMIN_USER` | Initial administrator username | `admin` |
   | `INITIAL_ADMIN_PASSWORD` | Initial administrator password (leave blank to auto-generate one in container logs) | `GantiPasswordKuatIni123!` |
   | `HOST_CONFIG_PATH` | Host directory for SQLite database & app secret | `./var/config` |
   | `HOST_DATA_PATH` | Host directory for stored user files, uploads, thumbnails & backups | `./var/data` |
   | `PUID` / `PGID` | Linux host user/group IDs owning the mounted directories (`id` command) | `1000` / `1000` |

3. **Build and start the container:**
   ```bash
   docker compose up -d --build
   ```

4. **Open Dikaricloud:**
   Check startup logs if needed:
   ```bash
   docker compose logs -f dikaricloud
   ```
   Visit `http://localhost:8080` (or `http://<SERVER-IP>:8080`) in your browser and sign in with the administrator credentials configured in `.env`.

### Updating & Stopping

- **Update to the latest version:**
  ```bash
  git pull
  docker compose up -d --build
  ```
- **Stop the container:**
  ```bash
  docker compose down
  ```

---

## Local Development

1. **Start the Go backend (`http://127.0.0.1:8080`):**
   ```bash
   cd backend
   go run ./cmd/server
   ```

2. **Start the Vite frontend (`http://localhost:5173`, hot-reload):**
   ```bash
   cd frontend
   npm install
   npm run dev
   ```
   Requests to `/api/*` are automatically proxied to port `8080`.

3. **Run backend tests:**
   ```bash
   cd backend
   go test -v ./...
   ```

---

## Project Structure

```text
├── backend/                   # Go REST API v1 server, JailFS, SQLite WAL, & test suite
├── frontend/                  # React 19 + TypeScript + Vite + Tailwind CSS SPA (PWA)
├── deploy/
│   ├── docker-entrypoint.sh   # Container entrypoint & non-root PUID/PGID mapping
│   ├── install.sh             # Linux helper script (Docker / native systemd)
│   ├── dikaricloud.service    # Sample systemd unit file
│   ├── reverse-proxy-guide.md # Nginx Proxy Manager, Caddy, & Tailscale guide
│   ├── proxmox-create-lxc.sh  # Optional LXC provisioner script
│   └── proxmox-lxc-guide.md   # Optional LXC / virtualization deployment guide
├── Dockerfile                 # Multi-stage build (Node -> Go -> Alpine + FFmpeg)
├── docker-compose.yml         # Production-ready Docker Compose stack
└── .env.example               # Environment configuration template
```

---

## Additional Guides

- [Reverse Proxy (Nginx Proxy Manager, Caddy) & Tailscale Guide](deploy/reverse-proxy-guide.md)
- [Optional LXC / Virtualization Guide](deploy/proxmox-lxc-guide.md)
