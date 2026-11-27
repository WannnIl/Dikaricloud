import type { ReactNode } from 'react';

// Safe pure-React Markdown renderer (zero dangerouslySetInnerHTML, immune to Stored XSS)
export function MarkdownRenderer({ content }: { content: string }) {
  const lines = content.replace(/\r\n/g, '\n').split('\n');
  const elements: ReactNode[] = [];

  let i = 0;
  let key = 0;

  while (i < lines.length) {
    const line = lines[i];

    // Fenced code block
    if (line.trimStart().startsWith('```')) {
      const lang = line.trimStart().slice(3).trim();
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trimStart().startsWith('```')) {
        codeLines.push(lines[i]);
        i++;
      }
      i++; // skip closing ```
      elements.push(
        <div key={key++} className="my-3 rounded-lg border border-zinc-200 dark:border-zinc-800 overflow-hidden bg-zinc-950 text-zinc-100">
          {lang && (
            <div className="px-3 py-1 text-[11px] font-mono uppercase tracking-wider text-zinc-400 border-b border-zinc-800 bg-zinc-900">
              {lang}
            </div>
          )}
          <pre className="p-3 text-xs font-mono overflow-x-auto leading-relaxed">
            <code>{codeLines.join('\n')}</code>
          </pre>
        </div>
      );
      continue;
    }

    // Horizontal rule
    if (/^(-{3,}|\*{3,}|_{3,})\s*$/.test(line.trim())) {
      elements.push(<hr key={key++} className="my-4 border-zinc-200 dark:border-zinc-800" />);
      i++;
      continue;
    }

    // Headings
    const headingMatch = line.match(/^(#{1,6})\s+(.*)$/);
    if (headingMatch) {
      const level = headingMatch[1].length;
      const text = renderInline(headingMatch[2]);
      const styles: Record<number, string> = {
        1: 'text-2xl font-bold mt-5 mb-2.5 pb-1.5 border-b border-zinc-200 dark:border-zinc-800',
        2: 'text-xl font-semibold mt-4 mb-2',
        3: 'text-lg font-semibold mt-3.5 mb-1.5',
        4: 'text-base font-semibold mt-3 mb-1',
        5: 'text-sm font-semibold mt-2.5 mb-1',
        6: 'text-xs font-semibold uppercase tracking-wider text-zinc-500 mt-2 mb-1',
      };
      elements.push(
        <div key={key++} role="heading" aria-level={level} className={styles[level]}>
          {text}
        </div>
      );
      i++;
      continue;
    }

    // Blockquote
    if (line.trimStart().startsWith('> ')) {
      const quoteLines: string[] = [];
      while (i < lines.length && lines[i].trimStart().startsWith('> ')) {
        quoteLines.push(lines[i].trimStart().slice(2));
        i++;
      }
      elements.push(
        <blockquote
          key={key++}
          className="my-3 pl-3.5 border-l-4 border-sky-500 text-zinc-600 dark:text-zinc-300 italic text-sm space-y-1"
        >
          {quoteLines.map((ql, idx) => (
            <p key={idx}>{renderInline(ql)}</p>
          ))}
        </blockquote>
      );
      continue;
    }

    // Unordered list
    if (/^\s*[-*+]\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*+]\s+/, ''));
        i++;
      }
      elements.push(
        <ul key={key++} className="my-2.5 pl-5 list-disc space-y-1 text-sm leading-relaxed">
          {items.map((it, idx) => (
            <li key={idx}>{renderInline(it)}</li>
          ))}
        </ul>
      );
      continue;
    }

    // Ordered list
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+\.\s+/, ''));
        i++;
      }
      elements.push(
        <ol key={key++} className="my-2.5 pl-5 list-decimal space-y-1 text-sm leading-relaxed">
          {items.map((it, idx) => (
            <li key={idx}>{renderInline(it)}</li>
          ))}
        </ol>
      );
      continue;
    }

    // Blank line
    if (line.trim() === '') {
      i++;
      continue;
    }

    // Paragraph
    elements.push(
      <p key={key++} className="my-2 text-sm leading-relaxed text-zinc-800 dark:text-zinc-200">
        {renderInline(line)}
      </p>
    );
    i++;
  }

  return <div className="max-w-none">{elements}</div>;
}

function renderInline(text: string): ReactNode[] {
  const tokens: ReactNode[] = [];
  const pattern = /(`[^`]+`|\*\*[^*]+\*\*|\*[^*]+\*|\[[^\]]+\]\([^)]+\))/g;
  let lastIdx = 0;
  let match: RegExpExecArray | null;
  let k = 0;

  while ((match = pattern.exec(text)) !== null) {
    if (match.index > lastIdx) {
      tokens.push(text.slice(lastIdx, match.index));
    }
    const raw = match[0];
    if (raw.startsWith('`') && raw.endsWith('`')) {
      tokens.push(
        <code key={k++} className="px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 font-mono text-xs text-sky-700 dark:text-sky-300">
          {raw.slice(1, -1)}
        </code>
      );
    } else if (raw.startsWith('**') && raw.endsWith('**')) {
      tokens.push(<strong key={k++} className="font-semibold">{raw.slice(2, -2)}</strong>);
    } else if (raw.startsWith('*') && raw.endsWith('*')) {
      tokens.push(<em key={k++}>{raw.slice(1, -1)}</em>);
    } else if (raw.startsWith('[')) {
      const m = raw.match(/^\[([^\]]+)\]\(([^)]+)\)$/);
      if (m) {
        const label = m[1];
        const href = m[2].trim();
        const isSafeUrl = /^https?:\/\//i.test(href) || href.startsWith('#');
        if (isSafeUrl) {
          tokens.push(
            <a
              key={k++}
              href={href}
              target="_blank"
              rel="noopener noreferrer"
              className="text-sky-600 dark:text-sky-400 underline underline-offset-2"
            >
              {label}
            </a>
          );
        } else {
          tokens.push(label);
        }
      }
    }
    lastIdx = pattern.lastIndex;
  }

  if (lastIdx < text.length) {
    tokens.push(text.slice(lastIdx));
  }
  return tokens;
}
