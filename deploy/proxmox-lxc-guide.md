# Panduan Deployment di Proxmox VE (Otomatis & Manual)

Panduan ini menjelaskan langkah demi langkah menjalankan **Dikaricloud** secara hemat *resource* di atas **Proxmox VE**, baik menggunakan **skrip installer otomatis** maupun secara manual, lengkap dengan cara menghubungkan hardisk/SSD eksternal atau ZFS pool ke dalam container.

---

## Cara 1 — Otomatis 1 Perintah dari Host Proxmox (`deploy/proxmox-create-lxc.sh`)

Jika kamu ingin membuat container Debian 12 LXC baru, memasang bind-mount HDD/ZFS otomatis (termasuk pemetaan `chown 101000:101000`), serta memasang Dikaricloud langsung dari **Shell Node Proxmox (`root@pve`)**:

```bash
# Salin proyek Dikaricloud ke Proxmox Host (misal /root/dikaricloud), lalu jalankan:
cd /root/dikaricloud

# Mode interaktif (wizard):
bash deploy/proxmox-create-lxc.sh

# Atau mode otomatis penuh (contoh CTID 105, IP statis, bind-mount HDD Proxmox):
bash deploy/proxmox-create-lxc.sh -y \
  --ctid 105 \
  --mode docker \
  --storage local-lvm \
  --ip 192.168.1.50/24 --gw 192.168.1.1 \
  --host-data-dir /mnt/pve/storage-hdd/dikaricloud-data
```

Gunakan path absolut khusus Dikaricloud tanpa symlink dan pastikan direktori induknya sudah tersedia di disk host. Provisioner memberi kepemilikan `101000:101000` hanya pada direktori baru. Direktori yang sudah ada harus memiliki kepemilikan tersebut dan mengikuti struktur penyimpanan Dikaricloud.

---

## Cara 2 — Skrip Installer Otomatis di Dalam LXC / VM (`deploy/install.sh`)

Jika kamu sudah memiliki LXC / VM Debian (11/12/13) atau Ubuntu (22.04/24.04), jalankan skrip ini di dalam container/server:

```bash
# Wizard interaktif (bisa pilih Docker Compose atau Native Systemd ~20 MB RAM):
sudo bash deploy/install.sh

# Otomatis Docker Compose (tambahkan --bind-ip 192.168.1.50 untuk akses via IP LAN LXC):
sudo bash deploy/install.sh --unattended --mode docker --data-dir /mnt/dikaricloud-data

# Otomatis Native Systemd (ultra-ringan tanpa Docker):
sudo bash deploy/install.sh --unattended --mode systemd --data-dir /mnt/dikaricloud-data

# Perintah pemeliharaan setelah terpasang:
sudo bash /opt/dikaricloud/deploy/install.sh --status     # Cek status & kapasitas pool disk
sudo bash /opt/dikaricloud/deploy/install.sh --update     # Update versi tanpa menghapus data
sudo bash /opt/dikaricloud/deploy/install.sh --uninstall  # Hapus service saja (data tetap aman)
```

---

## Cara 3 — Panduan Manual Step-by-Step

### 1. Spesifikasi LXC Container yang Disarankan

Dikaricloud dirancang sangat ringan (idle RAM ~20–30 MB). Untuk penggunaan rumah / keluarga 24/7:

- **Template OS:** Debian 12 (Bookworm) Standard
- **Tipe Container:** *Unprivileged Container* (`nesting=1,keyctl=1` aktif di tab *Options -> Features* agar Docker berjalan lancar)
- **CPU:** 1 – 2 Core
- **RAM:** 512 MB – 1024 MB (Swap: 512 MB)
- **Root Disk (`/config`):** 8 GB di SSD/NVMe Proxmox (untuk OS + Docker image + database SQLite WAL cepat)
- **Data Disk (`/data`):** Bind-mount ke HDD/SSD kapasitas besar / ZFS dataset terpisah

---

## 2. Mount Disk Eksternal / ZFS dari Host Proxmox ke LXC

