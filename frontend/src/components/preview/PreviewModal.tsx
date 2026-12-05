import { useLanguage } from '../../i18n';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import {
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  ExternalLink,
  Info,
  Music,
  Pencil,
  RotateCw,
  Save,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { copyToClipboard } from '../../utils/clipboard';
import { useToast } from '../../contexts/ToastContext';
import { classifyNodeKind, formatBytes } from '../../utils/format';
import { FileDetailsList, type FileDetails } from '../drive/FileDetailsList';
import { FileTypeBadge } from '../drive/FileTypeBadge';
import { MarkdownRenderer } from './MarkdownRenderer';
import { ConfirmDialog } from '../ConfirmDialog';

export interface PreviewableItem extends FileDetails {
  id: string;
  name: string;
  sizeBytes: number;
  mimeType: string;
  extension: string;
  isSafeStream: boolean;
  isTextPreviewable: boolean;
}

interface PreviewModalProps {
  item: PreviewableItem | null;
  streamUrl: string;
  downloadUrl?: string; // omitted if VIEW_ONLY
  loadTextPreview: () => Promise<{ text: string; truncated: boolean; sha256?: string | null }>;
  onSaveText?: (newContent: string, expectedSha256: string) => Promise<string>;
  onClose: () => void;
  onPrev?: () => void;
  onNext?: () => void;
}

export function PreviewModal({
  item,
  streamUrl,
  downloadUrl,
  loadTextPreview,
  onSaveText,
  onClose,
  onPrev,
  onNext,
}: PreviewModalProps) {
  const { t } = useLanguage();
  const { showToast } = useToast();
  const [detailsOpen, setDetailsOpen] = useState(false);
  const detailsToggle = useRef<HTMLButtonElement>(null);
  const closeDetails = () => {
    setDetailsOpen(false);
    detailsToggle.current?.focus();
  };
  const [zoom, setZoom] = useState(1);
  const [rotation, setRotation] = useState(0);
  const [textContent, setTextContent] = useState<string | null>(null);
  const [textRevision, setTextRevision] = useState<string | null>(null);
  const [textTruncated, setTextTruncated] = useState(false);
  const [textLoading, setTextLoading] = useState(false);
  const [textError, setTextError] = useState<string | null>(null);
  const [mdMode, setMdMode] = useState<'rendered' | 'raw'>('rendered');
  const [isEditing, setIsEditing] = useState(false);
  const [draftText, setDraftText] = useState('');
  const [savingText, setSavingText] = useState(false);
  const [notice, setNotice] = useState<{ message: string; error?: boolean } | null>(null);
  const [loadAttempt, setLoadAttempt] = useState(0);
  const [copied, setCopied] = useState(false);
  const [pendingAction, setPendingAction] = useState<'save' | 'cancel' | 'close' | 'prev' | 'next' | null>(null);
  const dialogRef = useRef<HTMLDialogElement>(null);
  const dirty = isEditing && draftText !== textContent;
  const open = Boolean(item);
  useLayoutEffect(() => {
    const dialog = dialogRef.current;
    if (!open || !dialog) return;
    dialog.showModal();
    return () => dialog.close();
  }, [open]);
  useEffect(() => {
    if (!dirty || !open) return;
    const beforeUnload = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = ''; };
    window.addEventListener('beforeunload', beforeUnload);
    return () => window.removeEventListener('beforeunload', beforeUnload);
  }, [dirty, open]);

  const kind = item ? classifyNodeKind('FILE', item.mimeType, item.extension) : 'file';
  const shouldFetchText = Boolean(item && (item.isTextPreviewable || kind === 'markdown' || kind === 'code'));
  const loader = useRef(loadTextPreview);
  useEffect(() => { loader.current = loadTextPreview; }, [loadTextPreview]);

  useEffect(() => {
    if (!item) setDetailsOpen(false);
    setZoom(1);
    setRotation(0);
    setTextContent(null);
    setTextRevision(null);
    setTextTruncated(false);
    setTextError(null);
    setMdMode('rendered');
    setIsEditing(false);
    setDraftText('');
    setPendingAction(null);
    setCopied(false);
    setNotice(null);

    if (!shouldFetchText) return;

    let cancelled = false;
    setTextLoading(true);
    loader.current()
      .then((res) => {
        if (!cancelled) {
          setTextContent(res.text);
          setTextRevision(res.sha256 ?? null);
          setTextTruncated(res.truncated);
        }
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setTextError(err instanceof Error ? err.message : t('Gagal memuat pratinjau teks', "Could not load text preview"));
        }
      })
      .finally(() => {
        if (!cancelled) setTextLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [streamUrl, shouldFetchText, loadAttempt]);

  const requestSave = () => {
    if (!dirty || !onSaveText || savingText) return;
    setNotice(null);
    setPendingAction('save');
  };

  const handleSaveEdit = async () => {
    if (!dirty || !onSaveText || !textRevision || savingText) return;
    setSavingText(true);
    setNotice(null);
    try {
      const savedRevision = await onSaveText(draftText, textRevision);
      setTextContent(draftText);
      setTextRevision(savedRevision);
      setPendingAction(null);
      setIsEditing(false);
      setNotice({ message: t('Perubahan disimpan.', "Changes saved.") });
    } catch (err) {
      setNotice({ message: err instanceof Error ? err.message : t('Gagal menyimpan perubahan.', "Could not save changes."), error: true });
    } finally {
      setSavingText(false);
    }
  };

  const leave = (action: Exclude<typeof pendingAction, 'save' | null>) => {
    setPendingAction(null);
    setIsEditing(false);
    if (action === 'close') onClose();
    if (action === 'prev') onPrev?.();
    if (action === 'next') onNext?.();
  };
  const requestLeave = (action: Parameters<typeof leave>[0]) => {
    if (savingText) return;
    if (dirty) setPendingAction(action);
    else leave(action);
  };

  if (!item) return null;

  const handleCopyText = async () => {
    if (textContent === null) return;
    setNotice(null);
    const ok = await copyToClipboard(textContent);
    if (ok) {
      setCopied(true);
      showToast('success', t(`Teks "${item.name}" disalin`, `Copied the contents of "${item.name}"`));
      setTimeout(() => setCopied(false), 1800);
    } else {
      setNotice({ message: t('Gagal menyalin teks ke clipboard.', "Could not copy the text to the clipboard."), error: true });
      showToast('error', t('Gagal menyalin teks ke clipboard', "Could not copy the text to the clipboard"));
    }
  };

  return (
    <dialog
      ref={dialogRef}
      onCancel={(e) => {
        e.preventDefault();
        if (pendingAction) return;
        if (detailsOpen) closeDetails();
        else requestLeave(isEditing ? 'cancel' : 'close');
      }}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (pendingAction) return;
        if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's' && isEditing) {
          e.preventDefault();
          requestSave();
        }
        if (isEditing || (e.target instanceof Element && e.target.closest('video, audio, iframe, #preview-file-details'))) return;
        if (e.key === 'ArrowLeft' && onPrev) { e.preventDefault(); requestLeave('prev'); }
        if (e.key === 'ArrowRight' && onNext) { e.preventDefault(); requestLeave('next'); }
      }}
      aria-label={t(`Pratinjau ${item.name}`, `Preview ${item.name}`)}
      className="fixed inset-0 m-0 h-dvh max-h-none w-full max-w-none flex-col warm-preview bg-zinc-950 p-0 text-white open:flex backdrop:bg-zinc-950/60"
    >
      {/* Top Toolbar */}
      <header className="dark flex shrink-0 flex-wrap items-center justify-between gap-2 px-3 py-2 sm:px-4 sm:py-3 border-b border-zinc-800 bg-zinc-900">
        <div className="flex items-center gap-2.5 min-w-0">
          <FileTypeBadge type="FILE" mimeType={item.mimeType} extension={item.extension} />
          <div className="min-w-0">
            <h2 className="text-base font-semibold tracking-tight truncate">{item.name}</h2>
            <p className="text-xs text-zinc-400">
              {item.extension ? item.extension.replace(/^\./, '').toUpperCase() + ' · ' : ''}{formatBytes(item.sizeBytes)}
            </p>
          </div>
        </div>

        <div className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-1.5">
          {kind === 'image' && item.isSafeStream && (
            <>
              <button
                type="button"
                onClick={() => setZoom((z) => Math.max(0.25, Number((z - 0.25).toFixed(2))))}
                aria-label={t("Perkecil", "Zoom out")}
                className="inline-grid size-10 place-items-center rounded-lg hover:bg-zinc-800 text-zinc-300"
              >
                <ZoomOut className="w-4 h-4" />
              </button>
              <span className="text-xs tabular-nums text-zinc-300 w-12 text-center">{Math.round(zoom * 100)}%</span>
              <button
                type="button"
                onClick={() => setZoom((z) => Math.min(4, Number((z + 0.25).toFixed(2))))}
                aria-label={t("Perbesar", "Zoom in")}
                className="inline-grid size-10 place-items-center rounded-lg hover:bg-zinc-800 text-zinc-300"
              >
                <ZoomIn className="w-4 h-4" />
              </button>
              <button
                type="button"
                onClick={() => setRotation((r) => (r + 90) % 360)}
                aria-label={t("Putar gambar", "Rotate image")}
                className="inline-grid size-10 place-items-center rounded-lg hover:bg-zinc-800 text-zinc-300"
              >
                <RotateCw className="w-4 h-4" />
              </button>
            </>
          )}

          {kind === 'markdown' && textContent !== null && !isEditing && (
            <div className="flex rounded-lg border border-zinc-800 bg-zinc-900 p-0.5 text-xs">
              <button
                type="button"
                onClick={() => setMdMode('rendered')}
                className={`px-2.5 py-1 rounded-md ${mdMode === 'rendered' ? 'bg-sky-600 text-white' : 'text-zinc-400 hover:text-white'}`}
              >
                {t("Dokumen", "Documents")}
              </button>
              <button
                type="button"
                onClick={() => setMdMode('raw')}
                className={`px-2.5 py-1 rounded-md ${mdMode === 'raw' ? 'bg-sky-600 text-white' : 'text-zinc-400 hover:text-white'}`}
              >
                {t("Kode", "Code")}
              </button>
            </div>
          )}

          {onSaveText && textContent !== null && textRevision && !textTruncated && (
            isEditing ? (
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  disabled={savingText}
                  onClick={() => requestLeave('cancel')}
                  className="px-2.5 py-1.5 rounded-lg bg-zinc-800 hover:bg-zinc-700 text-xs font-medium"
                >
                  {t("Batal", "Cancel")}
                </button>
                <button
                  type="button"
                  disabled={savingText || !dirty}
                  onClick={requestSave}
                  aria-haspopup="dialog"
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg action-primary disabled:opacity-50 text-xs font-medium"
                >
                  <Save className="w-3.5 h-3.5" />
                  {savingText ? t('Menyimpan…', "Saving…") : t('Simpan (Ctrl+S)', "Save (Ctrl+S)")}
                </button>
              </div>
            ) : (
              <button
                type="button"
                onClick={() => {
                  setDraftText(textContent);
                  setNotice(null);
                  setIsEditing(true);
                }}
                className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-zinc-800 hover:bg-zinc-700 text-xs font-medium"
              >
                <Pencil className="w-3.5 h-3.5" />
                {t("Edit teks", "Edit text")}
              </button>
            )
          )}

          {textContent !== null && !isEditing && (
            <button
              type="button"
              onClick={() => void handleCopyText()}
              className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-zinc-800 hover:bg-zinc-700 text-xs font-medium"
            >
              {copied ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <Copy className="w-3.5 h-3.5" />}
              {copied ? t('Disalin', "Copied") : t('Salin', "Copy")}
            </button>
          )}

          {downloadUrl && (
            <a
              href={downloadUrl}
              onClick={() => showToast('info', t(`Mengunduh "${item.name}"…`, `Downloading "${item.name}"…`))}
              aria-label={t(`Unduh ${item.name}`, `Download ${item.name}`)}
              download={item.name}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg action-primary text-xs font-medium"
            >
              <Download className="w-3.5 h-3.5" />
              <span className="hidden sm:inline">{t("Unduh", "Download")}</span>
            </a>
          )}

          {(onPrev || onNext) && <div role="group" aria-label={t("Navigasi file", "File navigation")} className="flex items-center border-l border-zinc-700 pl-1">
            {onPrev && (
              <button
                type="button"
                disabled={savingText}
                onClick={() => requestLeave('prev')}
                aria-label={t("File sebelumnya", "Previous file")}
                className="inline-grid size-10 place-items-center rounded-md hover:bg-zinc-800 text-zinc-200"
              >
                <ChevronLeft className="w-5 h-5" />
              </button>
            )}

            {onNext && (
              <button
                type="button"
                disabled={savingText}
                onClick={() => requestLeave('next')}
                aria-label={t("File berikutnya", "Next file")}
                className="inline-grid size-10 place-items-center rounded-md hover:bg-zinc-800 text-zinc-200"
              >
                <ChevronRight className="w-5 h-5" />
              </button>
            )}
          </div>}
          <button type="button" ref={detailsToggle} onClick={() => setDetailsOpen(!detailsOpen)}
            aria-expanded={detailsOpen} aria-controls={detailsOpen ? 'preview-file-details' : undefined}
            aria-label={t('Informasi file', 'File details')} title={t('Informasi file', 'File details')}
            className="inline-grid size-11 place-items-center rounded-lg border border-zinc-800 text-zinc-200 hover:bg-zinc-800 aria-expanded:bg-zinc-800">
            <Info aria-hidden className="size-4" />
          </button>
          <button
            type="button"
            disabled={savingText}
            onClick={() => requestLeave('close')}
            aria-label={t("Tutup pratinjau", "Close preview")}
            className="inline-grid size-11 place-items-center p-2 rounded-lg hover:bg-zinc-800 text-zinc-300 hover:text-white ml-1"
          >
            <X className="w-5 h-5" />
          </button>
        </div>
      </header>
      {notice && <p role={notice.error ? 'alert' : 'status'} className={`px-4 py-2 text-sm ${notice.error ? 'bg-rose-950 text-rose-200' : 'bg-emerald-950 text-emerald-200'}`}>{notice.message}</p>}

      <div className="preview-layout">
      <div className="relative flex min-h-0 min-w-0 flex-1 items-center justify-center overflow-auto p-3 sm:p-4">
        {/* Video Stream (HTTP 206 Range Seeking) */}
        {kind === 'video' && item.isSafeStream && (
          <video
            key={streamUrl}
            src={streamUrl}
            controls
            autoPlay
            playsInline
            preload="metadata"
            className="max-h-full max-w-full rounded-md bg-black"
          />
        )}

        {/* Audio Stream (HTTP 206 Range Seeking) */}
        {kind === 'audio' && item.isSafeStream && (
          <div className="w-full max-w-md rounded-xl border border-zinc-800 bg-zinc-900 p-6 text-center space-y-5 shadow-xl">
            <div className="mx-auto w-16 h-16 rounded-2xl bg-amber-500/15 border border-amber-500/30 flex items-center justify-center">
              <Music className="w-8 h-8 text-amber-400" />
            </div>
            <div>
              <h3 className="font-medium text-base break-all">{item.name}</h3>
              <p className="text-xs text-zinc-400 mt-1">{formatBytes(item.sizeBytes)}</p>
            </div>
            <audio key={streamUrl} src={streamUrl} controls autoPlay preload="metadata" className="w-full" />
          </div>
        )}

        {/* Image Lightbox */}
        {kind === 'image' && item.isSafeStream && (
          <div className="overflow-auto max-h-full max-w-full flex items-center justify-center">
            <img
              src={streamUrl}
              alt={item.name}
              style={{
                transform: `scale(${zoom}) rotate(${rotation}deg)`,
                transition: 'transform 150ms ease-out',
              }}
              className="max-h-full max-w-full object-contain rounded select-none"
            />
          </div>
        )}

        {/* PDF Viewer */}
        {kind === 'pdf' && item.isSafeStream && (
          <div className="w-full max-w-5xl h-[82vh] flex flex-col gap-2">
            <iframe
              title={item.name}
              src={streamUrl}
              className="w-full flex-1 rounded-lg bg-white border border-zinc-800"
            />
            <div className="text-right">
              <a
                href={streamUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 text-xs text-sky-400 hover:underline"
              >
                <ExternalLink className="w-3.5 h-3.5" />{t(" Buka PDF di tab penuh", " Open PDF in a full tab")}
              </a>
            </div>
          </div>
        )}

        {/* Text / Markdown / Code Sandboxed Viewer */}
        {shouldFetchText && (
          <div className="w-full max-w-4xl max-h-full overflow-auto rounded-lg bg-white text-zinc-900 dark:bg-zinc-900 dark:text-zinc-100">
            {textTruncated && (
              <div className="px-4 py-2 text-xs bg-amber-50 dark:bg-amber-950/60 text-amber-800 dark:text-amber-300 border-b border-amber-200 dark:border-amber-900">
                {t("Menampilkan 2 MB pertama dari file ini demi performa browser. Unduh file untuk melihat keseluruhan isi.", "Showing the first 2 MB for browser performance. Download the file to see all its contents.")}
              </div>
            )}
            {textLoading && (
              <div className="p-8 text-center text-sm text-[var(--muted)]">{t("Memuat pratinjau teks…", "Loading text preview…")}</div>
            )}
            {textError && (
              <div role="alert" className="p-8 text-center text-sm text-rose-700 dark:text-rose-300">
                {textError} <button type="button" onClick={() => setLoadAttempt((attempt) => attempt + 1)} className="ml-2 font-semibold underline">{t("Coba lagi", "Try again")}</button>
              </div>
            )}
            {!textLoading && !textError && textContent !== null && (
              isEditing ? (
                <textarea
                  value={draftText}
                  readOnly={savingText}
                  aria-label={t(`Isi file ${item.name}`, `Contents of ${item.name}`)}
                  onChange={(e) => setDraftText(e.target.value)}
                  autoFocus
                  spellCheck={false}
                  className="w-full h-[76vh] p-4 sm:p-5 bg-[var(--paper)] text-[var(--ink)] font-mono text-xs leading-relaxed focus:outline-none resize-none"
                />
              ) : kind === 'markdown' && mdMode === 'rendered' ? (
                <div className="p-6 sm:p-8">
                  <MarkdownRenderer content={textContent} />
                </div>
              ) : (
                <pre className="p-4 sm:p-5 text-xs font-mono leading-relaxed overflow-x-auto">
                  {textContent.split('\n').map((line, i) => (
                    <div key={i} className="table-row">
                      <span className="table-cell pr-4 text-right select-none text-zinc-400 dark:text-zinc-500 w-10">
                        {i + 1}
                      </span>
                      <span className="table-cell whitespace-pre-wrap break-all">{line || ' '}</span>
                    </div>
                  ))}
                </pre>
              )
            )}
          </div>
        )}

        {/* Fallback for non-previewable binary files */}
        {!shouldFetchText && !(['video', 'audio', 'image', 'pdf'].includes(kind) && item.isSafeStream) && (
          <div className="dark w-full max-w-md rounded-xl border border-zinc-800 bg-zinc-900 p-8 text-center space-y-4">
            <div className="mx-auto w-14 h-14 rounded-xl bg-zinc-800 flex items-center justify-center">
              <FileTypeBadge type="FILE" mimeType={item.mimeType} extension={item.extension} size="lg" />
            </div>
            <div>
              <h3 className="font-medium text-base break-all">{item.name}</h3>
              <p className="text-xs text-zinc-400 mt-1">
                {t("Pratinjau langsung tidak tersedia untuk format ", "Inline preview is unavailable for ")}<span className="font-mono">{item.extension || item.mimeType}</span>.
              </p>
            </div>
            {downloadUrl && (
              <a
                href={downloadUrl}
                onClick={() => showToast('info', t(`Mengunduh "${item.name}"…`, `Downloading "${item.name}"…`))}
                download={item.name}
                className="inline-flex items-center gap-2 px-4 py-2 rounded-lg action-primary text-sm font-medium"
              >
                <Download className="w-4 h-4" />{t(" Unduh file (", " Download file (")}{formatBytes(item.sizeBytes)})
              </a>
            )}
          </div>
        )}
      </div>
        {detailsOpen && (
          <aside id="preview-file-details" aria-labelledby="preview-file-details-title" className="preview-details">
            <div className="flex items-center justify-between gap-2 border-b border-white/10 pb-1">
              <h3 id="preview-file-details-title" className="text-sm font-semibold">{t('Informasi file', 'File details')}</h3>
              <button type="button" aria-label={t('Tutup informasi', 'Close details')} onClick={closeDetails}
                className="inline-grid size-11 shrink-0 place-items-center rounded-lg hover:bg-white/10">
                <X aria-hidden className="size-4" />
              </button>
            </div>
            <FileDetailsList node={{ ...item, type: 'FILE' }} />
          </aside>
        )}
      </div>
      {pendingAction === 'save' ? (
        <ConfirmDialog
          title={t("Simpan perubahan?", "Save changes?")}
          description={<>{t("Isi ", "The contents of ")}<strong>“{item.name}”</strong>{t(" akan diganti dengan versi yang Anda edit.", " will be replaced with your edited version.")}</>}
          confirmLabel={t("Simpan perubahan", "Save changes")}
          busy={savingText}
          error={notice?.error ? notice.message : undefined}
          onCancel={() => setPendingAction(null)}
          onConfirm={() => void handleSaveEdit()}
        />
      ) : pendingAction && (
        <ConfirmDialog danger title={t("Buang perubahan?", "Discard changes?")}
          description={<>{t("Perubahan pada ", "Your changes to ")}<strong>“{item.name}”</strong>{t(" belum disimpan.", " have not been saved.")}</>}
          confirmLabel={t("Buang perubahan", "Discard changes")} onCancel={() => setPendingAction(null)} onConfirm={() => leave(pendingAction)} />
      )}
    </dialog>
  );
}
