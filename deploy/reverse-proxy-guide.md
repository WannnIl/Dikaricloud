# Panduan Konfigurasi Reverse Proxy & Tailscale

Agar fitur **Chunked Upload bergiga-giga**, **HTTP `206 Partial Content` Video Seeking**, **Streaming Multi-File `.zip`**, serta **pencatatan IP Asli di Audit Log** bekerja optimal tanpa timeout maupun *disk buffering* berlebih di proxy, ikuti konfigurasi di bawah ini.

---

## 1. Nginx Proxy Manager (NPM) — Paling Umum di Proxmox

1. Buka dashboard **Nginx Proxy Manager** -> **Hosts** -> **Proxy Hosts** -> **Add Proxy Host**.
2. Pada tab **Details**:
   - **Domain Names:** `drive.domainkamu.com`
   - **Scheme:** `http`
   - **Forward Hostname / IP:** IP lokal LXC Proxmox kamu (mis. `192.168.1.50`)
   - **Forward Port:** `8080`
   - Aktifkan **Block Common Exploits** dan **Websockets Support**.
3. Pada tab **SSL**:
   - Pilih sertifikat Let's Encrypt, aktifkan **Force SSL**, **HTTP/2 Support**, dan **HSTS Enabled**.
4. **PENTING — Buka tab `Advanced`**, lalu tempelkan konfigurasi berikut di kotak **Custom Nginx Configuration**:

```nginx
# Ukuran per chunk Dikaricloud default adalah 10 MB.
# Set 50M (atau 100M jika kamu menaikkan CHUNK_SIZE_BYTES di .env) agar chunk tidak pernah ditolak 413!
client_max_body_size 50M;

# Matikan request & response buffering agar:
# 1) Upload file puluhan GB langsung diteruskan ke Dikaricloud tanpa memenuhi disk temp NPM
# 2) Streaming video 4K (HTTP 206 Partial Content) & download .zip langsung mengalir real-time!
proxy_request_buffering off;
proxy_buffering off;

# Timeout panjang untuk koneksi download .zip besar atau jaringan seluler lambat
proxy_read_timeout 3600s;
proxy_send_timeout 3600s;

# Teruskan informasi protokol & IP asli pengunjung ke middleware Trusted Proxy Dikaricloud
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
proxy_set_header X-Forwarded-Proto $scheme;
proxy_set_header X-Forwarded-Host $host;
```

5. Pastikan IP container/VM Nginx Proxy Manager kamu berada di dalam jangkauan `TRUSTED_PROXIES` pada file `.env` Dikaricloud (secara default `10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10` sudah mencakup seluruh IP LAN privat & Docker).

---

## 2. Konfigurasi Caddy (Alternatif super simpel)

Jika kamu memakai **Caddy** sebagai reverse proxy, cukup tambahkan blok berikut di `Caddyfile` (Caddy otomatis mengatur `X-Forwarded-For`, `X-Forwarded-Proto`, HTTP/2, dan *unbuffered streaming*):

```caddyfile
drive.domainkamu.com {
    request_body {
        max_size 50MB
    }

    reverse_proxy 192.168.1.50:8080 {
        flush_interval -1
    }
}
```

---

## 3. Akses Pribadi via Tailscale VPN (Tanpa Buka Port Router!)

Dikaricloud sudah menyertakan subnet CGNAT Tailscale (`100.64.0.0/10`) secara bawaan di `TRUSTED_PROXIES`.

### Cara 1: Akses Langsung via Tailscale IP / MagicDNS
Pasang Tailscale di dalam LXC atau subnet router Proxmox, lalu akses langsung dari HP/Laptop:
- `http://dikaricloud-lxc:8080` atau `http://100.x.y.z:8080`
- Karena `SECURE_COOKIE=auto` di `.env`, cookie sesi `HttpOnly` otomatis menyesuaikan baik saat kamu mengakses lewat HTTP lokal/Tailscale maupun saat diakses lewat HTTPS publik!

### Cara 2: HTTPS Resmi Otomatis di Tailnet (`tailscale serve`)
Jika fitur HTTPS MagicDNS aktif di akun Tailscale kamu, jalankan satu perintah ini di dalam LXC:

```bash
tailscale serve --bg 8080
```

Maka kamu langsung mendapat domain HTTPS valid (`https://dikaricloud-lxc.tailxxxx.ts.net`) lengkap dengan kemampuan **Install PWA** penuh di iOS & Android tanpa membuka satu pun port di router rumah!
