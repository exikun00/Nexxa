import React, { useCallback, useEffect, useRef, useState } from 'react';
import type { Folder } from '../../types/api';
import type { ExtendedFileItem } from './filesApi';

export type SelectableItem =
  | { key: string; type: 'folder'; id: string; name: string; folder: Folder }
  | { key: string; type: 'file'; id: string; name: string; file: ExtendedFileItem };

export interface MarqueeRect {
  left: number;
  top: number;
  width: number;
  height: number;
}

export function itemKey(type: 'file' | 'folder', id: string): string {
  return `${type}:${id}`;
}

interface UseFileSelectionOptions {
  orderedItems: SelectableItem[];
  containerRef: React.RefObject<HTMLElement | null>;
  disabled?: boolean;
  onContextMenuClose?: () => void;
}

const DRAG_THRESHOLD_PX = 5;
const AUTO_SCROLL_EDGE_PX = 48;
const AUTO_SCROLL_MAX_STEP = 18;

const MARQUEE_IGNORE_SELECTOR = [
  '[data-item-hit="true"]',
  '[data-selection-preserve="true"]',
  '[role="menu"]',
  '[role="dialog"]',
  'aside',
  'header',
  'nav',
  'button',
  'input',
  'textarea',
  'select',
  'a',
  'label',
].join(', ');

const CLICK_OUTSIDE_PRESERVE_SELECTOR = [
  '[data-item-hit="true"]',
  '[data-selection-preserve="true"]',
  '[role="menu"]',
  '[role="dialog"]',
].join(', ');

