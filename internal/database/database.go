package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode"

	_ "modernc.org/sqlite"
)

type Career struct {
	ID   string
	Name string
}

const MaxSelectedCareers = 2

type Opportunity struct {
	ID      string
	Payload string
}

var ErrKeywordTooShort = errors.New("each keyword or phrase must contain at least four letters")

func KeywordHasMinimumLength(keyword string) bool {
	letters := 0
	for _, char := range keyword {
		if unicode.IsLetter(char) {
			letters++
			if letters >= 4 {
				return true
			}
		}
	}
	return false
}

type Database struct {
	conn *sql.DB
}

func Open(path string) (*Database, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// A single connection keeps SQLite PRAGMA behavior predictable for this small app.
	conn.SetMaxOpenConns(1)
	db := &Database{conn: conn}
	if _, err := conn.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		conn.Close()
		return nil, fmt.Errorf("enable sqlite foreign keys: %w", err)
	}
	if err := db.initialize(context.Background()); err != nil {
		conn.Close()
		return nil, err
	}
	return db, nil
}

func (db *Database) Close() error { return db.conn.Close() }

func (db *Database) initialize(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS users (chat_id INTEGER PRIMARY KEY, created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, notifications_enabled INTEGER NOT NULL DEFAULT 1)`,
		`CREATE TABLE IF NOT EXISTS careers (career_id TEXT PRIMARY KEY, name TEXT NOT NULL, career_order INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS app_state (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS opportunities (notice_id TEXT PRIMARY KEY, payload TEXT NOT NULL, processed INTEGER NOT NULL DEFAULT 0, retry_count INTEGER NOT NULL DEFAULT 0)`,
		`CREATE INDEX IF NOT EXISTS idx_opportunities_pending ON opportunities(notice_id) WHERE processed = 0`,
		`CREATE TABLE IF NOT EXISTS selected_careers (chat_id INTEGER NOT NULL REFERENCES users(chat_id) ON DELETE CASCADE, career_id TEXT NOT NULL, name TEXT NOT NULL, PRIMARY KEY(chat_id, career_id))`,
		`CREATE TABLE IF NOT EXISTS keywords (chat_id INTEGER NOT NULL REFERENCES users(chat_id) ON DELETE CASCADE, keyword TEXT NOT NULL, PRIMARY KEY(chat_id, keyword))`,
		`CREATE TABLE IF NOT EXISTS sent_notifications (chat_id INTEGER NOT NULL REFERENCES users(chat_id) ON DELETE CASCADE, notice_id TEXT NOT NULL, sent_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY(chat_id, notice_id))`,
	}
	for _, statement := range statements {
		if _, err := db.conn.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialize sqlite schema: %w", err)
		}
	}
	if err := db.ensureOpportunityRetryColumn(ctx); err != nil {
		return err
	}
	if err := db.ensureUserNotificationsColumn(ctx); err != nil {
		return err
	}
	if err := db.ensureCareerOrderColumn(ctx); err != nil {
		return err
	}
	return nil
}

func (db *Database) ensureCareerOrderColumn(ctx context.Context) error {
	rows, err := db.conn.QueryContext(ctx, `PRAGMA table_info(careers)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		if name == "career_order" {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = db.conn.ExecContext(ctx, `ALTER TABLE careers ADD COLUMN career_order INTEGER NOT NULL DEFAULT 0`)
	return err
}

func (db *Database) ensureUserNotificationsColumn(ctx context.Context) error {
	rows, err := db.conn.QueryContext(ctx, `PRAGMA table_info(users)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		if name == "notifications_enabled" {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	if _, err := db.conn.ExecContext(ctx, `ALTER TABLE users ADD COLUMN notifications_enabled INTEGER NOT NULL DEFAULT 1`); err != nil {
		return fmt.Errorf("add notification preference to users: %w", err)
	}
	return nil
}

func (db *Database) ensureOpportunityRetryColumn(ctx context.Context) error {
	rows, err := db.conn.QueryContext(ctx, `PRAGMA table_info(opportunities)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		if name == "retry_count" {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	if _, err := db.conn.ExecContext(ctx, `ALTER TABLE opportunities ADD COLUMN retry_count INTEGER NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("add retry counter to opportunities: %w", err)
	}
	return nil
}

// ObserveOpportunities inserts unseen IDs as pending and refreshes pending payloads.
func (db *Database) ObserveOpportunities(ctx context.Context, opportunities []Opportunity) error {
	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	insert, err := tx.PrepareContext(ctx, `INSERT INTO opportunities(notice_id, payload, processed, retry_count) VALUES (?, ?, ?, 0) ON CONFLICT(notice_id) DO UPDATE SET payload = excluded.payload WHERE opportunities.processed = 0`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, opportunity := range opportunities {
		if opportunity.ID == "" || opportunity.Payload == "" {
			continue
		}
		if _, err := insert.ExecContext(ctx, opportunity.ID, opportunity.Payload, 0); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *Database) PendingOpportunities(ctx context.Context) ([]Opportunity, error) {
	rows, err := db.conn.QueryContext(ctx, `SELECT notice_id, payload FROM opportunities WHERE processed = 0 ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pending []Opportunity
	for rows.Next() {
		var opportunity Opportunity
		if err := rows.Scan(&opportunity.ID, &opportunity.Payload); err != nil {
			return nil, err
		}
		pending = append(pending, opportunity)
	}
	return pending, rows.Err()
}

func (db *Database) CompleteOpportunity(ctx context.Context, id string) error {
	_, err := db.conn.ExecContext(ctx, `UPDATE opportunities SET processed = 1 WHERE notice_id = ?`, id)
	return err
}

func (db *Database) MarkOpportunityRetry(ctx context.Context, id string) error {
	_, err := db.conn.ExecContext(ctx, `UPDATE opportunities SET retry_count = retry_count + 1 WHERE notice_id = ? AND processed = 0`, id)
	return err
}

// RequeueLegacyVisible resets old baseline rows once so current filters can be
// evaluated after upgrading from the timestamp-based processing implementation.
func (db *Database) RequeueLegacyVisible(ctx context.Context, visibleIDs []string) (int64, error) {
	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var marker string
	err = tx.QueryRowContext(ctx, `SELECT value FROM app_state WHERE key = 'opportunities_initialized'`).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err := populateVisibleIDs(ctx, tx, visibleIDs); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE opportunities SET processed = 0, retry_count = 0 WHERE processed = 1 AND notice_id IN (SELECT notice_id FROM visible_opportunity_ids)`)
	if err != nil {
		return 0, err
	}
	requeued, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM app_state WHERE key = 'opportunities_initialized'`); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return requeued, nil
}

// CleanupInvisible drops completed notices no longer returned by SICOES and
// abandons invisible notices after repeated delivery failures.
func (db *Database) CleanupInvisible(ctx context.Context, visibleIDs []string) (int64, error) {
	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := populateVisibleIDs(ctx, tx, visibleIDs); err != nil {
		return 0, err
	}
	const maxInvisibleRetries = 7
	result, err := tx.ExecContext(ctx, `
		DELETE FROM opportunities
		WHERE notice_id NOT IN (SELECT notice_id FROM visible_opportunity_ids)
		  AND (processed = 1 OR retry_count >= ?)
	`, maxInvisibleRetries)
	if err != nil {
		return 0, err
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sent_notifications WHERE notice_id NOT IN (SELECT notice_id FROM opportunities)`); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

func populateVisibleIDs(ctx context.Context, tx *sql.Tx, visibleIDs []string) error {
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS visible_opportunity_ids (notice_id TEXT PRIMARY KEY)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM visible_opportunity_ids`); err != nil {
		return err
	}
	insert, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO visible_opportunity_ids(notice_id) VALUES (?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, id := range visibleIDs {
		if _, err := insert.ExecContext(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (db *Database) EnsureUser(ctx context.Context, chatID int64) error {
	_, err := db.conn.ExecContext(ctx, `INSERT OR IGNORE INTO users(chat_id) VALUES (?)`, chatID)
	return err
}

func (db *Database) NotificationsEnabled(ctx context.Context, chatID int64) (bool, error) {
	var enabled bool
	err := db.conn.QueryRowContext(ctx, `SELECT notifications_enabled FROM users WHERE chat_id = ?`, chatID).Scan(&enabled)
	return enabled, err
}

func (db *Database) SetNotificationsEnabled(ctx context.Context, chatID int64, enabled bool) error {
	_, err := db.conn.ExecContext(ctx, `UPDATE users SET notifications_enabled = ? WHERE chat_id = ?`, enabled, chatID)
	return err
}

func (db *Database) StopUser(ctx context.Context, chatID int64) error {
	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM selected_careers WHERE chat_id = ?`, chatID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM keywords WHERE chat_id = ?`, chatID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET notifications_enabled = 0 WHERE chat_id = ?`, chatID); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *Database) CareersCached(ctx context.Context) (bool, error) {
	var exists int
	err := db.conn.QueryRowContext(ctx, `SELECT 1 FROM app_state WHERE key = 'careers_loaded'`).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (db *Database) Careers(ctx context.Context) ([]Career, error) {
	rows, err := db.conn.QueryContext(ctx, `SELECT career_id, name FROM careers ORDER BY career_order, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var careers []Career
	for rows.Next() {
		var career Career
		if err := rows.Scan(&career.ID, &career.Name); err != nil {
			return nil, err
		}
		careers = append(careers, career)
	}
	return careers, rows.Err()
}

func (db *Database) SaveCareers(ctx context.Context, careers []Career) error {
	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM careers`); err != nil {
		return err
	}
	for order, career := range careers {
		if _, err := tx.ExecContext(ctx, `INSERT INTO careers(career_id, name, career_order) VALUES (?, ?, ?)`, career.ID, career.Name, order); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO app_state(key, value) VALUES ('careers_loaded', CURRENT_TIMESTAMP)`); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *Database) SelectedCareers(ctx context.Context, chatID int64) ([]Career, error) {
	rows, err := db.conn.QueryContext(ctx, `
		SELECT selected.career_id, selected.name
		FROM selected_careers AS selected
		LEFT JOIN careers AS available ON available.career_id = selected.career_id
		WHERE selected.chat_id = ?
		ORDER BY COALESCE(available.career_order, 2147483647), selected.rowid
	`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var careers []Career
	for rows.Next() {
		var career Career
		if err := rows.Scan(&career.ID, &career.Name); err != nil {
			return nil, err
		}
		careers = append(careers, career)
	}
	return careers, rows.Err()
}

func (db *Database) ToggleCareer(ctx context.Context, chatID int64, career Career) error {
	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM selected_careers WHERE chat_id = ? AND career_id = ?`, chatID, career.ID).Scan(&exists)
	if err == nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM selected_careers WHERE chat_id = ? AND career_id = ?`, chatID, career.ID); err != nil {
			return err
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM selected_careers WHERE chat_id = ?`, chatID).Scan(&count); err != nil {
		return err
	}
	if count >= MaxSelectedCareers {
		return fmt.Errorf("puedes seleccionar como máximo %d carreras", MaxSelectedCareers)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO selected_careers(chat_id, career_id, name) VALUES (?, ?, ?)`, chatID, career.ID, career.Name); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *Database) SaveKeywords(ctx context.Context, chatID int64, words []string) error {
	for _, word := range words {
		if !KeywordHasMinimumLength(word) {
			return ErrKeywordTooShort
		}
	}
	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM keywords WHERE chat_id = ?`, chatID); err != nil {
		return err
	}
	for _, word := range words {
		if _, err := tx.ExecContext(ctx, `INSERT INTO keywords(chat_id, keyword) VALUES (?, ?)`, chatID, word); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *Database) Keywords(ctx context.Context, chatID int64) ([]string, error) {
	rows, err := db.conn.QueryContext(ctx, `SELECT keyword FROM keywords WHERE chat_id = ? ORDER BY keyword COLLATE NOCASE`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var words []string
	for rows.Next() {
		var word string
		if err := rows.Scan(&word); err != nil {
			return nil, err
		}
		words = append(words, word)
	}
	return words, rows.Err()
}

func (db *Database) UserIDsBatch(ctx context.Context, after *int64, limit int) ([]int64, error) {
	query := `SELECT chat_id FROM users WHERE notifications_enabled = 1 ORDER BY chat_id LIMIT ?`
	args := []any{limit}
	if after != nil {
		query = `SELECT chat_id FROM users WHERE notifications_enabled = 1 AND chat_id > ? ORDER BY chat_id LIMIT ?`
		args = []any{*after, limit}
	}
	rows, err := db.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (db *Database) HasSent(ctx context.Context, chatID int64, noticeID string) (bool, error) {
	var exists int
	err := db.conn.QueryRowContext(ctx, `SELECT 1 FROM sent_notifications WHERE chat_id = ? AND notice_id = ?`, chatID, noticeID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (db *Database) MarkSent(ctx context.Context, chatID int64, noticeID string) error {
	_, err := db.conn.ExecContext(ctx, `INSERT OR IGNORE INTO sent_notifications(chat_id, notice_id) VALUES (?, ?)`, chatID, noticeID)
	return err
}
