import React from 'react';
import {
  FolderOpen,
  Eye,
  Info,
  Download,
  Share2,
  Pencil,
  FolderInput,
  Copy,
  Trash2,
  X,
  ClipboardPaste,
} from 'lucide-react';
import { Badge } from '../../components/ui/Badge';
import { useI18n } from '../../i18n';
import type { SelectableItem } from './useFileSelection';

interface SelectionActionBarProps {
  selectedItems: SelectableItem[];
  clipboardMode: 'copy' | 'cut' | null;
  clipboardCount: number;
  canShare: boolean;
  onOpenSingle: (item: SelectableItem) => void;
  onShowInfo: () => void;
  onDownloadSingle: (item: Extract<SelectableItem, { type: 'file' }>) => void;
  onShareSingle: (item: SelectableItem) => void;
  onRenameSingle: (item: SelectableItem) => void;
  onMoveSelected: () => void;
  onCopySelected: () => void;
  onDeleteSelected: () => void;
  onClearSelection: () => void;
  onPasteClipboard: () => void;
  onClearClipboard: () => void;
}

function ActionButton({
  icon,
  label,
  onClick,
  ariaLabel,
  danger = false,
}: {
  icon: React.ReactNode;
  label: string;
  onClick: () => void;
  ariaLabel?: string;
  danger?: boolean;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={ariaLabel ?? label}
      title={label}
      className={`h-8 px-2.5 rounded-lg inline-flex items-center gap-1.5 text-xs font-medium bg-transparent border-0 cursor-pointer shrink-0 transition-colors ${
        danger ? 'nexxa-menu-item-danger' : 'hover:bg-[var(--bg-subtle)]'
      }`}
      style={danger ? undefined : { color: 'var(--text-primary)' }}
    >
      <span className="shrink-0">{icon}</span>
      <span className="hidden sm:inline">{label}</span>
    </button>
  );
}

