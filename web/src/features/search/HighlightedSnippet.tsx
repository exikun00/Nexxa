import React from 'react';

const MATCH_RE = /\[\[MATCH\]\]([\s\S]*?)\[\[\/MATCH\]\]/g;

/**
 * Safely renders backend search snippets containing [[MATCH]]...[[/MATCH]] delimiters
 * as pure React JSX without dangerouslySetInnerHTML (100% XSS-safe).
 */
export function HighlightedSnippet({ text, className = '' }: { text: string; className?: string }) {
  const parts: React.ReactNode[] = [];
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  let keyIdx = 0;

  MATCH_RE.lastIndex = 0;
  while ((match = MATCH_RE.exec(text)) !== null) {
    if (match.index > lastIndex) {
      parts.push(text.slice(lastIndex, match.index));
    }
    parts.push(
      <mark
        key={`m-${keyIdx++}`}
        style={{
          backgroundColor: 'var(--highlight-bg)',
          color: 'var(--text-primary)',
          borderRadius: '4px',
          padding: '0 3px',
        }}
        className="font-semibold"
      >
        {match[1]}
      </mark>
    );
    lastIndex = match.index + match[0].length;
  }

  if (lastIndex < text.length) {
    parts.push(text.slice(lastIndex));
  }

  return <span className={className}>{parts}</span>;
}
