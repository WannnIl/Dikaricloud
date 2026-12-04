# Panduan Deployment di Proxmox VE (Otomatis & Manual)

Panduan ini menjelaskan langkah demi langkah menjalankan **Dikaricloud** secara hemat *resource* di atas **Proxmox VE**, baik menggunakan **skrip installer otomatis** maupun secara manual, lengkap dengan cara menghubungkan hardisk/SSD eksternal atau ZFS pool ke dalam container.

---

## Cara 1 — Provisioner LXC dari host Proxmox (`deploy/proxmox-create-lxc.sh`)

Salin proyek ke host Proxmox, lalu jalankan dari direktori proyek sebagai root. Wizard menampilkan ID kosong berikutnya dan menerima pilihan ID lain.

```bash
bash deploy/proxmox-create-lxc.sh
```

Untuk pemasangan otomatis, isi variabel sesuai node Proxmox Anda. Perintah di bawah meminta ID kosong berikutnya dari Proxmox. Tambahkan `--ctid "$ctid"` jika sudah memilih ID.

```bash
read -r -p 'Storage rootfs Proxmox: ' rootfs_storage
read -r -p 'Direktori data di disk host: ' host_data
read -r -p 'Direktori data dalam LXC [/mnt/dikaricloud-data]: ' guest_data
read -r -p 'Direktori aplikasi dalam LXC [/opt/dikaricloud]: ' install_dir
guest_data=${guest_data:-/mnt/dikaricloud-data}
install_dir=${install_dir:-/opt/dikaricloud}

bash deploy/proxmox-create-lxc.sh -y \
  --mode docker --storage "$rootfs_storage" \
  --host-data-dir "$host_data" --guest-data-dir "$guest_data" \
  --install-dir "$install_dir"
```

Sediakan direktori data khusus di disk host yang sudah terpasang dalam mode baca-tulis, dengan path absolut tanpa symlink dan direktori induk yang sudah tersedia. Opsi `--host-data-mount` menetapkan titik mount yang diharapkan. Tambahkan `--host-data-uuid` jika filesystem memiliki UUID. Provisioner juga memeriksa bahwa sumber mount tetap sama sebelum membuat dan menyalakan LXC. Jika pilihan direktori data host dikosongkan, provisioner memakai disk LXC dan menempatkan data di `/var/lib/dikaricloud` secara bawaan.

