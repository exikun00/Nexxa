package repository

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const maxItemNameRunes = 255

// UpsertSearchIndexTx atomically replaces the FTS5 search_index entry for entityID
// using search_index_map for O(1) rowid lookup (never scanning the full FTS5 table).
func UpsertSearchIndexTx(ctx context.Context, tx *sql.Tx, entityID, entityType, title, body, tags string) error {
	var oldRowID int64
	err := tx.QueryRowContext(ctx, `SELECT fts_rowid FROM search_index_map WHERE entity_id = ?`, entityID).Scan(&oldRowID)
	if err == nil {
		if _, derr := tx.ExecContext(ctx, `DELETE FROM search_index WHERE rowid = ?`, oldRowID); derr != nil {
			return fmt.Errorf("delete old search_index entry by rowid: %w", derr)
		}
		if _, merr := tx.ExecContext(ctx, `DELETE FROM search_index_map WHERE entity_id = ?`, entityID); merr != nil {
			return fmt.Errorf("delete old search_index_map entry: %w", merr)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("lookup search_index_map for %s: %w", entityID, err)
	}

	res, err := tx.ExecContext(
		ctx,
		`INSERT INTO search_index (entity_id, entity_type, title, body, tags) VALUES (?, ?, ?, ?, ?)`,
		entityID, entityType, title, body, tags,
	)
	if err != nil {
		return fmt.Errorf("insert search_index entry: %w", err)
	}
	newRowID, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("get search_index last insert rowid: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT OR REPLACE INTO search_index_map (entity_id, fts_rowid) VALUES (?, ?)`,
		entityID, newRowID,
	); err != nil {
		return fmt.Errorf("upsert search_index_map entry: %w", err)
	}
	return nil
}

// GetSearchBodyTx retrieves the existing indexed body for entityID in O(1) via search_index_map.
func GetSearchBodyTx(ctx context.Context, tx *sql.Tx, entityID string) (string, error) {
	var body string
	err := tx.QueryRowContext(
		ctx,
		`SELECT s.body
		 FROM search_index_map m
		 JOIN search_index s ON s.rowid = m.fts_rowid
		 WHERE m.entity_id = ?`,
		entityID,
	).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get search_index body: %w", err)
	}
	return body, nil
}

// DeleteSearchIndexTx removes one or more entityIDs from search_index in O(1) per ID within tx.
func DeleteSearchIndexTx(ctx context.Context, tx *sql.Tx, entityIDs ...string) error {
	for _, id := range entityIDs {
		var rowID int64
		err := tx.QueryRowContext(ctx, `SELECT fts_rowid FROM search_index_map WHERE entity_id = ?`, id).Scan(&rowID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("lookup search_index_map for delete %s: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM search_index WHERE rowid = ?`, rowID); err != nil {
			return fmt.Errorf("delete search_index entry %s: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM search_index_map WHERE entity_id = ?`, id); err != nil {
			return fmt.Errorf("delete search_index_map entry %s: %w", id, err)
		}
	}
	return nil
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "constraint failed: UNIQUE")
}

// AppendSuffixWithinLimit appends suffix (e.g. " (2)" or " (restaurado)") to name while preserving
// the file extension (when isFile is true) and guaranteeing the resulting name never exceeds maxRunes
// UTF-8 runes.
func AppendSuffixWithinLimit(name, suffix string, isFile bool, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = maxItemNameRunes
	}

	stem := name
	ext := ""
	if isFile {
		if dotIdx := strings.LastIndex(name, "."); dotIdx > 0 {
			stem = name[:dotIdx]
			ext = name[dotIdx:]
		}
	}

	stemRunes := []rune(stem)
	suffixRunes := []rune(suffix)
	extRunes := []rune(ext)

	if len(stemRunes)+len(suffixRunes)+len(extRunes) <= maxRunes {
		return stem + suffix + ext
	}

	// Preserve full suffix and file extension when at least 1 stem rune fits.
	if len(extRunes) > 0 && len(suffixRunes)+len(extRunes) < maxRunes {
		availStem := maxRunes - len(suffixRunes) - len(extRunes)
		if availStem > len(stemRunes) {
			availStem = len(stemRunes)
		}
		trimmedStem := strings.TrimRight(string(stemRunes[:availStem]), " ")
		if trimmedStem != "" {
			return trimmedStem + suffix + ext
		}
		return string(stemRunes[:availStem]) + suffix + ext
	}

	// Folder or edge case where extension itself is huge: keep full suffix and truncate base name.
	fullRunes := []rune(name)
	avail := maxRunes - len(suffixRunes)
	if avail <= 0 {
		cleanSuffix := strings.TrimLeft(suffix, " ")
		cleanRunes := []rune(cleanSuffix)
		if len(cleanRunes) > maxRunes {
			return string(cleanRunes[:maxRunes])
		}
		return cleanSuffix
	}
	if avail > len(fullRunes) {
		avail = len(fullRunes)
	}
	trimmedBase := strings.TrimRight(string(fullRunes[:avail]), " ")
	if trimmedBase == "" {
		return strings.TrimLeft(suffix, " ")
	}
	return trimmedBase + suffix
}

func randomHexSuffix(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate collision hex suffix: %w", err)
	}
	return " (" + hex.EncodeToString(buf) + ")", nil
}

// FormatNameCollision generates an available copy/restore name preserving file extension
// when isFile is true (e.g. "carta (copia).txt", "carta (copia 2).txt") and capping the
// resulting name at 255 UTF-8 runes.
func FormatNameCollision(baseName, suffix string, attempt int, isFile bool) string {
	var tag string
	if attempt <= 1 {
		tag = " (" + suffix + ")"
	} else {
		tag = fmt.Sprintf(" (%s %d)", suffix, attempt)
	}
	return AppendSuffixWithinLimit(baseName, tag, isFile, maxItemNameRunes)
}

// FormatUploadCollision generates numbered upload collision names preserving extension
// (e.g. "foto.jpg" -> "foto (1).jpg", "foto (2).jpg") and capping the resulting name at 255 UTF-8 runes.
func FormatUploadCollision(baseName string, attempt int) string {
	if attempt <= 0 {
		return baseName
	}
	tag := fmt.Sprintf(" (%d)", attempt)
	return AppendSuffixWithinLimit(baseName, tag, true, maxItemNameRunes)
}
