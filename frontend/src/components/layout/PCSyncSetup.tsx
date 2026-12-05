import { useLanguage } from '../../i18n';
import { useEffect, useState } from 'react';
import { Download } from 'lucide-react';

const downloadUrl = '/api/v1/devices/windows-amd64/download';

export function PCSyncSetup({ username }: { username: string }) {
  const { t } = useLanguage();
  const [open, setOpen] = useState(false);
  const [status, setStatus] = useState<'loading' | 'ready' | 'missing' | 'error'>('loading');
  useEffect(() => {
    if (!open) return;
    const request = new AbortController();
    setStatus('loading');
    fetch(downloadUrl, { method: 'HEAD', credentials: 'same-origin', signal: request.signal })
      .then(response => {
        if (request.signal.aborted) return;
        const binary = response.headers.get('Content-Type')?.startsWith('application/octet-stream');
        setStatus(response.ok && binary ? 'ready' : response.status === 404 ? 'missing' : 'error');
      })
      .catch(() => { if (!request.signal.aborted) setStatus('error'); });
    return () => request.abort();
  }, [open]);

  return (
    <details className="border-t pt-4" onToggle={event => setOpen(event.currentTarget.open)}>
      <summary className="cursor-pointer text-base font-semibold">{t("Sinkronisasi PC", "PC sync")}</summary>
      <div className="mt-3 space-y-3 text-sm">
        <p>{t("Buka Drive Anda dari ", "Open your Drive from ")}<strong>File Explorer → This PC</strong>{t(" di Windows 64-bit.", " on 64-bit Windows.")}</p>
        {status === 'ready' ? <>
          <a href={downloadUrl} download="dikaricloud-sync.exe" className="action-primary inline-flex min-h-10 items-center gap-2 rounded-lg px-3 font-medium">
            <Download size={16} />{t(" Unduh klien Windows", " Download the Windows client")}
          </a>
          <ol className="list-decimal space-y-2 pl-5">
            <li>{t("Klik dua kali ", "Double-click ")}<code className="rounded border border-[var(--rule)] bg-[var(--paper)] px-1.5 py-0.5 font-mono text-xs">dikaricloud-sync.exe</code>{t(" dari folder Unduhan.", " in your Downloads folder.")}</li>
            <li>{t("Masukkan alamat server ", "Enter the server address ")}<code className="select-all break-all rounded border border-[var(--rule)] bg-[var(--paper)] px-1.5 py-0.5 font-mono text-xs">{location.origin}</code>{t(" dan nama pengguna ", " and username ")}<strong className="break-all">{username}</strong>{t(". Gunakan HTTPS jika server berada di perangkat lain.", ". Use HTTPS if the server is on another device.")}</li>
            <li>{t("Pilih ", "Select ")}<strong>Stream Files</strong>{t(" untuk mengunduh file saat dibuka. Gunakan folder NTFS kosong dan atur target cache unduhan. Pilih ", " to download files when you open them. Use an empty NTFS folder and set a download cache limit. Select ")}<strong>Mirror</strong>{t(" jika ingin menyimpan seluruh isi Drive di PC.", " to keep your entire Drive on this PC.")}</li>
            <li>{t("Selesaikan proses masuk. Setelah tersambung, buka huruf drive yang muncul di ", "Finish signing in. Once connected, open the drive letter shown in ")}<strong>This PC</strong>{t(". Anda dapat menutup jendela pengaturan.", ". You can close the setup window.")}</li>
          </ol>
          <p>{t("Untuk akses offline di Stream Files, klik kanan file atau folder lalu pilih ", "For offline access in Stream Files, right-click a file or folder and choose ")}<strong>Always keep on this device</strong>{t(". Tunggu unduhan selesai. Pilih ", ". Wait for the download to finish. Choose ")}<strong>Free up space</strong>{t(" untuk mengosongkan ruang di PC dan menyimpan salinannya di server.", " to free up space on this PC while keeping the server copy.")}</p>
          <p className="text-xs text-[var(--muted)]">{t("Sinkronisasi berjalan di latar belakang dan dimulai kembali saat Anda masuk ke Windows.", "Sync runs in the background and resumes when you sign in to Windows.")}</p>
        </> : <p role="status" className="text-[var(--muted)]">
          {status === 'loading' ? t("Memeriksa unduhan…", "Checking download availability…") : status === 'missing' ? t("Klien Windows belum dipasang di server ini. Administrator dapat membangunnya mengikuti petunjuk di README.", "The Windows client is not installed on this server. Administrators can build it by following the README.") : t("Gagal memeriksa unduhan. Tutup lalu buka kembali bagian ini untuk mencoba lagi.", "Could not check download availability. Close and reopen this section to try again.")}
        </p>}
      </div>
    </details>
  );
}