Jalankan langkah berikut di **Shell Host Proxmox (Node PVE)**, misalnya ID LXC kamu adalah `105` dan disk besar sudah ter-mount di host pada `/mnt/pve/storage-hdd`:

```bash
# 1. Buat direktori khusus data Dikaricloud di disk fisik Proxmox
mkdir -p /mnt/pve/storage-hdd/dikaricloud-data

# 2. PENTING untuk Unprivileged LXC:
# Di Unprivileged LXC Proxmox, UID 0..65535 di dalam LXC dipetakan ke 100000..165535 di Host.
# Karena container Dikaricloud berjalan dengan PUID=1000 & PGID=1000, maka di Host Proxmox pemiliknya adalah 101000:101000!
chown 101000:101000 /mnt/pve/storage-hdd/dikaricloud-data
chmod 750 /mnt/pve/storage-hdd/dikaricloud-data

# 3. Pasang bind-mount ke LXC ID 105 (backup=0 pada mp0 opsional jika data disk besar di-backup terpisah)
pct set 105 -mp0 /mnt/pve/storage-hdd/dikaricloud-data,mp=/mnt/dikaricloud-data
```

> **Catatan Jika Memakai VM Penuh (QEMU) atau Privileged LXC:**
> Cukup jalankan `chown -R 1000:1000 /mnt/dikaricloud-data` langsung di dalam VM/LXC tanpa offset `100000`.

---

## 3. Opsi A — Deployment via Docker & Docker Compose (Direkomendasikan)

Masuk ke dalam shell LXC Debian (`pct enter 105` atau SSH):

```bash
# 1. Install Docker & Docker Compose plugin (jika belum ada)
apt update && apt install -y ca-certificates curl git
install -m 0755 -d /etc/apt/keyrings
curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc
echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian bookworm stable" > /etc/apt/sources.list.d/docker.list
apt update && apt install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin

# 2. Siapkan folder aplikasi & konfigurasi
mkdir -p /opt/dikaricloud/config
cd /opt/dikaricloud
# Salin seluruh isi repository ini ke /opt/dikaricloud (via git clone / scp)

# 3. Buat file .env dari template
cp .env.example .env
nano .env
```

Pastikan bagian berikut pada `.env` sudah disesuaikan:
```ini
PUID=1000
PGID=1000
HOST_CONFIG_PATH=/opt/dikaricloud/config
HOST_DATA_PATH=/mnt/dikaricloud-data
INITIAL_ADMIN_USER=admin
INITIAL_ADMIN_PASSWORD=
```

Jalankan build & start container:
```bash
docker compose up -d --build
docker compose logs -f dikaricloud
```

Cek status kesehatan container:
```bash
docker ps
# Kolom STATUS akan menampilkan: Up ... (healthy)
```

---

## 4. Opsi B — Deployment Non-Docker via `systemd` (Ultra-Ringan Murni LXC)

Jika kamu ingin menjalankan binary tunggal tanpa Docker sama sekali di Debian LXC (~18 MB RAM idle!):