export function SelectionActionBar({
  selectedItems,
  clipboardMode,
  clipboardCount,
  canShare,
  onOpenSingle,
  onShowInfo,
  onDownloadSingle,
  onShareSingle,
  onRenameSingle,
  onMoveSelected,
  onCopySelected,
  onDeleteSelected,
  onClearSelection,
  onPasteClipboard,
  onClearClipboard,
}: SelectionActionBarProps) {
  const { t } = useI18n();
  const count = selectedItems.length;
  if (count === 0 && clipboardCount === 0) {
    return null;
  }

  const single = count === 1 ? selectedItems[0] : null;
  const singleFile = single?.type === 'file' ? single : null;

  return (
    <div
      data-testid="floating-selection-bar"
      data-selection-preserve="true"
      onClick={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
      className="fixed bottom-4 left-1/2 -translate-x-1/2 z-30 px-2.5 sm:px-3.5 py-1.5 flex items-center gap-1 sm:gap-1.5 max-w-[calc(100vw-1.5rem)] overflow-x-auto text-xs"
      style={{
        backgroundColor: 'var(--bg-elevated)',
        border: '1px solid var(--border-strong)',
        borderRadius: 'var(--radius-pill)',
        boxShadow: 'var(--shadow-md)',
      }}
    >
      {single && (
        <div className="flex items-center gap-0.5 sm:gap-1 shrink-0">
          <ActionButton
            icon={
              single.type === 'folder' ? (
                <FolderOpen className="h-3.5 w-3.5" strokeWidth={1.75} />
              ) : (
                <Eye className="h-3.5 w-3.5" strokeWidth={1.75} />
              )
            }
            label={t('files.open')}
            onClick={() => onOpenSingle(single)}
          />
          <ActionButton
            icon={<Info className="h-3.5 w-3.5" strokeWidth={1.75} />}
            label={t('files.info')}
            onClick={onShowInfo}
          />
          {singleFile && (
            <ActionButton
              icon={<Download className="h-3.5 w-3.5" strokeWidth={1.75} />}
              label={t('files.download')}
              onClick={() => onDownloadSingle(singleFile)}
            />
          )}
          {canShare && (
            <ActionButton
              icon={<Share2 className="h-3.5 w-3.5" strokeWidth={1.75} />}
              label={t('files.share')}
              onClick={() => onShareSingle(single)}
            />
          )}
          <ActionButton
            icon={<Pencil className="h-3.5 w-3.5" strokeWidth={1.75} />}
            label={t('files.rename')}
            onClick={() => onRenameSingle(single)}
          />
          <ActionButton
            icon={<FolderInput className="h-3.5 w-3.5" strokeWidth={1.75} />}
            label={t('files.move')}
            onClick={onMoveSelected}
          />
          <ActionButton
            icon={<Copy className="h-3.5 w-3.5" strokeWidth={1.75} />}
            label={t('files.copy')}
            onClick={onCopySelected}
          />
          <ActionButton
            icon={<Trash2 className="h-3.5 w-3.5" strokeWidth={1.75} />}
            label={t('files.delete')}
            onClick={onDeleteSelected}
            danger
          />
          <button
            type="button"
            onClick={onClearSelection}
            aria-label={t('files.deselect')}
            title={t('files.deselect')}
            className="h-8 w-8 rounded-full inline-flex items-center justify-center bg-transparent border-0 cursor-pointer shrink-0 hover:bg-[var(--bg-subtle)]"
            style={{ color: 'var(--text-secondary)' }}
          >
            <X className="h-3.5 w-3.5" strokeWidth={1.75} />
          </button>
        </div>
      )}

      {count > 1 && (
        <div className="flex items-center gap-1 sm:gap-1.5 shrink-0">
          <Badge tone="accent">{t('files.selectedCount', { count })}</Badge>
          <ActionButton
            icon={<FolderInput className="h-3.5 w-3.5" strokeWidth={1.75} />}
            label={t('files.move')}
            onClick={onMoveSelected}
          />
          <ActionButton
            icon={<Copy className="h-3.5 w-3.5" strokeWidth={1.75} />}
            label={t('files.copy')}
            onClick={onCopySelected}
          />
          <ActionButton
            icon={<Trash2 className="h-3.5 w-3.5" strokeWidth={1.75} />}
            label={t('files.delete')}
            onClick={onDeleteSelected}
            danger
          />
          <button
            type="button"
            onClick={onClearSelection}
            aria-label={t('files.deselect')}
            title={t('files.deselect')}
            className="h-8 w-8 rounded-full inline-flex items-center justify-center bg-transparent border-0 cursor-pointer shrink-0 hover:bg-[var(--bg-subtle)]"
            style={{ color: 'var(--text-secondary)' }}
          >
            <X className="h-3.5 w-3.5" strokeWidth={1.75} />
          </button>
        </div>
      )}

      {clipboardCount > 0 && (
        <div
          className="flex items-center gap-1.5 shrink-0 pl-1"
          style={
            count > 0
              ? { borderLeft: '1px solid var(--border-subtle)', paddingLeft: '0.5rem' }
              : undefined
          }
        >
          <Badge tone="neutral">
            {clipboardMode === 'cut' ? t('files.clipboardCut') : t('files.clipboardCopied')}: {clipboardCount}
          </Badge>
          <button
            type="button"
            onClick={onPasteClipboard}
            className="h-8 px-2.5 rounded-lg inline-flex items-center gap-1.5 text-xs font-semibold bg-transparent border-0 cursor-pointer shrink-0 hover:bg-[var(--bg-subtle)]"
            style={{ color: 'var(--accent-solid)' }}
          >
            <ClipboardPaste className="h-3.5 w-3.5" strokeWidth={1.75} />
            <span>{t('files.pasteHere')}</span>
          </button>
          <button
            type="button"
            onClick={onClearClipboard}
            aria-label={t('files.clearClipboard')}
            title={t('files.clearClipboard')}
            className="h-7 w-7 rounded-full inline-flex items-center justify-center bg-transparent border-0 cursor-pointer shrink-0 hover:bg-[var(--bg-subtle)]"
            style={{ color: 'var(--text-muted)' }}
          >
            <X className="h-3.5 w-3.5" strokeWidth={1.75} />
          </button>
        </div>
      )}
    </div>
  );
}
