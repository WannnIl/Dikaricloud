import { useEffect, useId, useRef, useState } from 'react';
import { nodesApi } from '../../api/client';
import type { DriveNode } from '../../types/api';
import { FileTypeBadge } from './FileTypeBadge';
import '../../pages/DrivePage.css';

export type FileVisualNode = Pick<
  DriveNode,
  'id' | 'name' | 'type' | 'mimeType' | 'extension' | 'hasThumbnail' | 'isSafeStream' | 'isTextPreviewable' | 'updatedAt' | 'folderCover'
>;

export interface FileVisualSource {
  thumbnailUrl: (id: string, updatedAt?: string) => string;
  streamUrl: (id: string) => string;
  fetchPreviewText?: (id: string, options?: { excerpt?: boolean; signal?: AbortSignal }) => Promise<{ text: string; truncated: boolean }>;
}

function FolderSample({ cover, large, source }: { cover?: DriveNode['folderCover']; large: boolean; source: FileVisualSource }) {
  const gid = useId();
  const ref = useRef<HTMLSpanElement>(null);
  const [thumbFailed, setThumbFailed] = useState(false);
  const [streamFailed, setStreamFailed] = useState(false);
  const [visible, setVisible] = useState(false);

  const hasServerMeta = cover?.mimeType !== undefined;
  const showThumb = Boolean(cover?.ready && !thumbFailed);
  const isSafeImage = Boolean(
    cover &&
      (hasServerMeta
        ? cover.isSafeStream && cover.mimeType?.startsWith('image/')
        : /\.(jpe?g|png|webp|gif|avif|bmp)$/i.test(cover.name))
  );
  const isSafeVideo = Boolean(
    cover &&
      (hasServerMeta
        ? cover.isSafeStream && cover.mimeType?.startsWith('video/')
        : /\.(mp4|m4v|webm|mov|mkv)$/i.test(cover.name))
  );
  const showImageStream = Boolean(cover && !showThumb && isSafeImage && !streamFailed);
  const showVideoStream = Boolean(cover && !showThumb && !showImageStream && isSafeVideo && !streamFailed);
  const showVideoBadge = Boolean(
    large &&
      (cover?.mimeType?.startsWith('video/') || (!hasServerMeta && isSafeVideo)) &&
      (showThumb || showVideoStream)
  );

  useEffect(() => {
    if (!showVideoStream) return;
    const target = ref.current;
    if (!target) return;
    const observer = new IntersectionObserver(([entry]) => setVisible(entry.isIntersecting));
    observer.observe(target);
    return () => observer.disconnect();
  }, [showVideoStream]);

  let media: React.ReactNode = null;
  if (cover) {
    if (showThumb) {
      media = (
        <img draggable={false}
          alt=""
          loading="lazy"
          src={source.thumbnailUrl(cover.id, cover.updatedAt)}
          onError={() => setThumbFailed(true)}
        />
      );
    } else if (showImageStream) {
      media = (
        <img draggable={false}
          alt=""
          loading="lazy"
          src={source.streamUrl(cover.id)}
          onError={() => setStreamFailed(true)}
        />
      );
    } else if (showVideoStream) {
      media = visible ? (
        <video draggable={false}
          muted
          playsInline
          preload="metadata"
          src={source.streamUrl(cover.id) + '#t=0.1'}
          onError={() => setStreamFailed(true)}
        />
      ) : null;
    } else {
      media = <span className="folder-paper">{cover.name}</span>;
    }
  }

  return (
    <span
      ref={ref}
      aria-hidden="true"
      className={'folder-sample' + (large ? ' large' : '')}
    >
      <svg viewBox="0 0 96 74" className="folder-shell" focusable="false">
        <defs>
          <linearGradient id={`${gid}-back`} x1="0" y1="4" x2="0" y2="70" gradientUnits="userSpaceOnUse">
            <stop offset="0%" stopColor="var(--folder-back-top)" />
            <stop offset="100%" stopColor="var(--folder-back-bot)" />
          </linearGradient>
          <linearGradient id={`${gid}-front`} x1="0" y1="16" x2="0" y2="70" gradientUnits="userSpaceOnUse">
            <stop offset="0%" stopColor="var(--folder-front-top)" />
            <stop offset="100%" stopColor="var(--folder-front-bot)" />
          </linearGradient>
        </defs>
        <path
          d="M3 11 Q3 4 10 4 H33 C38 4 40 12 46 12 H86 Q93 12 93 19 V63 Q93 70 86 70 H10 Q3 70 3 63 Z"
          fill={`url(#${gid}-back)`}
        />
        {cover && <rect x="11" y="13.5" width="74" height="6" rx="2.2" fill="#FFFBF2" fillOpacity="0.72" />}
        <rect x="6" y="14.5" width="84" height="3" rx="1.5" fill="rgb(92 48 4 / .16)" />
        <path
          d="M3 22 Q3 16 9 16 H87 Q93 16 93 22 V63 Q93 70 86 70 H10 Q3 70 3 63 Z"
          fill={`url(#${gid}-front)`}
          stroke="var(--folder-edge)"
          strokeWidth="0.8"
        />
        <path d="M9 16.8 H87" stroke="var(--folder-rim)" strokeWidth="1" strokeLinecap="round" />
        {!cover && (
          <>
            <rect x="35" y="40" width="26" height="6" rx="3" fill="rgb(120 62 4 / .13)" />
            <path d="M37.5 46.6 H58.5" stroke="var(--folder-rim)" strokeWidth="0.9" strokeLinecap="round" opacity="0.7" />
          </>
        )}
      </svg>
      {cover && (
        <span className="folder-media">
          {media}
          {showVideoBadge && (
            <span className="folder-play">
              <svg viewBox="0 0 10 10" width="7" height="7" focusable="false">
                <polygon points="2.2,1.4 8.6,5 2.2,8.6" fill="currentColor" />
              </svg>
            </span>
          )}
        </span>
      )}
    </span>
  );
}

