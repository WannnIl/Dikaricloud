# Panduan Konfigurasi Reverse Proxy & Tailscale

Agar fitur **Chunked Upload bergiga-giga**, **HTTP `206 Partial Content` Video Seeking**, **Streaming Multi-File `.zip`**, serta **pencatatan IP Asli di Audit Log** bekerja optimal tanpa timeout maupun *disk buffering* berlebih di proxy, ikuti konfigurasi di bawah ini.

---

Untuk proxy HTTPS yang berjalan langsung di host aplikasi, pertahankan `BIND_IP=127.0.0.1`. Arahkan upstream ke `127.0.0.1:8080`. Jika proxy ada di mesin atau namespace jaringan lain, gunakan alamat privat host Dikaricloud pada `BIND_IP` dan izinkan hanya IP proxy melalui firewall.

Untuk produksi HTTPS, isi `SECURE_COOKIE=true`. Masukkan hanya IP peer proxy yang dilihat backend ke `TRUSTED_PROXIES`. Pada Docker, alamat itu dapat berupa gateway bridge. Terapkan perubahan dengan `docker compose up -d` atau jalankan kembali installer native dengan `--update`.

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
proxy_set_header X-Forwarded-For $remote_addr;
proxy_set_header X-Forwarded-Proto $scheme;
proxy_set_header X-Forwarded-Host $http_host;
```

5. Tambahkan alamat IP Nginx Proxy Manager yang terlihat oleh aplikasi ke `TRUSTED_PROXIES` di file `.env`. Misalnya, jika IP container proxy adalah `172.18.0.5`, gunakan `TRUSTED_PROXIES=127.0.0.1,::1,172.18.0.5`. Terapkan pengaturan yang sama untuk Caddy jika digunakan.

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

Akses langsung melalui IP Tailscale menggunakan alamat koneksi klien. Untuk `tailscale serve`, tambahkan alamat proxy yang terhubung ke aplikasi jika berada di luar loopback.

### Cara 1: Akses Langsung via Tailscale IP / MagicDNS
Gunakan IP antarmuka Tailscale sebagai `BIND_IP` jika Tailscale berjalan di LXC, atau IP LAN LXC jika menggunakan subnet router. Setelah itu akses lewat HP/laptop.
- `http://dikaricloud-lxc:8080` atau `http://100.x.y.z:8080`
- Karena `SECURE_COOKIE=auto` di `.env`, cookie sesi `HttpOnly` otomatis menyesuaikan baik saat kamu mengakses lewat HTTP lokal/Tailscale maupun saat diakses lewat HTTPS publik!

### Cara 2: HTTPS Resmi Otomatis di Tailnet (`tailscale serve`)
Jika fitur HTTPS MagicDNS aktif di akun Tailscale kamu, jalankan satu perintah ini di dalam LXC:

```bash
tailscale serve --bg 8080
```

Maka kamu langsung mendapat domain HTTPS valid (`https://dikaricloud-lxc.tailxxxx.ts.net`) lengkap dengan kemampuan **Install PWA** penuh di iOS & Android tanpa membuka satu pun port di router rumah!