export function useFileSelection({
  orderedItems,
  containerRef,
  disabled = false,
  onContextMenuClose,
}: UseFileSelectionOptions) {
  const [selectedKeys, setSelectedKeys] = useState<Set<string>>(() => new Set());
  const [anchorKey, setAnchorKey] = useState<string | null>(null);
  const [marqueeRect, setMarqueeRect] = useState<MarqueeRect | null>(null);

  const selectedKeysRef = useRef<Set<string>>(selectedKeys);
  selectedKeysRef.current = selectedKeys;

  const orderedItemsRef = useRef<SelectableItem[]>(orderedItems);
  orderedItemsRef.current = orderedItems;

  const anchorKeyRef = useRef<string | null>(anchorKey);
  anchorKeyRef.current = anchorKey;

  const justFinishedMarqueeRef = useRef(false);

  const clearSelection = useCallback(() => {
    setSelectedKeys((prev) => (prev.size === 0 ? prev : new Set()));
    setAnchorKey(null);
    onContextMenuClose?.();
  }, [onContextMenuClose]);

  const selectAll = useCallback(() => {
    const items = orderedItemsRef.current;
    if (items.length === 0) return;
    setSelectedKeys(new Set(items.map((i) => i.key)));
    setAnchorKey(items[0].key);
  }, []);

  const selectSingleIfUnselected = useCallback((key: string) => {
    if (!selectedKeysRef.current.has(key)) {
      setSelectedKeys(new Set([key]));
      setAnchorKey(key);
    }
  }, []);

  // Keep selectedKeys and anchorKey valid when filters or folder contents change
  useEffect(() => {
    const orderedKeys = orderedItems.map((i) => i.key);
    const valid = new Set(orderedKeys);

    const prevSelected = selectedKeysRef.current;
    let nextSelected = prevSelected;

    if (prevSelected.size > 0) {
      let changed = false;
      const filtered = new Set<string>();
      for (const k of prevSelected) {
        if (valid.has(k)) {
          filtered.add(k);
        } else {
          changed = true;
        }
      }
      if (changed) {
        nextSelected = filtered;
        selectedKeysRef.current = filtered;
        setSelectedKeys(filtered);
      }
    }

    if (
      anchorKeyRef.current &&
      (!valid.has(anchorKeyRef.current) || !nextSelected.has(anchorKeyRef.current))
    ) {
      const firstStillSelected = orderedKeys.find((k) => nextSelected.has(k)) ?? null;
      anchorKeyRef.current = firstStillSelected;
      setAnchorKey(firstStillSelected);
    }
  }, [orderedItems]);

  // Selection click handler: Click, Ctrl/Cmd+Click, Shift+Click (end-to-end without losing prior selection)
  const handleItemClick = useCallback(
    (e: React.MouseEvent, item: SelectableItem) => {
      e.stopPropagation();
      onContextMenuClose?.();

      const isShift = e.shiftKey;
      const isMulti = e.ctrlKey || e.metaKey;
      const orderedKeys = orderedItemsRef.current.map((i) => i.key);

      if (isShift) {
        const clickedIdx = orderedKeys.indexOf(item.key);
        if (clickedIdx === -1) return;

        let effectiveAnchorKey = anchorKeyRef.current;
        let anchorIdx = effectiveAnchorKey ? orderedKeys.indexOf(effectiveAnchorKey) : -1;

        if (anchorIdx === -1 && selectedKeysRef.current.size > 0) {
          const fallbackKey = orderedKeys.find((k) => selectedKeysRef.current.has(k)) ?? null;
          if (fallbackKey) {
            effectiveAnchorKey = fallbackKey;
            anchorIdx = orderedKeys.indexOf(fallbackKey);
          }
        }

        if (anchorIdx === -1) {
          setSelectedKeys(new Set([item.key]));
          setAnchorKey(item.key);
          return;
        }

        const lo = Math.min(anchorIdx, clickedIdx);
        const hi = Math.max(anchorIdx, clickedIdx);
        const rangeKeys = orderedKeys.slice(lo, hi + 1);

        setSelectedKeys((prev) => {
          const next = new Set(prev);
          for (const k of rangeKeys) {
            next.add(k);
          }
          return next;
        });
        if (effectiveAnchorKey) {
          setAnchorKey(effectiveAnchorKey);
        }
        return;
      }

      if (isMulti) {
        const next = new Set(selectedKeysRef.current);
        let nextAnchor = anchorKeyRef.current;
        if (next.has(item.key)) {
          next.delete(item.key);
          if (nextAnchor === item.key || !next.has(nextAnchor ?? '')) {
            const remaining = orderedKeys.filter((k) => next.has(k));
            nextAnchor = remaining.length > 0 ? remaining[remaining.length - 1] : null;
          }
        } else {
          next.add(item.key);
          nextAnchor = item.key;
        }
        selectedKeysRef.current = next;
        anchorKeyRef.current = nextAnchor;
        setSelectedKeys(next);
        setAnchorKey(nextAnchor);
        return;
      }

      setSelectedKeys(new Set([item.key]));
      setAnchorKey(item.key);
    },
    [onContextMenuClose]
  );

  // Marquee / rubber-band selection from any empty space with document-relative coordinates & scroll support
  useEffect(() => {
    if (disabled) return;

    const onMouseDown = (e: MouseEvent) => {
      if (e.button !== 0) return;
      const target = e.target as HTMLElement | null;
      if (!target || target.closest(MARQUEE_IGNORE_SELECTOR)) {
        return;
      }

      const container = containerRef.current;
      if (!container) return;

      const startDocX = e.clientX + window.scrollX;
      const startDocY = e.clientY + window.scrollY;
      let lastClientX = e.clientX;
      let lastClientY = e.clientY;

      const additive = e.ctrlKey || e.metaKey || e.shiftKey;
      const baseSelection = additive ? new Set(selectedKeysRef.current) : new Set<string>();
      let dragged = false;
      let latestHitKeys: string[] = [];
      let rafId: number | null = null;

      const updateSelectionFromPointer = () => {
        const currentDocX = lastClientX + window.scrollX;
        const currentDocY = lastClientY + window.scrollY;

        const selDocLeft = Math.min(startDocX, currentDocX);
        const selDocRight = Math.max(startDocX, currentDocX);
        const selDocTop = Math.min(startDocY, currentDocY);
        const selDocBottom = Math.max(startDocY, currentDocY);

        const containerRect = container.getBoundingClientRect();
        const containerDocLeft = containerRect.left + window.scrollX;
        const containerDocTop = containerRect.top + window.scrollY;

        setMarqueeRect({
          left: selDocLeft - containerDocLeft,
          top: selDocTop - containerDocTop,
          width: selDocRight - selDocLeft,
          height: selDocBottom - selDocTop,
        });

        const next = new Set(baseSelection);
        const hitSet = new Set<string>();
        const nodes = container.querySelectorAll<HTMLElement>('[data-selectable-key]');
        nodes.forEach((node) => {
          const key = node.dataset.selectableKey;
          if (!key) return;
          const r = node.getBoundingClientRect();
          const nodeDocLeft = r.left + window.scrollX;
          const nodeDocRight = r.right + window.scrollX;
          const nodeDocTop = r.top + window.scrollY;
          const nodeDocBottom = r.bottom + window.scrollY;

          const intersects =
            nodeDocLeft < selDocRight &&
            nodeDocRight > selDocLeft &&
            nodeDocTop < selDocBottom &&
            nodeDocBottom > selDocTop;

          if (intersects) {
            next.add(key);
            hitSet.add(key);
          }
        });

        latestHitKeys = orderedItemsRef.current
          .map((i) => i.key)
          .filter((k) => hitSet.has(k));

        setSelectedKeys(next);
      };

      const stepAutoScroll = () => {
        if (!dragged) {
          rafId = null;
          return;
        }
        const vh = window.innerHeight || 0;
        let deltaY = 0;

        if (lastClientY < AUTO_SCROLL_EDGE_PX && window.scrollY > 0) {
          const ratio = Math.max(0, (AUTO_SCROLL_EDGE_PX - lastClientY) / AUTO_SCROLL_EDGE_PX);
          deltaY = -Math.ceil(ratio * AUTO_SCROLL_MAX_STEP);
        } else if (vh > 0 && lastClientY > vh - AUTO_SCROLL_EDGE_PX) {
          const ratio = Math.max(0, (lastClientY - (vh - AUTO_SCROLL_EDGE_PX)) / AUTO_SCROLL_EDGE_PX);
          deltaY = Math.ceil(ratio * AUTO_SCROLL_MAX_STEP);
        }

        if (deltaY !== 0) {
          window.scrollBy(0, deltaY);
          updateSelectionFromPointer();
        }
        rafId = window.requestAnimationFrame(stepAutoScroll);
      };

      const activateDragIfThresholdMet = (): boolean => {
        if (dragged) return true;
        const dx = lastClientX + window.scrollX - startDocX;
        const dy = lastClientY + window.scrollY - startDocY;
        if (Math.hypot(dx, dy) < DRAG_THRESHOLD_PX) {
          return false;
        }
        dragged = true;
        onContextMenuClose?.();
        if (rafId === null) {
          rafId = window.requestAnimationFrame(stepAutoScroll);
        }
        return true;
      };

      const onMouseMove = (moveEvent: MouseEvent) => {
        lastClientX = moveEvent.clientX;
        lastClientY = moveEvent.clientY;

        if (!activateDragIfThresholdMet()) {
          return;
        }

        updateSelectionFromPointer();
      };

      const onScroll = () => {
        if (!activateDragIfThresholdMet()) {
          return;
        }
        updateSelectionFromPointer();
      };

      const onMouseUp = () => {
        window.removeEventListener('mousemove', onMouseMove);
        window.removeEventListener('scroll', onScroll, true);
        window.removeEventListener('mouseup', onMouseUp);
        if (rafId !== null) {
          window.cancelAnimationFrame(rafId);
          rafId = null;
        }
        setMarqueeRect(null);

        if (dragged) {
          const currentDocY = lastClientY + window.scrollY;
          if (latestHitKeys.length > 0) {
            const draggedUpward = currentDocY < startDocY;
            setAnchorKey(
              draggedUpward ? latestHitKeys[latestHitKeys.length - 1] : latestHitKeys[0]
            );
          } else if (!additive) {
            setAnchorKey(null);
          }

          justFinishedMarqueeRef.current = true;
          window.setTimeout(() => {
            justFinishedMarqueeRef.current = false;
          }, 0);
        }
      };

      window.addEventListener('mousemove', onMouseMove);
      window.addEventListener('scroll', onScroll, true);
      window.addEventListener('mouseup', onMouseUp);
    };

    document.addEventListener('mousedown', onMouseDown);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
    };
  }, [containerRef, disabled, onContextMenuClose]);

  // Clicking anywhere outside items, action bar, info panel, menus, or modals clears selection
  useEffect(() => {
    if (disabled || selectedKeys.size === 0) return;

    const onDocumentClick = (e: MouseEvent) => {
      if (justFinishedMarqueeRef.current) return;
      const target = e.target as HTMLElement | null;
      if (!target) return;
      if (target.closest(CLICK_OUTSIDE_PRESERVE_SELECTOR)) {
        return;
      }
      clearSelection();
    };

    document.addEventListener('click', onDocumentClick);
    return () => document.removeEventListener('click', onDocumentClick);
  }, [disabled, selectedKeys.size, clearSelection]);

  return {
    selectedKeys,
    anchorKey,
    marqueeRect,
    justFinishedMarqueeRef,
    setSelectedKeys,
    clearSelection,
    selectAll,
    selectSingleIfUnselected,
    handleItemClick,
  };
}
