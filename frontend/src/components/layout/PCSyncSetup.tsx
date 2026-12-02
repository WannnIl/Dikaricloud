import { useEffect, useState } from 'react';
import { Download } from 'lucide-react';

const downloadUrl = '/api/v1/devices/windows-amd64/download';

export function PCSyncSetup({ username }: { username: string }) {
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
      <summary className="cursor-pointer text-base font-semibold">Sinkronisasi PC</summary>
      <div className="mt-3 space-y-3 text-sm">
        <p>Buka Drive Anda dari <strong>File Explorer → This PC</strong> di Windows 64-bit.</p>
        {status === 'ready' ? <>
          <a href={downloadUrl} download="dikaricloud-sync.exe" className="action-primary inline-flex min-h-10 items-center gap-2 rounded-lg px-3 font-medium">
            <Download size={16} /> Unduh klien Windows
          </a>
          <ol className="list-decimal space-y-2 pl-5">
            <li>Klik dua kali <code className="rounded border border-[var(--rule)] bg-[var(--paper)] px-1.5 py-0.5 font-mono text-xs">dikaricloud-sync.exe</code> dari folder Unduhan.</li>
            <li>Masukkan alamat server <code className="select-all break-all rounded border border-[var(--rule)] bg-[var(--paper)] px-1.5 py-0.5 font-mono text-xs">{location.origin}</code> dan nama pengguna <strong className="break-all">{username}</strong>. Gunakan HTTPS jika server berada di perangkat lain.</li>
            <li>Pilih <strong>Stream Files</strong> untuk mengunduh file saat dibuka. Gunakan folder NTFS kosong dan atur target cache unduhan. Pilih <strong>Mirror</strong> jika ingin menyimpan seluruh isi Drive di PC.</li>
            <li>Selesaikan proses masuk. Setelah tersambung, buka huruf drive yang muncul di <strong>This PC</strong>. Anda dapat menutup jendela pengaturan.</li>
          </ol>
          <p>Untuk akses offline di Stream Files, klik kanan file atau folder lalu pilih <strong>Always keep on this device</strong>. Tunggu unduhan selesai. Pilih <strong>Free up space</strong> untuk mengosongkan ruang di PC dan menyimpan salinannya di server.</p>
          <p className="text-xs text-[var(--muted)]">Sinkronisasi berjalan di latar belakang dan dimulai kembali saat Anda masuk ke Windows.</p>
        </> : <p role="status" className="text-[var(--muted)]">
          {status === 'loading' ? 'Memeriksa unduhan…' : status === 'missing' ? 'Klien Windows belum dipasang di server ini. Administrator dapat membangunnya mengikuti petunjuk di README.' : 'Gagal memeriksa unduhan. Tutup lalu buka kembali bagian ini untuk mencoba lagi.'}
        </p>}
      </div>
    </details>
  );
}
