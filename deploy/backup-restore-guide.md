# Backup dan restore Dikaricloud

Cadangan lengkap mencakup konfigurasi aplikasi, database SQLite, dan isi penyimpanan file dari titik pemulihan yang sama. Simpan cadangan di disk terpisah atau server backup dengan ruang yang cukup. Batasi akses dan enkripsi media cadangan karena berisi file pengguna dan kunci aplikasi.

| Yang dicadangkan | Isinya |
| --- | --- |
| Direktori konfigurasi aktif | Database, file pendamping SQLite jika ada, dan `.app_secret` jika aplikasi membuat dan menggunakannya |
| Direktori data aktif | File unggahan, Sampah, unggahan yang masih tertunda, dan data yang dikelola aplikasi |
| File `.env` aktif | Pengaturan penyimpanan, port, proxy, dan `APP_SECRET` jika diisi |
| Rilis yang sedang berjalan | File Compose dan salinan image yang sedang dipakai, atau unit systemd dan artefak rilis |

Snapshot dari halaman admin mencadangkan database SQLite. Cadangkan isi bind mount LXC secara terpisah, termasuk bind mount pada slot `mpN` Proxmox dengan `backup=0`. [File WAL SQLite](https://www.sqlite.org/wal.html#the_wal_file) · [Bind mount Proxmox](https://github.com/proxmox/pve-docs/blob/master/pct.adoc#bind-mount-points)

## Buat cadangan sebelum update

Langkah Docker Compose berikut mengasumsikan Dikaricloud sedang berjalan. Jalankan perintah di Bash sebagai root pada mesin Linux tempat Compose berjalan. Untuk deployment Proxmox, jalankan perintah ini di dalam LXC. Periksa dulu lokasi penyimpanan aktif dan port yang dipublikasikan.

```bash
read -r -p 'Direktori proyek Compose: ' install_dir
cd -- "$install_dir" && install_dir=$PWD
container=$(docker compose ps -q dikaricloud)
docker inspect --format '{{range .Mounts}}{{println .Type .Source "->" .Destination}}{{end}}' "$container"
docker compose port dikaricloud 8080
```

Skrip berikut mengambil sumber `/config` dan `/data` dari kontainer aktif. Isi `data_mount` dengan titik mount penyimpanan yang seharusnya menaungi sumber `/data`. Isi `backup_mount` dengan titik mount penyimpanan cadangan yang terpisah. Pada Proxmox, verifikasi juga CTID, bind mount, dan disk di host sebelum melanjutkan. [Pemeriksaan mount Proxmox](proxmox-lxc-guide.md#2-mount-disk-eksternal--zfs-dari-host-proxmox-ke-lxc)

Tunggu unggahan dan sinkronisasi selesai sebelum memulai pencadangan. Dikaricloud berhenti sementara ketika arsip konfigurasi dan data dibuat. Lanjutkan update setelah verifikasi checksum berhasil.

Saat migrasi `020` diterapkan, unggahan lama yang belum selesai dan sudah memiliki potongan tercatat akan dimulai ulang dari awal. File yang sudah selesai diunggah tetap tersedia.

```bash
(
  set -euo pipefail
  umask 077

  cd -- "$install_dir"
  read -r -p 'Titik mount penyimpanan data yang diharapkan: ' data_mount
  read -r -p 'Titik mount penyimpanan cadangan: ' backup_mount

  container=$(docker compose ps -q dikaricloud)
  config_dir=$(docker inspect --format '{{range .Mounts}}{{if and (eq .Type "bind") (eq .Destination "/config")}}{{println .Source}}{{end}}{{end}}' "$container")
  data_dir=$(docker inspect --format '{{range .Mounts}}{{if and (eq .Type "bind") (eq .Destination "/data")}}{{println .Source}}{{end}}{{end}}' "$container")
  [[ "$config_dir" == /* && "$data_dir" == /* ]]
  test -s "$config_dir/dikaricloud.db"
  findmnt --mountpoint "$data_mount"
  findmnt --mountpoint "$backup_mount"
  test "$(findmnt -n -T "$data_dir" -o TARGET)" = "$data_mount"
  test "$(stat -c %d "$backup_mount")" != "$(stat -c %d "$data_dir")"
  test "$(stat -c %d "$backup_mount")" != "$(stat -c %d "$config_dir")"
  du -sh "$config_dir" "$data_dir"
  df -h -- "$backup_mount"

  backup=$(mktemp -d "$backup_mount/dikaricloud-$(date -u +%Y%m%dT%H%M%SZ)-XXXXXX")
  printf 'Backup directory: %s\n' "$backup"
  image=$(docker inspect --format '{{.Image}}' "$container")
  printf '%s\n' "$image" > "$backup/image-id"
  docker image save -o "$backup/image.tar" "$image"
  git rev-parse HEAD > "$backup/revision" 2>/dev/null || printf 'unknown\n' > "$backup/revision"
  docker compose port dikaricloud 8080 > "$backup/published-port"

  trap 'docker compose start dikaricloud >&2' EXIT
  docker compose stop -t 60 dikaricloud
  test "$(docker inspect --format '{{.State.ExitCode}}' "$container")" = 0
  cp -- .env docker-compose.yml "$backup/"
  tar --numeric-owner --sparse -C "$config_dir" -cpf "$backup/config.tar" .
  tar --numeric-owner --sparse -C "$data_dir" -cpf "$backup/data.tar" .
  docker compose start dikaricloud
  trap - EXIT

  cd "$backup"
  sha256sum .env docker-compose.yml config.tar data.tar image-id image.tar revision published-port > SHA256SUMS
  sha256sum -c SHA256SUMS
)
```

Sertakan file Compose override dan pengaturan layanan yang dipasok dari luar `.env` jika ada. Pemeriksaan perangkat mendeteksi direktori lokal yang memakai sistem file yang sama. Pastikan juga media cadangan terpisah secara fisik. Jika terjadi kegagalan, gunakan `docker compose ps dikaricloud` untuk memastikan layanan kembali berjalan, lalu ulangi pencadangan ke direktori baru. Gunakan cadangan yang sudah lulus verifikasi checksum. Arsip mempertahankan UID dan GID numerik, izin akses, file tersembunyi, serta hard link yang dipakai oleh deduplikasi opsional. [Panduan GNU tar](https://www.gnu.org/software/tar/manual/tar.html)

## Update instalasi yang sudah berjalan

Buat dan verifikasi cadangan terlebih dahulu. Untuk Proxmox, periksa mount HDD di host dan bind mount data di dalam LXC. Pemeriksaan di host memastikan disk yang mendasarinya benar. Pemeriksaan di LXC memastikan mount dan path yang dipakai aplikasi benar.

Di direktori proyek Compose yang dipilih pada langkah cadangan, pertahankan `.env` aktif dan jalankan perintah berikut.

```bash
(
  set -euo pipefail
  cd -- "$install_dir"
  git pull --ff-only
  sudo bash deploy/install.sh --update --install-dir "$PWD"
  sudo bash deploy/install.sh --status --install-dir "$PWD"
)
```

Pemeriksaan sebelum update Docker memakai Compose v2 dan Python 3. Jika Python belum terpasang, jalankan `sudo apt-get install python3`. Kontainer yang sudah ada boleh dalam keadaan berjalan atau berhenti. Sebelum mengganti kontainer, installer memeriksa file database, membandingkan sumber mount yang direncanakan dengan yang aktif, serta memeriksa alamat bind dan port. Lokasi di bawah `/mnt`, `/media`, dan `/run/media` harus berada pada mount di luar sistem file root. Pada mode systemd, installer mencocokkan lokasi penyimpanan dengan konfigurasi layanan.

Jika pemeriksaan melaporkan mount atau database yang hilang, pulihkan mount atau konfigurasi yang seharusnya dipakai, lalu ulangi update. Jika Anda sengaja memindahkan penyimpanan, ikuti langkah pemulihan di bawah untuk memverifikasi dan menerapkan path baru dengan rilis yang sesuai sebelum update.

Setelah update, periksa ulang mount dan port, masuk melalui URL yang biasa dipakai, lalu buka satu file yang sudah ada sebelum update.

### Gunakan image rilis yang sudah dibangun

Pada Linux `amd64`, Anda dapat memakai image yang dipublikasikan oleh GitHub Actions. Workflow menguji upgrade dan restore pada image yang sama sebelum mempublikasikannya. Push tag rilis seperti `v0.1.0` memulai proses publikasi ke `ghcr.io/<owner>/<repo>`. Lihat ringkasan workflow untuk tag dan digest image. Atur visibilitas paket di GitHub jika Anda ingin menyediakan akses publik.

Untuk instalasi yang sudah berjalan, buat cadangan, perbarui checkout agar mendapat dukungan `DIKARICLOUD_IMAGE`, lalu isi variabel itu di `.env` aktif. Pertahankan pengaturan penyimpanan, proxy, dan port. Nilai di bawah adalah contoh tag. Untuk mengunci image persis seperti yang diuji, salin referensi lengkap `ghcr.io/...@sha256:...` dari ringkasan workflow.

```dotenv
DIKARICLOUD_IMAGE=ghcr.io/wannnil/dikaricloud:v0.1.0
```

Kemudian jalankan perintah update dan status di atas dengan jalur instalasi Anda. Installer akan mengunduh image yang dipilih dan memeriksa ulang mount serta port sebelum mengganti kontainer. Variabel yang kosong memakai build dari source. Untuk paket privat, masuk ke GHCR dengan akun Docker yang menjalankan installer.

Pada instalasi Docker Compose baru, siapkan `.env`, tentukan image rilis, lalu jalankan `docker compose pull dikaricloud` diikuti `docker compose up -d --no-build --pull never dikaricloud`.

## Uji pemulihan di lingkungan terpisah

Gunakan VM atau LXC terpisah yang sudah memiliki Docker Compose, arsitektur CPU yang sama, dan ruang disk yang cukup. Pisahkan lingkungan uji dari domain produksi dan klien sinkronisasi yang sudah ada. Gunakan UID dan GID numerik aplikasi yang sama seperti pada cadangan. Pada LXC Proxmox tanpa hak istimewa, lakukan ekstraksi dari dalam LXC agar pemetaan pengguna berlaku.

Isi `backup` dengan path direktori cadangan yang telah diverifikasi dan `restore` dengan path direktori baru di penyimpanan uji. Gunakan arsip yang Anda buat dan percayai. Perintah akan berhenti jika direktori tujuan sudah ada.

```bash
read -r -p 'Direktori cadangan lengkap: ' backup
read -r -p 'Direktori tujuan baru untuk uji pemulihan: ' restore
(
  set -euo pipefail
  umask 077

  [[ "$backup" == /* && "$restore" == /* ]]
  (cd "$backup" && sha256sum -c SHA256SUMS)

  mkdir -- "$restore"
  mkdir -- "$restore/config" "$restore/data"
  tar --numeric-owner --same-owner --same-permissions -C "$restore/config" -xpf "$backup/config.tar"
  tar --numeric-owner --same-owner --same-permissions -C "$restore/data" -xpf "$backup/data.tar"
  test -s "$restore/config/dikaricloud.db"
  cp -- "$backup/.env" "$backup/docker-compose.yml" "$restore/"
  chmod 0600 "$restore/.env"

  docker image load -i "$backup/image.tar"
  docker image tag "$(cat "$backup/image-id")" dikaricloud:latest
)
```

Di **salinan uji** `.env`, setel `HOST_CONFIG_PATH=./config`, `HOST_DATA_PATH=./data`, `BIND_IP=127.0.0.1`, dan `HOST_PORT` ke port lokal yang kosong. Gunakan `SECURE_COOKIE=auto` jika menguji melalui HTTP lokal. Kosongkan `DIKARICLOUD_IMAGE` untuk memakai image yang tadi Anda muat dengan tag `dikaricloud:latest`. Pertahankan kunci aplikasi dari cadangan. Akses lingkungan uji dari hostnya atau melalui SSH port forwarding.

```bash
cd -- "$restore"
unset DIKARICLOUD_IMAGE
docker compose up -d --no-build --pull never dikaricloud
docker compose ps dikaricloud
endpoint=$(docker compose port dikaricloud 8080)
docker compose exec -T dikaricloud df -h /config /data
curl -fsS "http://$endpoint/api/v1/health"
```

Masuk dengan akun yang sudah ada, lalu buka atau unduh file yang sudah ada sebelum pencadangan. Bandingkan checksum file dengan aslinya jika tersedia. Jika instalasi memakai tautan berpassword, uji satu tautan yang sudah ada. Langkah ini menguji database, penyimpanan file, dan kunci aplikasi secara bersamaan. [Docker Compose up](https://docs.docker.com/reference/cli/docker/compose/up/)

## Pulihkan produksi atau kembali ke rilis sebelumnya

1. Uji cadangan di lingkungan terpisah terlebih dahulu dengan rilis aplikasi yang sesuai. Dikaricloud menjalankan migrasi database saat mulai, sehingga image atau binary versi lama mungkin membutuhkan salinan database dan data dari sebelum update.
2. Hentikan unggahan dan sinkronisasi. Simpan kondisi saat ini sebelum beralih, termasuk jika rilis yang sedang dipakai bermasalah. Jika layanan gagal berjalan, hentikan layanan lalu arsipkan direktori konfigurasi dan data apa adanya. Simpan juga `.env`, file Compose dan ID image, atau artefak systemd yang sedang dipakai.
3. Ekstrak arsip yang telah diverifikasi ke direktori kosong terpisah, seperti pada langkah uji. Tempatkan data hasil pemulihan di HDD tujuan dan pastikan sistem filenya dengan `findmnt --target`. Pertahankan direktori database dan data sebelumnya.
4. Saat layanan produksi berhenti, atur `.env` hasil pemulihan agar memakai path yang baru dipulihkan serta alamat bind, port, dan pengaturan proxy HTTPS produksi yang sudah berfungsi. Pertahankan kunci aplikasi dan UID/GID dari cadangan. Jika memuat arsip image seperti pada contoh uji, kosongkan `DIKARICLOUD_IMAGE` di `.env` dan hapus variabel itu dari environment shell agar Compose memakai tag lokal yang sudah Anda siapkan. Jalankan file Compose dan image yang sesuai dengan `docker compose up -d --no-build --pull never dikaricloud`. Jika path mount lokal berubah, periksa direktori yang dipasang Compose sebelum membuka kembali akses publik.
5. Periksa ulang mount dan port. Uji endpoint kesehatan melalui HTTPS, lalu masuk lewat domain produksi dan buka satu file yang sudah dikenal. Simpan kondisi sebelumnya sampai pemulihan terverifikasi. Salinan yang dipulihkan hanya memuat perubahan hingga waktu pencadangan.

## Instalasi native dengan systemd

Jalankan `systemctl cat dikaricloud` untuk menemukan `EnvironmentFile`, `CONFIG_DIR`, `DATA_DIR`, dan path binary yang aktif. Gunakan path tersebut dan arsipkan konfigurasi serta data ketika layanan berhenti. Ganti perintah stop dan start Compose dengan `systemctl stop dikaricloud` dan `systemctl start dikaricloud`. Cadangkan unit systemd yang efektif beserta konfigurasi drop-in, binary rilis, `dist/`, dan `clients/`. Pulihkan unit dan rilis yang sesuai bersama data cadangan dengan mode izin dan UID/GID layanan yang sama. Jika unit berubah, jalankan `systemctl daemon-reload` sebelum memulai layanan.