```bash
# 1. Buat user khusus non-root (UID 1000) & pasang ffmpeg
apt update && apt install -y ffmpeg ca-certificates tzdata
useradd -u 1000 -m -s /usr/sbin/nologin dikaricloud || true

# 2. Siapkan struktur direktori di /opt/dikaricloud
mkdir -p /opt/dikaricloud/config /opt/dikaricloud/dist /mnt/dikaricloud-data
# Salin binary hasil build Linux `dikaricloud` ke /opt/dikaricloud/dikaricloud
# Salin isi `frontend/dist/*` ke /opt/dikaricloud/dist/
# Salin `.env.example` menjadi `/opt/dikaricloud/.env`

chown root:root /opt/dikaricloud /opt/dikaricloud/dikaricloud
chown -R root:root /opt/dikaricloud/dist
chmod 0755 /opt/dikaricloud /opt/dikaricloud/dikaricloud /opt/dikaricloud/dist
chown root:dikaricloud /opt/dikaricloud/.env
chmod 0640 /opt/dikaricloud/.env
chown -R dikaricloud:dikaricloud /opt/dikaricloud/config /mnt/dikaricloud-data

# 3. Aktifkan systemd service
cp deploy/dikaricloud.service /etc/systemd/system/dikaricloud.service
systemctl daemon-reload
systemctl enable --now dikaricloud
systemctl status dikaricloud
```

---

## 5. Strategi Backup Aman (Database SQLite WAL + File Fisik)

1. **Snapshot LXC / Proxmox Backup Server (PBS):** Aman dilakukan langsung kapan saja karena SQLite berjalan dalam mode `WAL` (`synchronous=NORMAL`) dan penyimpanan fisik berada di struktur manusia-terbaca `/mnt/dikaricloud-data/users/<user_id>/files/`.
2. **Online Backup File Database Saja (Tanpa Matikan Aplikasi):**
   ```bash
   sqlite3 /opt/dikaricloud/config/dikaricloud.db ".backup '/mnt/dikaricloud-data/dikaricloud-db-backup.sqlite'"
   ```

---

## 6. Troubleshooting & Migrasi: Mengapa "Pool Penyimpanan" Hanya ~30 GB Padahal Punya HDD 1 TB?

Jika di sidebar **Pool Penyimpanan** hanya terbaca ~30 GB (bukan ~931 GiB / 1 TB), penyebabnya adalah folder data Dikaricloud masih berada di partisi root OS (`rootfs` LXC atau disk OS VM) melalui default `HOST_DATA_PATH=./var/data`, bukan di HDD 1 TB yang ter-mount. Mengubah `DATA_DIR` di `.env` saat memakai Docker Compose juga tidak berpengaruh karena `docker-compose.yml` mengikat `DATA_DIR=/data` di dalam container ke `HOST_DATA_PATH` di host.

### Langkah A — Pasang HDD 1 TB ke `/mnt/dikaricloud-data`

- **Jika memakai Unprivileged LXC (dari Shell Host Proxmox `root@pve`):**
  ```bash
  mkdir -p /mnt/pve/storage-hdd/dikaricloud-data
  chown -R 101000:101000 /mnt/pve/storage-hdd/dikaricloud-data
  pct set 105 -mp0 /mnt/pve/storage-hdd/dikaricloud-data,mp=/mnt/dikaricloud-data
  ```
- **Jika memakai QEMU VM (dari dalam Shell VM):**
  Cari UUID partisi HDD 1 TB lewat `lsblk -f` / `blkid`, lalu tambahkan ke `/etc/fstab`:
  ```fstab
  UUID=<UUID-PARTISI-1TB>  /mnt/dikaricloud-data  ext4  defaults,nofail  0  2
  ```
  Lalu mount & atur kepemilikan UID/GID `1000:1000`:
  ```bash
  mkdir -p /mnt/dikaricloud-data
  mount -a
  chown -R 1000:1000 /mnt/dikaricloud-data
  ```

### Langkah B — Migrasi Data Lama, Update `.env`, & Recreate Container

Jalankan di dalam LXC/VM tempat `docker-compose.yml` berada:

```bash
cd /opt/dikaricloud

# 1. Hentikan container sementara agar konsistensi file & metadata terjaga
docker compose down

# 2. Migrasi seluruh file dari ./var/data/ ke HDD 1 TB (pertahankan permission & struktur)
rsync -avhP ./var/data/ /mnt/dikaricloud-data/

# 3. Pastikan kepemilikan di dalam LXC/VM sesuai PUID/PGID (1000:1000)
chown -R 1000:1000 /mnt/dikaricloud-data

# 4. Ubah HOST_DATA_PATH di .env ke /mnt/dikaricloud-data (bukan DATA_DIR!)
sed -i 's|^HOST_DATA_PATH=.*|HOST_DATA_PATH=/mnt/dikaricloud-data|' .env

# 5. Recreate container agar bind-mount baru aktif
docker compose up -d --force-recreate

# 6. Verifikasi dari dalam container bahwa /data sudah membaca disk ~931G (1 TB)
docker compose exec dikaricloud df -h /data
```