Provisioner membuat LXC tanpa hak istimewa dengan pemetaan standar. Pada pemetaan standar, layanan ber-ID `1000:1000` di dalam LXC memakai `101000:101000` di host. Gunakan [langkah bind mount manual](#2-mount-disk-eksternal--zfs-dari-host-proxmox-ke-lxc) untuk instalasi dengan pemetaan lain.

---

## Cara 2 — Installer di dalam LXC atau VM (`deploy/install.sh`)

Jalankan wizard atau tentukan jalur sesuai instalasi di dalam LXC/VM. Pilih `docker` atau `systemd` untuk `mode`. Gunakan direktori data yang sesuai dengan bind mount atau disk yang sudah dipasang.

```bash
# Wizard interaktif
sudo bash deploy/install.sh
```

```bash
# Instalasi otomatis
read -r -p 'Mode aplikasi [docker]: ' mode
read -r -p 'Direktori aplikasi [/opt/dikaricloud]: ' install_dir
read -r -p 'Direktori data dalam LXC/VM [/mnt/dikaricloud-data]: ' guest_data
mode=${mode:-docker}
install_dir=${install_dir:-/opt/dikaricloud}
guest_data=${guest_data:-/mnt/dikaricloud-data}
sudo bash deploy/install.sh --unattended --mode "$mode" \
  --install-dir "$install_dir" --config-dir "$install_dir/config" --data-dir "$guest_data"
```

Gunakan `--install-dir` saat mengelola instalasi pada lokasi khusus.

```bash
sudo bash "$install_dir/deploy/install.sh" --status --install-dir "$install_dir"
sudo bash "$install_dir/deploy/install.sh" --update --install-dir "$install_dir"
```

Instalasi lama yang sengaja menyimpan data pada disk sistem di `/mnt/dikaricloud-data` dapat memakai `--update --data-on-rootfs` setelah lokasi data aktif dipastikan. Installer menyimpan keputusan ini pada `INSTALLER_ROOTFS_DATA_PATH` di `.env`. Jika penyimpanan kemudian dipindahkan ke disk eksternal pada jalur yang sama, hapus entri tersebut agar pemeriksaan mount kembali wajib.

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

Jalankan dari host Proxmox. Jika LXC sudah memakai bind mount untuk Dikaricloud, gunakan kembali jalur yang tercatat di konfigurasi. Untuk memasang bind mount baru, pilih slot `mpN` dan tujuan yang kosong pada konfigurasi aktif dan tertunda.

```bash
pct list
read -r -p 'CTID LXC: ' ctid
read -r -p 'Titik mount disk di host: ' disk_mount
read -r -p 'Direktori data khusus di disk host: ' host_data
read -r -p 'Tujuan bind mount dalam LXC [/mnt/dikaricloud-data]: ' guest_data
guest_data=${guest_data:-/mnt/dikaricloud-data}

findmnt --mountpoint "$disk_mount" --output TARGET,SOURCE,UUID,OPTIONS
pct config "$ctid" --current 1
pct pending "$ctid"
```

Gunakan UID/GID aplikasi yang benar. Untuk Docker, lihat `PUID` dan `PGID` pada `.env`. Untuk systemd, gunakan UID dan GID akun yang menjalankan layanan. Pada LXC yang sedang berjalan, periksa pemetaan berikut dari host. [Pemetaan UID/GID Linux](https://man7.org/linux/man-pages/man7/user_namespaces.7.html#DESCRIPTION)

```bash
pct exec "$ctid" -- cat /proc/self/uid_map
pct exec "$ctid" -- cat /proc/self/gid_map
```

Setiap baris menunjukkan ID awal dalam LXC, ID awal pada host, dan panjang rentang. Pilih rentang yang memuat UID atau GID aplikasi. Hitung ID host dengan menambah selisih antara ID aplikasi dan ID awal LXC ke ID awal host. Pada pemetaan standar `0 100000 65536`, ID aplikasi `1000` menjadi `101000`. LXC privileged dengan pemetaan identitas dan VM memakai ID aplikasi langsung pada sistem file yang mereka kelola.

Jika target dan slot sudah diverifikasi, pasang bind mount baru dengan perintah berikut. Direktori data harus berupa subdirektori khusus dengan induk yang sudah ada pada disk. Isi `host_uid` dan `host_gid` dengan nilai hasil pemetaan.

```bash
read -r -p 'Slot mount kosong, misalnya mp2: ' mount_slot
read -r -p 'UID aplikasi pada host: ' host_uid
read -r -p 'GID aplikasi pada host: ' host_gid

(
  set -euo pipefail
  [[ "$mount_slot" =~ ^mp[0-9]+$ && "$host_uid" =~ ^[0-9]+$ && "$host_gid" =~ ^[0-9]+$ ]]
  active=$(pct config "$ctid" --current 1)
  planned=$(pct config "$ctid")
  if grep -q "^${mount_slot}:" <<< "$active" || grep -q "^${mount_slot}:" <<< "$planned"; then
    printf '%s sudah dipakai oleh LXC %s.\n' "$mount_slot" "$ctid" >&2
    exit 1
  fi
  [[ "$disk_mount" == /* && "$disk_mount" != / && "$host_data" == "$disk_mount/"* && "$guest_data" == /* ]]
  [[ "$host_data" =~ ^/[a-zA-Z0-9_./-]+$ && "$guest_data" =~ ^/[a-zA-Z0-9_./-]+$ && "$guest_data" != / ]]
  [[ "$host_data" == "$(realpath -m -- "$host_data")" && "$guest_data" == "$(realpath -ms -- "$guest_data")" ]]
  findmnt --mountpoint "$disk_mount"
  parent=$(dirname -- "$host_data")
  test -d "$parent"
  test "$(findmnt -rn -o TARGET --target "$parent")" = "$disk_mount"
  if [[ ! -e "$host_data" ]]; then
    install -d -m 0750 -o "$host_uid" -g "$host_gid" -- "$host_data"
  fi
  test -d "$host_data"
  test "$(findmnt -rn -o TARGET --target "$host_data")" = "$disk_mount"
  test "$(stat -c '%u:%g' -- "$host_data")" = "$host_uid:$host_gid"
  pct set "$ctid" "--$mount_slot" "$host_data,mp=$guest_data,backup=0"
)
```

### Proteksi HDD saat LXC mulai

Aktifkan hook ini dari **host Proxmox** untuk HDD dengan UUID filesystem, misalnya ext4. Hook memastikan direktori data berada pada filesystem yang UUID-nya cocok, mount baca-tulis, dan bind mount menuju jalur data di dalam LXC. Jika pemeriksaan gagal, LXC berhenti sebelum aplikasi menulis ke direktori pengganti. Hook bekerja untuk Docker maupun systemd. [Dokumentasi hook Proxmox](https://github.com/proxmox/pve-docs/blob/master/examples/guest-example-hookscript.pl)

Isi `ctid`, `disk_mount`, `host_data`, dan `guest_data` dengan nilai dari [blok pemeriksaan bind mount](#2-mount-disk-eksternal--zfs-dari-host-proxmox-ke-lxc). Untuk LXC yang sudah memakai bind mount, cukup jalankan blok pemeriksaan itu pada node Proxmox tempat LXC berada. Jika seluruh filesystem khusus dipasang langsung sebagai sumber bind mount, `host_data` dapat sama dengan `disk_mount`. Cocokkan perangkat dan UUID melalui `lsblk -f` serta `findmnt`. Di **Datacenter → Storage**, aktifkan konten **Snippets** pada storage yang selalu tersedia untuk host. Isi ID storage yang Anda pilih.

```bash
findmnt --mountpoint "$disk_mount" --output TARGET,SOURCE,UUID,OPTIONS
pct config "$ctid" --current 1
read -r -p 'UUID filesystem HDD yang sudah diverifikasi: ' disk_uuid
read -r -p 'ID storage Snippets Proxmox: ' snippets_storage

bash deploy/proxmox-storage-guard.sh --check \
  "$ctid" "$disk_mount" "$host_data" "$disk_uuid" --guest-path "$guest_data" &&
  bash deploy/proxmox-storage-guard.sh --install \
    "$ctid" "$disk_mount" "$host_data" "$disk_uuid" "$snippets_storage" --guest-path "$guest_data"
```

Installer menjaga hook yang sudah ada pada CT, termasuk konfigurasi yang tertunda. Jika CT sudah memakai hook, panggil `--check` dari cabang `pre-start` pada hook tersebut dan teruskan status keluarnya. Jika direktori snippets belum ada, periksa lokasi storage dan buat direktori induk pada storage yang dipilih.

Periksa hook yang terpasang tanpa menyetop LXC. Proteksi berlaku pada proses start berikutnya.

```bash
pct config "$ctid" --current 1 | grep '^hookscript:'
hook_volume="$snippets_storage:snippets/dikaricloud-storage-$ctid.sh"
hook_path="$(pvesm path "$hook_volume")" && "$hook_path" "$ctid" pre-start
```

Jika boot ditolak, periksa mount HDD dan bind mount melalui `pct config "$ctid"`, lalu ulangi `--check`. Untuk melepas proteksi dengan sengaja, cocokkan `hookscript` aktif dan tertunda dengan `hook_volume` sebelum menjalankan `pct set "$ctid" --delete hookscript`. Simpan file hook jika diperlukan untuk pemulihan. Jika mengganti disk atau tujuan bind mount, jalankan pemeriksaan dengan nilai baru sebelum memasang ulang hook.

---

## 3. Opsi A — Deployment via Docker & Docker Compose (Direkomendasikan)

Dari host Proxmox, jalankan `pct enter "$ctid"` untuk masuk ke LXC pilihan Anda. Perintah berikut dijalankan di LXC Debian. Gunakan direktori tempat Anda menyimpan proyek dan konfirmasi kembali lokasi data di dalam LXC.

```bash
read -r -p 'Direktori proyek dalam LXC [/opt/dikaricloud]: ' install_dir
cd -- "${install_dir:-/opt/dikaricloud}"
test -e .env || cp .env.example .env
nano .env
```

Isi `HOST_DATA_PATH` dengan jalur bind mount di dalam LXC yang Anda pilih pada langkah sebelumnya. Isi `HOST_CONFIG_PATH` dengan direktori database pada sistem file pilihan Anda. Sesuaikan `PUID`, `PGID`, `BIND_IP`, dan `HOST_PORT` dengan instalasi. Docker memasang kedua direktori tersebut di `/data` dan `/config` di dalam kontainer aplikasi.

Pasang Docker Engine untuk versi Debian yang digunakan dan Compose v2. Jalankan perintah berikut dari direktori proyek. [Instalasi Docker Engine di Debian](https://docs.docker.com/engine/install/debian/)

```bash
docker compose up -d --build
docker compose ps dikaricloud
```

---

## 4. Opsi B — Deployment native via systemd

File `deploy/dikaricloud.service` menyediakan contoh untuk jalur standar. Untuk lokasi khusus, gunakan installer dengan pilihan `--install-dir`, `--config-dir`, dan `--data-dir` seperti pada Cara 2, atau sesuaikan `WorkingDirectory`, `EnvironmentFile`, `ExecStart`, `Environment`, dan `ReadWritePaths` pada unit yang dipasang. Gunakan UID/GID akun layanan untuk direktori yang ditulis aplikasi.

```bash
systemctl cat dikaricloud
systemctl status dikaricloud
```

---

## 5. Backup dan Pemulihan

Cadangkan database, konfigurasi, dan isi HDD dari titik pemulihan yang sama. Snapshot SQLite mencakup database, sementara data pada bind mount Proxmox harus dicadangkan terpisah.

Ikuti [panduan backup dan restore](backup-restore-guide.md) untuk membuat cadangan lengkap dan menguji pemulihan sebelum update.

---

## 6. Migrasi penyimpanan ke disk eksternal

Jika kapasitas penyimpanan mengikuti rootfs LXC atau disk OS VM, periksa sumber mount `/data` di dalam kontainer Docker. Di Compose, sumber dari host dipilih melalui `HOST_DATA_PATH` pada `.env`. `DATA_DIR` di dalam kontainer menunjuk ke `/data`.

- Untuk LXC, siapkan disk dan bind mount dengan [langkah pemasangan di host Proxmox](#2-mount-disk-eksternal--zfs-dari-host-proxmox-ke-lxc).
- Untuk VM, cari UUID filesystem dengan `lsblk -f` dan pasang disk di direktori tujuan pilihan Anda. Jika memakai `/etc/fstab`, sesuaikan UUID, titik mount, dan tipe filesystem. Pastikan mount aktif sebelum menyalin data.

Buat cadangan lebih dulu. Di LXC atau VM, buka direktori proyek Compose. Pilih sumber berdasarkan kontainer aktif dan jalur tujuan pada disk yang telah dipasang. Jalankan migrasi sambil mempertahankan pengaturan jaringan dan direktori database. Untuk instalasi yang memakai image rilis, gunakan image yang sama saat mengganti mount.

```bash
read -r -p 'Direktori proyek Compose: ' install_dir
(
  set -euo pipefail
  cd -- "$install_dir"
  container=$(docker compose ps -q dikaricloud)
  source_data=$(docker inspect --format '{{range .Mounts}}{{if and (eq .Type "bind") (eq .Destination "/data")}}{{println .Source}}{{end}}{{end}}' "$container")
  printf 'Data aktif: %s\n' "$source_data"
  read -r -p 'Direktori data tujuan: ' target_data
  read -r -p 'Titik mount disk tujuan yang sudah diverifikasi: ' target_mount

  source_data=$(realpath -e -- "$source_data")
  target_data=$(realpath -e -- "$target_data")
  [[ "$target_mount" != / && "$target_data" != "$source_data" ]]
  [[ "$target_data/" != "$source_data/"* && "$source_data/" != "$target_data/"* ]]
  findmnt --mountpoint "$target_mount"
  test "$(findmnt -rn -o TARGET --target "$target_data")" = "$target_mount"
  test -z "$(ls -A -- "$target_data")"

  docker compose stop dikaricloud
  rsync -aH --numeric-ids -- "$source_data/" "$target_data/"
  printf 'Salinan siap. Isi HOST_DATA_PATH pada .env dengan: %s\n' "$target_data"
)
```

Setelah memastikan salinan utuh, ubah `HOST_DATA_PATH` ke jalur tujuan di `.env`, lalu pasang ulang kontainer. Periksa mount dan buka salah satu file lama. Jika LXC memiliki hook yang memeriksa tujuan lama, sesuaikan proteksi di host sebelum boot berikutnya.

```bash
cd -- "$install_dir" &&
  docker compose up -d --force-recreate --no-build --pull never dikaricloud &&
  docker compose exec -T dikaricloud df -h /data
```

Jika terjadi kegagalan saat menyalin, periksa status layanan dan pertahankan `HOST_DATA_PATH` lama sebelum menyalakan kembali kontainer.
