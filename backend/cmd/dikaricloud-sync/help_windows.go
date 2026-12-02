package main

import (
	"fmt"
	"io"
)

const commandHelp = `Dikaricloud Sync — sinkronisasi Drive di Windows

PENGGUNAAN
  dikaricloud-sync.exe
  dikaricloud-sync.exe <perintah> [PATH]
  dikaricloud-sync.exe -server URL -user NAMA -dir FOLDER [opsi]

PERINTAH
  setup        Buka jendela untuk memasang atau mengatur klien.
  status       Tampilkan status klien yang terpasang.
  start        Jalankan klien yang sudah dikonfigurasi di latar belakang.
  stop         Hentikan klien latar belakang.
  play PATH    Putar video Drive di browser melalui jaringan.
  pin PATH     Simpan file atau isi folder Stream di PC untuk akses offline.
  free PATH    Lepaskan konten lokal yang telah tersinkron ke server.
  availability PATH   Tampilkan status ketersediaan item Stream.
  uninstall    Hapus instalasi klien untuk pengguna Windows ini.
  -h, --help   Tampilkan bantuan singkat.
  man, --man   Tampilkan panduan lengkap dan contoh.

OPSI MODE TERMINAL
  -server URL        Alamat server Dikaricloud.
  -user NAMA         Nama pengguna atau email.
  -dir FOLDER        Folder lokal khusus untuk file Drive di volume NTFS.
  -mode MODE         mirror (bawaan terminal) atau stream (unduh saat dibuka).
  -cache-mib MiB     Target cache Stream dalam MiB. Bawaan 4096 MiB.
  -drive PILIHAN     auto (bawaan), huruf D: hingga Z:, atau off.
  -remote ID         ID folder tujuan. Bawaan menggunakan Drive Saya.
  -interval DURASI   Jeda antar pemindaian. Bawaan 1m, minimum 10s.
  -once              Mode mirror saja. Jalankan satu pemindaian tanpa drive.
`

const extendedManual = `
PEMASANGAN
  Klik dua kali executable, atau jalankan tanpa argumen untuk membuka
  pengaturan. Masukkan URL server dan akun, pilih mode dan folder NTFS.
  Stream Files menjadi pilihan awal pada pemasangan baru. Untuk beralih
  dari Mirror ke Stream Files, pilih folder kosong yang berbeda.
  Masukkan kode dua faktor jika diaktifkan pada akun Anda.

  Drive muncul di File Explorer → This PC. Pada pilihan auto klien mencari
  huruf kosong dari Z: hingga D:. Jika semua huruf terpakai, sinkronisasi
  tetap berjalan melalui folder lokal. Mode Mirror menyimpan salinan lengkap.

  Setelah konfigurasi berhasil, jendela pengaturan boleh ditutup. Klien
  berjalan di latar belakang dan mulai lagi saat Anda masuk ke Windows.
  Gunakan status untuk memeriksa klien atau setup untuk masuk kembali
  setelah sesi kedaluwarsa atau dicabut dari Keamanan akun.

STREAM FILES
  Struktur folder dan nama file tersedia di Explorer setelah pemindaian.
  Online Only memerlukan koneksi dan klien aktif untuk membaca konten.
  Locally Available berarti file sudah diunduh dan dapat dibuka offline.
  Always Available Offline menyimpan file pilihan di PC. Tunggu unduhan
  selesai sebelum memutus jaringan.

  Di Explorer, pilih "Always keep on this device" untuk menyimpan file atau
  folder dan "Free up space" untuk melepas salinan lokal yang sudah sinkron.
  Untuk video online, klik kanan lalu pilih "Putar streaming di Dikaricloud".
  Pada Windows 11, buka "Tampilkan opsi lainnya" jika diperlukan. Browser
  memakai sesi web Anda. Masuk dengan akun Drive yang sama jika diminta.

  Perintah pin, free, dan availability menerima PATH file atau subfolder
  di folder Stream instalasi aktif atau di huruf drive yang menunjuk ke sana.

  Jika dua nama berbenturan di Windows, perintah status menampilkan contoh
  jalur yang dilewati. Beri nama unik melalui Drive. File lain tetap sinkron.

  Pada file berukuran 8 MiB atau lebih, klien memeriksa SHA-256 per blok
  1 MiB. Windows atau aplikasi yang membuka file dapat meminta seluruh isi.
  Cache bawaan 4096 MiB berlaku
  untuk file unduhan yang boleh dilepas. Sediakan ruang tambahan untuk
  metadata, file offline, perubahan lokal, dan data verifikasi sementara.

  Saat klien aktif, memindahkan atau mengganti nama item di Explorer juga
  memperbarui lokasinya di Drive. Menghapus item mengirimnya ke Sampah
  setelah tersambung. Jika klien berhenti saat item hilang, pemindaian
  berikutnya dapat menampilkan kembali salinan dari server.

KONEKSI DAN SESI
  Untuk server di LAN, NAS, atau internet, gunakan HTTPS. Saat server ada
  di PC yang sama, HTTP juga diterima pada alamat loopback, antara lain
  localhost, 127.0.0.1, dan [::1]. Klien membuat koneksi keluar ke server.
  Sinkronisasi di latar belakang tersedia untuk koneksi lokal dan jarak jauh.

  Token sesi instalasi dilindungi oleh Windows Data Protection API (DPAPI)
  untuk pengguna Windows Anda. Jalankan pengaturan dari akun yang Anda
  gunakan untuk File Explorer.

MODE TERMINAL
  Opsi koneksi menjalankan klien interaktif di terminal. Masukkan kata sandi
  saat diminta. Tekan Ctrl+C untuk berhenti dan melepas drive. Gunakan
  -drive off untuk mengakses file melalui folder lokal. Mode stream
  memerlukan klien aktif untuk membuka file yang masih online.

CONTOH POWERSHELL
  .\dikaricloud-sync.exe setup
  .\dikaricloud-sync.exe status
  .\dikaricloud-sync.exe pin "R:\Dokumen keluarga"
  .\dikaricloud-sync.exe availability "R:\Dokumen keluarga\Laporan.pdf"
  .\dikaricloud-sync.exe free "R:\Dokumen keluarga"
  .\dikaricloud-sync.exe -server "https://drive.example.com" -user "nadia" -dir "$HOME\Dikaricloud Stream" -mode stream -cache-mib 2048 -drive R:
  .\dikaricloud-sync.exe -server "http://localhost:8080" -user "nadia" -dir "$HOME\Dikaricloud-Uji" -once

KODE KELUAR
  0  Perintah selesai dengan sukses.
  1  Operasi gagal. Baca pesan kesalahan yang ditampilkan.
  2  Argumen atau cara penggunaan tidak valid.
`

func printManual(w io.Writer, full bool) {
	fmt.Fprint(w, commandHelp)
	if full {
		fmt.Fprint(w, extendedManual)
	}
}