function ContentSample({ node, large, source }: { node: FileVisualNode; large: boolean; source: FileVisualSource }) {
  const ref = useRef<HTMLSpanElement>(null);
  const fetchTextRef = useRef(source.fetchPreviewText);
  useEffect(() => { fetchTextRef.current = source.fetchPreviewText; }, [source.fetchPreviewText]);
  const [visible, setVisible] = useState(false);
  const [text, setText] = useState('');
  const [failed, setFailed] = useState(false);
  const video = node.mimeType.startsWith('video/') && node.isSafeStream;
  useEffect(() => {
    const target = ref.current;
    if (!target) return;
    const observer = new IntersectionObserver(([entry]) => setVisible(entry.isIntersecting));
    observer.observe(target);
    return () => observer.disconnect();
  }, []);
  useEffect(() => {
    const loader = fetchTextRef.current;
    if (!visible || video || text || failed || !loader) return;
    const controller = new AbortController();
    loader(node.id, { excerpt: true, signal: controller.signal })
      .then(result => {
        if (!controller.signal.aborted) {
          if (result.text.trim()) setText(result.text);
          else setFailed(true);
        }
      })
      .catch(() => { if (!controller.signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [visible, node.id, video, text, failed]);
  return <span ref={ref} className={'content-sample' + (large ? ' large' : '')} aria-hidden="true">
    {video && visible && !failed
      ? <video draggable={false} muted playsInline preload="metadata" src={source.streamUrl(node.id) + '#t=0.1'} onError={() => setFailed(true)} />
      : text ? <span className="sample-page">{text}</span>
      : <FileTypeBadge type={node.type} mimeType={node.mimeType} extension={node.extension} />}
  </span>;
}

export function FileVisual({
  node,
  thumbnails,
  large = false,
  source = nodesApi,
}: {
  node: FileVisualNode;
  thumbnails: boolean;
  large?: boolean;
  source?: FileVisualSource;
}) {
  const [failedUrl, setFailedUrl] = useState('');
  const cover = node.folderCover;
  if (node.type === 'FOLDER' && (thumbnails || large)) {
    const activeCover = thumbnails ? cover : undefined;
    return (
      <FolderSample
        key={activeCover ? `${activeCover.id}:${activeCover.updatedAt}` : 'empty'}
        cover={activeCover}
        large={large}
        source={source}
      />
    );
  }
  if (thumbnails && node.type === 'FILE') {
    const thumb = source.thumbnailUrl(node.id, node.updatedAt);
    const photo = node.isSafeStream && node.mimeType.startsWith('image/');
    const src = node.hasThumbnail && failedUrl !== thumb ? thumb : photo ? source.streamUrl(node.id) : '';
    if (src && src !== failedUrl) {
      return <img draggable={false} src={src} loading="lazy" alt="" onError={() => setFailedUrl(src)}
        className={large ? 'size-full object-cover' : 'size-8 shrink-0 rounded object-cover'} />;
    }
    if (node.isTextPreviewable || (node.isSafeStream && node.mimeType.startsWith('video/'))) {
      return <ContentSample key={node.id + node.updatedAt} node={node} large={large} source={source} />;
    }
  }
  return <FileTypeBadge type={node.type} mimeType={node.mimeType} extension={node.extension} size={large ? 'lg' : 'md'} />;
}
